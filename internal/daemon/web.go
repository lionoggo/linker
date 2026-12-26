package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/webui"
)

// The LAN web UI: on a router, `linker daemon run --web-addr` serves the
// UI and the /v1 API on a second address, for browsers on the LAN. There a
// browser signs in with a password (set on the router's console with
// `linker web password`) and gets a session cookie; the bearer token stays
// on the loopback API for the CLI and agents.

const (
	webCookie = "linker_session"
	// webHeader carries the session where cookies do not get through:
	// behind a proxy that drops them, such as a myco page. Only a script
	// sets it, so it is no more open to other sites than the cookie.
	webHeader = "X-Linker-Session"
	// A session ends after webIdle without a request, and after webMaxAge
	// in any case.
	webIdle   = 12 * time.Hour
	webMaxAge = 7 * 24 * time.Hour
	// At most this many sessions; signing in once more ends the oldest.
	webMaxSessions = 32
	// Wrong passwords: from one address, after webFreeTries the next try
	// waits 2 s, then 4 s, ... up to webMaxWait. All addresses together
	// get webGlobalTries wrong passwords a minute.
	webFreeTries   = 5
	webMaxWait     = 5 * time.Minute
	webGlobalTries = 30
	// Shorter or longer passwords are refused (bcrypt reads 72 bytes).
	webMinPassword = 8
	webMaxPassword = 72
	// A sign-in link's code works once, within webLinkTTL; at most
	// webMaxLinks are open at a time (a new one drops the oldest).
	webLinkTTL  = 60 * time.Second
	webMaxLinks = 16
)

// webLinks holds the open one-time sign-in codes, by their SHA-256: the
// codes themselves are kept nowhere and never logged. The API address
// (bearer token, so root or the daemon's user on the device) makes them;
// the web address takes each once. The zero value is ready to use.
type webLinks struct {
	mu    sync.Mutex
	codes map[[sha256.Size]byte]time.Time // expiry
}

// newCode makes a code that works once until now+webLinkTTL.
func (l *webLinks) newCode(now time.Time) string {
	code := newSessionID()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dropExpired(now)
	if l.codes == nil {
		l.codes = map[[sha256.Size]byte]time.Time{}
	}
	if len(l.codes) >= webMaxLinks {
		var oldest [sha256.Size]byte
		var at time.Time
		for k, exp := range l.codes {
			if at.IsZero() || exp.Before(at) {
				oldest, at = k, exp
			}
		}
		delete(l.codes, oldest)
	}
	l.codes[sha256.Sum256([]byte(code))] = now.Add(webLinkTTL)
	return code
}

// take reports whether code is open and unexpired, and closes it.
func (l *webLinks) take(code string, now time.Time) bool {
	if code == "" {
		return false
	}
	k := sha256.Sum256([]byte(code))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dropExpired(now)
	if _, ok := l.codes[k]; !ok {
		return false
	}
	delete(l.codes, k)
	return true
}

func (l *webLinks) dropExpired(now time.Time) {
	for k, exp := range l.codes {
		if !now.Before(exp) {
			delete(l.codes, k)
		}
	}
}

// WebLoginLink makes a one-time sign-in code for the LAN web UI (POST
// /v1/web/login-link, `linker web login-link`). It works whether or not
// a web password is set: without one, the session it opens lasts until a
// password is set.
func (s *Service) WebLoginLink(req api.WebLoginLinkRequest) api.WebLoginLink {
	out := api.WebLoginLink{ExpiresIn: int(webLinkTTL / time.Second), DryRun: req.DryRun}
	if req.DryRun {
		out.Web = s.webServing.get()
		return out
	}
	out.Code = s.webLinks.newCode(time.Now())
	out.Path = "/login#code=" + out.Code
	out.Web = s.webServing.get()
	return out
}

// WebPasswordPath is the file with the web UI password's bcrypt hash.
func WebPasswordPath(home string) string { return filepath.Join(home, "web-password") }

// SetWebPassword stores password (hashed) for the LAN web UI; "" removes
// it, and then nobody can sign in. A running daemon reads the file at each
// sign-in, and a new password ends every session.
func SetWebPassword(home, password string) error {
	path := WebPasswordPath(home)
	if password == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if len(password) < webMinPassword || len(password) > webMaxPassword {
		return errorf(api.CodeBadRequest, fmt.Sprintf("use %d to %d characters", webMinPassword, webMaxPassword), "the password must be %d to %d bytes long", webMinPassword, webMaxPassword)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(hash, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// webPasswordCommand is the command that sets the web password for a
// daemon using home: plain when home is the CLI's default folder, else
// with --home, so the password lands where this daemon reads it (#235).
func webPasswordCommand(home string) string {
	if d, err := DefaultHome(); err == nil && filepath.Clean(d) == filepath.Clean(home) {
		return "linker web password"
	}
	return "linker --home " + home + " web password"
}

func readWebPassword(home string) []byte {
	b, err := os.ReadFile(WebPasswordPath(home))
	if err != nil {
		return nil
	}
	return bytes.TrimSpace(b)
}

type webSession struct {
	created, seen time.Time
	// The hash the session signed in against: a new password ends it.
	hash string
}

type webFails struct {
	n     int
	until time.Time // no tries before this
	busy  bool      // a try from this address is being compared
}

type webServer struct {
	s   *Service
	api http.Handler
	ui  http.Handler
	now func() time.Time

	mu       sync.Mutex
	sessions map[string]*webSession
	fails    map[string]*webFails
	window   time.Time // start of the current minute of global failures
	global   int
}

// WebHandler serves the LAN web UI for s: the sign-in page, the UI and
// the API behind a session cookie.
func WebHandler(s *Service) http.Handler { return newWebServer(s) }

// appInfo is GET /v1/app from the daemon: no app around it; web says the
// browser signed in with the web password, server that the daemon runs as
// a server's service (no desktop: no system proxy, launch at login or
// menu bar).
func appInfo(s *Service, web bool) map[string]bool {
	m := map[string]bool{"app": false, "restart": false}
	if web {
		m["web"] = true
	}
	if s.server {
		m["server"] = true
	}
	return m
}

func newWebServer(s *Service) *webServer {
	return &webServer{s: s, api: routes(s), ui: webui.Handler(), now: time.Now,
		sessions: map[string]*webSession{}, fails: map[string]*webFails{}}
}

func (w *webServer) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	h := rw.Header()
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", "frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
		writeError(rw, errorf(api.CodeUnauthorized, "", "cross-site request refused"))
		return
	}
	switch r.URL.Path {
	case "/login":
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/html; charset=utf-8")
		_, _ = rw.Write(webui.Login())
		return
	case "/v1/web/state":
		st := api.WebState{PasswordSet: len(readWebPassword(w.s.home)) > 0, SignedIn: w.session(r) != ""}
		if !st.PasswordSet {
			st.PasswordCommand = webPasswordCommand(w.s.home)
		}
		writeJSON(rw, http.StatusOK, st)
		return
	case "/v1/web/login":
		if r.Method != http.MethodPost {
			writeError(rw, errorf(api.CodeBadRequest, "", "use POST"))
			return
		}
		w.login(rw, r)
		return
	case "/v1/web/login-link":
		// Only the API address (bearer token) makes sign-in links: a
		// browser on the LAN never can, signed in or not.
		writeError(rw, errorf(api.CodeUnauthorized, "run `linker web login-link` on the router", "sign-in links are made on the router only"))
		return
	case "/v1/web/logout":
		if id := w.session(r); id != "" {
			w.mu.Lock()
			delete(w.sessions, id)
			w.mu.Unlock()
		}
		http.SetCookie(rw, &http.Cookie{Name: webCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		writeJSON(rw, http.StatusOK, map[string]bool{"signed_in": false})
		return
	}
	if w.session(r) == "" {
		// The built UI's files are no secret, and a page whose session
		// travels in a header (?session=header, set by the sign-in page)
		// cannot send it when the browser loads the page itself: the
		// page's requests to /v1 carry it.
		if strings.HasPrefix(r.URL.Path, "/assets/") || (r.URL.Path == "/" && r.URL.Query().Get("session") == "header") {
			w.ui.ServeHTTP(rw, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "not signed in", Suggestion: "sign in on the web page", ReasonCode: "web.signed_out"})
			return
		}
		h.Set("Cache-Control", "no-store")
		http.Redirect(rw, r, "/login", http.StatusFound)
		return
	}
	switch {
	case r.URL.Path == "/v1/app":
		// The UI asks what it runs in: here, a browser on the LAN.
		writeJSON(rw, http.StatusOK, appInfo(w.s, true))
	case strings.HasPrefix(r.URL.Path, "/v1/"):
		if w.s.assistantFromWeb(rw, r) {
			return
		}
		w.api.ServeHTTP(rw, r)
	default:
		w.ui.ServeHTTP(rw, r)
	}
}

// sameOrigin: a browser sends Origin with every cross-site POST; it must
// name this server. (The cookie is SameSite=Strict as well.)
func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a browser, or a same-origin request of an old one
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

// session returns the id of r's live session, or "".
func (w *webServer) session(r *http.Request) string {
	value := r.Header.Get(webHeader)
	if c, err := r.Cookie(webCookie); err == nil && c.Value != "" {
		value = c.Value
	}
	if value == "" {
		return ""
	}
	hash := string(readWebPassword(w.s.home))
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, se := range w.sessions {
		// A new or removed password ends the sessions of the old one. A
		// session from a sign-in link made while none was set has hash ""
		// and lasts until one is set.
		if se.hash != hash || now.Sub(se.seen) > webIdle || now.Sub(se.created) > webMaxAge {
			delete(w.sessions, id)
		}
	}
	for id, se := range w.sessions {
		if subtle.ConstantTimeCompare([]byte(id), []byte(value)) == 1 {
			se.seen = now
			return id
		}
	}
	return ""
}

func webClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (w *webServer) login(rw http.ResponseWriter, r *http.Request) {
	var req api.WebLogin
	if err := decode(r, &req); err != nil {
		writeError(rw, err)
		return
	}
	if req.Code != "" {
		// A code is 256 random bits, single use and short-lived: no
		// guessing to slow down, and it says nothing about the password.
		now := w.now()
		if !w.s.webLinks.take(req.Code, now) {
			writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "this sign-in link has expired or was used", Suggestion: "open Linker from the router's menu again, or run `linker web login-link`", ReasonCode: "web.link_invalid"})
			return
		}
		w.startSession(rw, readWebPassword(w.s.home), now)
		return
	}
	ip := webClientIP(r)
	now := w.now()
	// Check the waits and take a try in one step, before comparing: tries
	// sent at the same time cannot all pass the check while the first is
	// still in bcrypt. One comparison at a time per address; each takes a
	// global try, given back when the password is right.
	w.mu.Lock()
	if now.Sub(w.window) > time.Minute {
		w.window, w.global = now, 0
	}
	f := w.fails[ip]
	var wait time.Duration
	switch {
	case f != nil && now.Before(f.until):
		wait = f.until.Sub(now)
	case f != nil && f.busy:
		wait = time.Second
	case w.global >= webGlobalTries:
		wait = w.window.Add(time.Minute).Sub(now)
	}
	if wait <= 0 {
		if f == nil {
			if len(w.fails) > 1024 { // forget old addresses rather than grow
				w.fails = map[string]*webFails{}
			}
			f = &webFails{}
			w.fails[ip] = f
		}
		f.busy = true
		w.global++
	}
	w.mu.Unlock()
	if wait > 0 {
		secs := int(wait.Round(time.Second) / time.Second)
		if secs < 1 {
			secs = 1
		}
		rw.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: fmt.Sprintf("too many wrong passwords: try again in %d s", secs), Retryable: true, ReasonCode: "web.wait", ReasonArgs: map[string]string{"seconds": strconv.Itoa(secs)}})
		return
	}
	hash := readWebPassword(w.s.home)
	ok := len(hash) > 0 && bcrypt.CompareHashAndPassword(hash, []byte(req.Password)) == nil
	w.mu.Lock()
	f.busy = false
	if !ok && len(hash) > 0 {
		f.n++
		if f.n >= webFreeTries {
			d := time.Second << min(f.n-webFreeTries+1, 9)
			f.until = now.Add(min(d, webMaxWait))
		}
	} else if w.global > 0 {
		w.global-- // a right password, or none set: not a wrong try
	}
	w.mu.Unlock()
	if len(hash) == 0 {
		writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "no password is set", Suggestion: "on the router's console run: " + webPasswordCommand(w.s.home), ReasonCode: "web.no_password"})
		return
	}
	if !ok {
		log.Printf("linkerd: web: wrong password from %s", ip)
		writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "wrong password", ReasonCode: "web.wrong_password"})
		return
	}
	w.mu.Lock()
	delete(w.fails, ip)
	w.mu.Unlock()
	w.startSession(rw, hash, now)
}

// startSession opens a session signed in against hash (the password's,
// or "" when none is set) and answers with its cookie.
func (w *webServer) startSession(rw http.ResponseWriter, hash []byte, now time.Time) {
	id := newSessionID()
	w.mu.Lock()
	if len(w.sessions) >= webMaxSessions {
		var oldest string
		for k, se := range w.sessions {
			if oldest == "" || se.created.Before(w.sessions[oldest].created) {
				oldest = k
			}
		}
		delete(w.sessions, oldest)
	}
	w.sessions[id] = &webSession{created: now, seen: now, hash: string(hash)}
	w.mu.Unlock()
	http.SetCookie(rw, &http.Cookie{Name: webCookie, Value: id, Path: "/", MaxAge: int(webMaxAge / time.Second), HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(rw, http.StatusOK, api.WebState{PasswordSet: len(hash) > 0, SignedIn: true, Session: id})
}

func newSessionID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// errWebNoAddress: the interface the web page is for has no address now.
var errWebNoAddress = errors.New("has no address yet")

// errWebNoInterface: the host of the web address is not a network
// interface now, nor a host name that resolves (#317: `br-lan` on a
// router without one). It may still appear (a bridge netifd creates
// later), so it is looked for again like an interface's addresses.
var errWebNoInterface = errors.New("no interface")

// webIfaceAddrs lists an interface's addresses; tests replace it.
var webIfaceAddrs = func(ifc *net.Interface) ([]net.Addr, error) { return ifc.Addrs() }

// webInterfaceByName and webLookupHost are net's; tests replace them.
var (
	webInterfaceByName = net.InterfaceByName
	webLookupHost      = func(host string) ([]string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return net.DefaultResolver.LookupHost(ctx, host)
	}
)

// webIfaceCheck is how often the addresses of an interface the web page
// is served on are looked at again (they come, go and change: a LAN
// coming up, a new LAN address set in LuCI, a lease).
var webIfaceCheck = 5 * time.Second

// webListenAddrs turns addr into the addresses to listen on. A host that
// names a network interface (br-lan:9099) stands for every address the
// interface has now, IPv4 first, then IPv6 (not link-local): a browser
// reaches the page on whichever of them it uses, the router's second LAN
// address or the IPv6 address its name resolves to. iface says that
// addr named an interface, whose addresses are to be looked at again.
// A host that is no interface now is a host name if it resolves, and
// otherwise an interface still to come (errWebNoInterface, iface true):
// whether it is one is decided again at each look, so an interface that
// appears later is served. Any other host is one address, as given.
func webListenAddrs(addr string) (addrs []string, iface bool, err error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, false, err
	}
	if host == "" || net.ParseIP(host) != nil {
		return []string{addr}, false, nil
	}
	ifc, err := webInterfaceByName(host)
	if err != nil {
		if _, lerr := webLookupHost(host); lerr == nil {
			return []string{addr}, false, nil // a host name
		}
		if strings.Contains(host, ".") && !webVLAN(host) {
			return nil, true, fmt.Errorf("%w or host named %s (waiting for it)", errWebNoInterface, host)
		}
		return nil, true, fmt.Errorf("%w named %s (waiting for it)", errWebNoInterface, host)
	}
	list, err := webIfaceAddrs(ifc)
	if err != nil {
		return nil, true, err
	}
	var v4, v6 []string
	for _, a := range list {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		hp := net.JoinHostPort(ipn.IP.String(), port)
		switch {
		case ipn.IP.To4() != nil:
			v4 = append(v4, hp)
		default:
			v6 = append(v6, hp)
		}
	}
	if len(v4)+len(v6) == 0 {
		return nil, true, fmt.Errorf("%s %w", host, errWebNoAddress)
	}
	return append(v4, v6...), true, nil
}

// webVLAN: name looks like a VLAN device (eth0.2), not a dotted host name.
func webVLAN(name string) bool {
	dev, id, ok := strings.Cut(name, ".")
	if !ok || dev == "" || strings.Contains(id, ".") {
		return false
	}
	_, err := strconv.ParseUint(id, 10, 16)
	return err == nil
}

// webServing is where the web page is served now, for `linker web
// login-link` (LuCI's link to the page): serveWeb keeps it up to date.
type webServing struct {
	mu  sync.Mutex
	now *api.WebServing
}

func (w *webServing) set(v api.WebServing) {
	w.mu.Lock()
	w.now = &v
	w.mu.Unlock()
}

func (w *webServing) get() *api.WebServing {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.now == nil {
		return nil
	}
	v := *w.now
	v.Listening = slices.Clone(v.Listening)
	return &v
}

// webNow is where the page is served after a look at addr: the
// addresses listened on (in want's order), and why it is not served on
// the rest (err, or the listen errors in said).
func webNow(addr string, want []string, open map[string]net.Listener, err error, said map[string]string) api.WebServing {
	v := api.WebServing{Addr: addr}
	var why []string
	if err != nil {
		why = append(why, err.Error())
	}
	for _, a := range want {
		ln := open[a]
		if ln == nil {
			if msg := said[a]; msg != "" {
				why = append(why, msg)
			}
			continue
		}
		v.Listening = append(v.Listening, ln.Addr().String())
		if ta, ok := ln.Addr().(*net.TCPAddr); ok && ta.IP.IsUnspecified() {
			v.Any = true
		}
	}
	v.Error = strings.Join(why, "; ")
	return v
}

// serveWeb serves the web UI on addr until ctx ends. An address that does
// not exist yet (a LAN interface still coming up) is tried again; for an
// interface, the page follows its addresses as they change.
func serveWeb(ctx context.Context, s *Service, addr string) {
	handler := WebHandler(s)
	// One server per address, so that an address that goes away takes its
	// open connections with it: a browser kept on the old address by a
	// keep-alive connection would otherwise go on being served there.
	servers := map[string]*http.Server{}
	open := map[string]net.Listener{}
	said := map[string]string{} // the last error logged for an address
	say := func(key, msg string) {
		if said[key] != msg {
			said[key] = msg
			log.Printf("linkerd: web UI: %s", msg)
		}
	}
	noPassword := false
	wait := time.Second
	for {
		want, iface, err := webListenAddrs(addr)
		if err != nil {
			say(addr, err.Error())
		} else {
			delete(said, addr)
		}
		for a, ln := range open {
			if (err == nil || errors.Is(err, errWebNoAddress) || errors.Is(err, errWebNoInterface)) && !slices.Contains(want, a) {
				_ = servers[a].Close() // the address is gone: its listener and connections (Serve returns)
				_ = ln.Close()
				delete(open, a)
				delete(servers, a)
				log.Printf("linkerd: web UI: no longer on http://%s (the address is gone)", a)
			}
		}
		for _, a := range want {
			if open[a] != nil {
				continue
			}
			ln, lerr := net.Listen("tcp", a)
			if lerr != nil {
				say(a, lerr.Error())
				continue
			}
			delete(said, a)
			open[a] = ln
			srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
			servers[a] = srv
			log.Printf("linkerd: web UI on http://%s", ln.Addr())
			go func() {
				if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
					log.Printf("linkerd: web UI: %v", err)
				}
			}()
		}
		s.webServing.set(webNow(addr, want, open, err, said))
		if len(open) > 0 && !noPassword && len(readWebPassword(s.home)) == 0 {
			noPassword = true
			log.Printf("linkerd: web UI: no password yet; set one with `%s`", webPasswordCommand(s.home))
		}
		var next time.Duration
		switch {
		case err != nil || len(open) < len(want):
			next, wait = wait, min(wait*2, 30*time.Second)
			if iface {
				next = min(next, webIfaceCheck)
			}
		case iface:
			next, wait = webIfaceCheck, time.Second
		default:
			next = -1 // every address is served and none can change
		}
		var tick <-chan time.Time
		if next > 0 {
			tick = time.After(next)
		}
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			for _, srv := range servers {
				wg.Add(1)
				go func() { defer wg.Done(); _ = srv.Shutdown(sctx) }()
			}
			wg.Wait()
			return
		case <-tick:
		}
	}
}

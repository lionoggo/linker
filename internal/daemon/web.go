package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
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
)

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
		writeJSON(rw, http.StatusOK, api.WebState{PasswordSet: len(readWebPassword(w.s.home)) > 0, SignedIn: w.session(r) != ""})
		return
	case "/v1/web/login":
		if r.Method != http.MethodPost {
			writeError(rw, errorf(api.CodeBadRequest, "", "use POST"))
			return
		}
		w.login(rw, r)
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
	c, err := r.Cookie(webCookie)
	if err != nil || c.Value == "" {
		return ""
	}
	hash := string(readWebPassword(w.s.home))
	now := w.now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, se := range w.sessions {
		if hash == "" || se.hash != hash || now.Sub(se.seen) > webIdle || now.Sub(se.created) > webMaxAge {
			delete(w.sessions, id)
		}
	}
	for id, se := range w.sessions {
		if subtle.ConstantTimeCompare([]byte(id), []byte(c.Value)) == 1 {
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
		writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "no password is set", Suggestion: "on the router's console run: linker web password", ReasonCode: "web.no_password"})
		return
	}
	if !ok {
		log.Printf("linkerd: web: wrong password from %s", ip)
		writeError(rw, &api.Error{Code: api.CodeUnauthorized, Message: "wrong password", ReasonCode: "web.wrong_password"})
		return
	}
	id := newSessionID()
	w.mu.Lock()
	delete(w.fails, ip)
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
	writeJSON(rw, http.StatusOK, api.WebState{PasswordSet: true, SignedIn: true})
}

func newSessionID() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// webListenAddr turns addr into one to listen on: a host that names a
// network interface (br-lan:9099) stands for that interface's first IPv4
// address, or else its first IPv6 one.
func webListenAddr(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	if host == "" || net.ParseIP(host) != nil {
		return addr, nil
	}
	ifc, err := net.InterfaceByName(host)
	if err != nil {
		return addr, nil // a host name
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return "", err
	}
	var v6 string
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		if ipn.IP.To4() != nil {
			return net.JoinHostPort(ipn.IP.String(), port), nil
		}
		if v6 == "" {
			v6 = net.JoinHostPort(ipn.IP.String(), port)
		}
	}
	if v6 != "" {
		return v6, nil
	}
	return "", fmt.Errorf("%s has no address yet", host)
}

// serveWeb serves the web UI on addr until ctx ends. The address may not
// exist yet (a LAN interface still coming up): it keeps trying.
func serveWeb(ctx context.Context, s *Service, addr string) {
	srv := &http.Server{Handler: WebHandler(s), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	for wait := time.Second; ; wait = min(wait*2, 30*time.Second) {
		la, err := webListenAddr(addr)
		var ln net.Listener
		if err == nil {
			ln, err = net.Listen("tcp", la)
		}
		if err == nil {
			log.Printf("linkerd: web UI on http://%s", ln.Addr())
			if len(readWebPassword(s.home)) == 0 {
				log.Printf("linkerd: web UI: no password yet; set one with `linker web password`")
			}
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("linkerd: web UI: %v", err)
			}
			return
		}
		log.Printf("linkerd: web UI: %v; trying again in %s", err, wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

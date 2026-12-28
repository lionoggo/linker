package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

func webTestServer(t *testing.T) (*webServer, *httptest.Server, *time.Time) {
	t.Helper()
	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	w := newWebServer(s)
	w.now = func() time.Time { return now }
	srv := httptest.NewServer(w)
	t.Cleanup(srv.Close)
	return w, srv, &now
}

func webClient(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func webDo(t *testing.T, c *http.Client, method, url, body string, hdr ...string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(res.Body).Decode(&m)
	return res, m
}

func TestWebSignIn(t *testing.T) {
	w, srv, _ := webTestServer(t)
	c := webClient(t)

	// Nothing but the sign-in page before signing in.
	if res, _ := webDo(t, c, "GET", srv.URL+"/", ""); res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/login" {
		t.Fatalf("/ without a session: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/v1/status without a session: %d", res.StatusCode)
	}
	res, _ := webDo(t, c, "GET", srv.URL+"/login", "")
	if res.StatusCode != 200 || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("/login: %d, frame options %q", res.StatusCode, res.Header.Get("X-Frame-Options"))
	}
	// No password yet: nobody gets in, and the page says how to set one.
	if _, m := webDo(t, c, "GET", srv.URL+"/v1/web/state", ""); m["password_set"] != false {
		t.Fatalf("state %v", m)
	}
	if res, m := webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":""}`); res.StatusCode != 401 || m["reason_code"] != "web.no_password" {
		t.Fatalf("sign-in without a password set: %d %v", res.StatusCode, m)
	}

	if err := SetWebPassword(w.s.home, "short"); err == nil {
		t.Fatal("a 5-character password was taken")
	}
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(WebPasswordPath(w.s.home)); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
		t.Fatalf("password file: %v %v", fi, err)
	}
	if b, _ := os.ReadFile(WebPasswordPath(w.s.home)); strings.Contains(string(b), "correct horse") {
		t.Fatal("password stored in the clear")
	}
	if res, m := webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"wrong one"}`); res.StatusCode != 401 || m["reason_code"] != "web.wrong_password" {
		t.Fatalf("wrong password: %d %v", res.StatusCode, m)
	}
	res, _ = webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`)
	if res.StatusCode != 200 {
		t.Fatalf("sign-in: %d", res.StatusCode)
	}
	ck := res.Cookies()
	if len(ck) != 1 || !ck[0].HttpOnly || ck[0].SameSite != http.SameSiteStrictMode || len(ck[0].Value) != 64 {
		t.Fatalf("cookie %+v", ck)
	}

	// Signed in: the UI, the API, and /v1/app says it is the web UI.
	if res, _ := webDo(t, c, "GET", srv.URL+"/", ""); res.StatusCode != 200 {
		t.Fatalf("/ signed in: %d", res.StatusCode)
	}
	if res, m := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != 200 || m["version"] == nil {
		t.Fatalf("/v1/status signed in: %d %v", res.StatusCode, m)
	}
	if _, m := webDo(t, c, "GET", srv.URL+"/v1/app", ""); m["web"] != true || m["app"] != false {
		t.Fatalf("/v1/app %v", m)
	}
	// A page on another site cannot use the session.
	if res, _ := webDo(t, c, "POST", srv.URL+"/v1/core/stop", "", "Origin", "http://evil.example"); res.StatusCode != 401 {
		t.Fatalf("cross-site POST: %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "POST", srv.URL+"/v1/core/stop", "", "Sec-Fetch-Site", "cross-site"); res.StatusCode != 401 {
		t.Fatalf("cross-site POST (fetch metadata): %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "POST", srv.URL+"/v1/core/stop", "", "Origin", srv.URL); res.StatusCode != 200 {
		t.Fatalf("same-origin POST: %d", res.StatusCode)
	}
	// The bearer token of the loopback API is not how the web UI signs in.
	if res, _ := webDo(t, webClient(t), "GET", srv.URL+"/v1/status", "", "Authorization", "Bearer x"); res.StatusCode != 401 {
		t.Fatalf("bearer on the web address: %d", res.StatusCode)
	}

	// Signing out ends the session.
	webDo(t, c, "POST", srv.URL+"/v1/web/logout", "")
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != 401 {
		t.Fatalf("after sign-out: %d", res.StatusCode)
	}
}

func TestWebSessionEnds(t *testing.T) {
	w, srv, now := webTestServer(t)
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	signIn := func() *http.Client {
		c := webClient(t)
		if res, _ := webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`); res.StatusCode != 200 {
			t.Fatalf("sign-in: %d", res.StatusCode)
		}
		return c
	}
	ok := func(c *http.Client) bool {
		res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", "")
		return res.StatusCode == 200
	}

	// Idle too long.
	c := signIn()
	*now = now.Add(webIdle - time.Minute)
	if !ok(c) {
		t.Fatal("session ended before the idle time")
	}
	*now = now.Add(webIdle + time.Minute)
	if ok(c) {
		t.Fatal("idle session still works")
	}
	// Used all along, but too old.
	c = signIn()
	for i := 0; i < 15; i++ {
		*now = now.Add(webMaxAge / 14)
		ok(c)
	}
	if ok(c) {
		t.Fatal("session older than the maximum still works")
	}
	// A new password ends every session; removing it too.
	c = signIn()
	if err := SetWebPassword(w.s.home, "battery staple"); err != nil {
		t.Fatal(err)
	}
	if ok(c) {
		t.Fatal("session survived a new password")
	}
	c = webClient(t)
	webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"battery staple"}`)
	if err := SetWebPassword(w.s.home, ""); err != nil {
		t.Fatal(err)
	}
	if ok(c) {
		t.Fatal("session survived removing the password")
	}
	// Only so many sessions: the oldest goes.
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	first := signIn()
	for i := 0; i < webMaxSessions; i++ {
		*now = now.Add(time.Second)
		signIn()
	}
	if ok(first) {
		t.Fatal("the oldest session was kept past the limit")
	}
}

func TestWebSlowsWrongPasswords(t *testing.T) {
	w, srv, now := webTestServer(t)
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	c := webClient(t)
	try := func(pw string) (*http.Response, map[string]any) {
		return webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"`+pw+`"}`)
	}
	for i := 0; i < webFreeTries; i++ {
		if res, m := try("nope"); m["reason_code"] != "web.wrong_password" {
			t.Fatalf("try %d: %d %v", i+1, res.StatusCode, m)
		}
	}
	// Now even the right password waits.
	res, m := try("correct horse")
	if m["reason_code"] != "web.wait" || res.Header.Get("Retry-After") != "2" || m["retryable"] != true {
		t.Fatalf("after %d wrong tries: %v, Retry-After %q", webFreeTries, m, res.Header.Get("Retry-After"))
	}
	*now = now.Add(2 * time.Second)
	try("nope") // the wait doubles
	if res, _ := try("correct horse"); res.Header.Get("Retry-After") != "4" {
		t.Fatalf("second wait: Retry-After %q", res.Header.Get("Retry-After"))
	}
	*now = now.Add(4 * time.Second)
	if res, _ := try("correct horse"); res.StatusCode != 200 {
		t.Fatalf("right password after the wait: %d", res.StatusCode)
	}
	// Every address together: webGlobalTries wrong passwords a minute.
	w.mu.Lock()
	w.fails = map[string]*webFails{}
	w.global = webGlobalTries
	w.window = *now
	w.mu.Unlock()
	if _, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`); m["reason_code"] != "web.wait" {
		t.Fatalf("over the global limit: %v", m)
	}
	*now = now.Add(time.Minute + time.Second)
	if res, _ := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`); res.StatusCode != 200 {
		t.Fatalf("next minute: %d", res.StatusCode)
	}
}

func TestWebListenAddrs(t *testing.T) {
	for in, want := range map[string]string{"192.168.1.1:9099": "192.168.1.1:9099", ":9099": ":9099", "[::1]:9099": "[::1]:9099", "localhost:9099": "localhost:9099"} {
		if got, iface, err := webListenAddrs(in); err != nil || iface || len(got) != 1 || got[0] != want {
			t.Errorf("%s: %q %v %v, want %q", in, got, iface, err, want)
		}
	}
	lo := loopbackInterface(t)
	// An interface name stands for every address it has: IPv4 first,
	// then IPv6, link-local ones left out.
	fake := func(list ...string) {
		webIfaceAddrs = func(*net.Interface) ([]net.Addr, error) {
			var out []net.Addr
			for _, c := range list {
				ip, ipn, err := net.ParseCIDR(c)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, &net.IPNet{IP: ip, Mask: ipn.Mask})
			}
			return out, nil
		}
	}
	t.Cleanup(func() { webIfaceAddrs = func(ifc *net.Interface) ([]net.Addr, error) { return ifc.Addrs() } })
	fake("fe80::1/64", "fd12:3456::1/60", "192.168.1.1/24", "10.0.0.1/8")
	got, iface, err := webListenAddrs(lo + ":9099")
	if want := []string{"192.168.1.1:9099", "10.0.0.1:9099", "[fd12:3456::1]:9099"}; err != nil || !iface || !slices.Equal(got, want) {
		t.Fatalf("interface: %q %v %v, want %q", got, iface, err, want)
	}
	fake("fe80::1/64")
	if got, iface, err := webListenAddrs(lo + ":9099"); !errors.Is(err, errWebNoAddress) || !iface || got != nil {
		t.Fatalf("no address: %q %v %v", got, iface, err)
	}
}

// #317: a host that is no interface and no host name is an interface
// still to come, said plainly, not a DNS lookup error; the name is looked
// at again each time, so an interface that appears later is used.
func TestWebListenAddrsNoInterface(t *testing.T) {
	ifaces := map[string]*net.Interface{}
	oldLookup := webLookupHost
	webInterfaceByName = func(name string) (*net.Interface, error) {
		if ifc := ifaces[name]; ifc != nil {
			return ifc, nil
		}
		return nil, errors.New("route ip+net: no such network interface")
	}
	webLookupHost = func(host string) ([]string, error) {
		if host == "router.home" {
			return []string{"192.168.1.1"}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	webIfaceAddrs = func(*net.Interface) ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("192.168.15.1"), Mask: net.CIDRMask(24, 32)}}, nil
	}
	t.Cleanup(func() {
		webInterfaceByName = net.InterfaceByName
		webLookupHost = oldLookup
		webIfaceAddrs = func(ifc *net.Interface) ([]net.Addr, error) { return ifc.Addrs() }
	})
	for in, want := range map[string]string{
		"br-lan:9099":   "no interface named br-lan (waiting for it)",
		"eth0.2:9099":   "no interface named eth0.2 (waiting for it)",
		"lan.home:9099": "no interface or host named lan.home (waiting for it)",
	} {
		got, iface, err := webListenAddrs(in)
		if !errors.Is(err, errWebNoInterface) || err.Error() != want || !iface || got != nil {
			t.Errorf("%s: %q %v %v, want %q", in, got, iface, err, want)
		}
	}
	if got, iface, err := webListenAddrs("router.home:9099"); err != nil || iface || !slices.Equal(got, []string{"router.home:9099"}) {
		t.Errorf("a host name: %q %v %v", got, iface, err)
	}
	ifaces["br-lan"] = &net.Interface{Name: "br-lan"}
	if got, iface, err := webListenAddrs("br-lan:9099"); err != nil || !iface || !slices.Equal(got, []string{"192.168.15.1:9099"}) {
		t.Errorf("the interface came: %q %v %v", got, iface, err)
	}
}

// loopbackInterface is the name of the loopback interface (up everywhere).
func loopbackInterface(t *testing.T) string {
	t.Helper()
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 {
			return ifc.Name
		}
	}
	t.Skip("no loopback interface")
	return ""
}

// The web page on an interface answers on each of its addresses and
// follows them: a new address is served within a check, and one that is
// gone is no longer listened on (#317: the LAN address changed in LuCI
// after Linker started, and the page stayed on the old one).
func TestServeWebFollowsInterface(t *testing.T) {
	lo := loopbackInterface(t)
	// A second loopback address to move to (127.0.0.2: Linux and
	// Windows have all of 127/8; macOS has only 127.0.0.1).
	if ln, err := net.Listen("tcp", "127.0.0.2:0"); err != nil {
		t.Skip("127.0.0.2 is not usable here")
	} else {
		ln.Close()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	var mu sync.Mutex
	addrs := []string{"127.0.0.1"}
	webIfaceAddrs = func(*net.Interface) ([]net.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		var out []net.Addr
		for _, a := range addrs {
			out = append(out, &net.IPNet{IP: net.ParseIP(a), Mask: net.CIDRMask(8, 32)})
		}
		return out, nil
	}
	oldCheck := webIfaceCheck
	webIfaceCheck = 20 * time.Millisecond
	t.Cleanup(func() {
		webIfaceAddrs = func(ifc *net.Interface) ([]net.Addr, error) { return ifc.Addrs() }
		webIfaceCheck = oldCheck
	})
	set := func(list ...string) {
		mu.Lock()
		addrs = list
		mu.Unlock()
	}

	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { serveWeb(ctx, s, fmt.Sprintf("%s:%d", lo, port)); close(done) }()
	defer func() { cancel(); <-done }()

	c := &http.Client{Timeout: time.Second}
	answers := func(ip string) bool {
		res, err := c.Get(fmt.Sprintf("http://%s:%d/login", ip, port))
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for i := 0; i < 200; i++ {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	until("the page on the interface's address", func() bool { return answers("127.0.0.1") })
	if answers("127.0.0.2") {
		t.Fatal("the page answered on an address the interface does not have")
	}
	set("127.0.0.1", "127.0.0.2")
	until("a second address served", func() bool { return answers("127.0.0.2") && answers("127.0.0.1") })
	set("127.0.0.2")
	until("the old address let go", func() bool { return !answers("127.0.0.1") })
	if !answers("127.0.0.2") {
		t.Fatal("the new address stopped answering")
	}
	set() // no address for now: nothing listened on
	until("no address: nothing served", func() bool { return !answers("127.0.0.2") })
	set("127.0.0.1")
	until("an address again: served again", func() bool { return answers("127.0.0.1") })

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("serveWeb did not stop")
	}
	if answers("127.0.0.1") {
		t.Fatal("the page still answers after stopping")
	}
}

// #317: the web address names an interface that is not there yet (or
// never: a router without br-lan). login-link says so, and the page comes
// once the interface does.
func TestServeWebWaitsForInterface(t *testing.T) {
	lo := loopbackInterface(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	var mu sync.Mutex
	there := false
	oldLookup := webLookupHost
	webInterfaceByName = func(name string) (*net.Interface, error) {
		mu.Lock()
		defer mu.Unlock()
		if !there || name != "lan9" {
			return nil, errors.New("no such network interface")
		}
		return net.InterfaceByName(lo)
	}
	webLookupHost = func(host string) ([]string, error) { return nil, &net.DNSError{Err: "no such host", Name: host} }
	webIfaceAddrs = func(*net.Interface) ([]net.Addr, error) {
		return []net.Addr{&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)}}, nil
	}
	oldCheck := webIfaceCheck
	webIfaceCheck = 20 * time.Millisecond
	t.Cleanup(func() {
		webInterfaceByName = net.InterfaceByName
		webLookupHost = oldLookup
		webIfaceAddrs = func(ifc *net.Interface) ([]net.Addr, error) { return ifc.Addrs() }
		webIfaceCheck = oldCheck
	})

	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if web := s.WebLoginLink(api.WebLoginLinkRequest{DryRun: true}).Web; web != nil {
		t.Fatalf("no --web-addr: %+v", web)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	addr := fmt.Sprintf("lan9:%d", port)
	go func() { serveWeb(ctx, s, addr); close(done) }()
	defer func() { cancel(); <-done }()

	until := func(what string, ok func(*api.WebServing) bool) {
		t.Helper()
		for i := 0; i < 300; i++ {
			if web := s.WebLoginLink(api.WebLoginLinkRequest{DryRun: true}).Web; web != nil && ok(web) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%s: %+v", what, s.WebLoginLink(api.WebLoginLinkRequest{DryRun: true}).Web)
	}
	until("no interface: said so", func(w *api.WebServing) bool {
		return w.Addr == addr && len(w.Listening) == 0 && w.Error == "no interface named lan9 (waiting for it)"
	})
	mu.Lock()
	there = true
	mu.Unlock()
	want := fmt.Sprintf("127.0.0.1:%d", port)
	until("the interface came: served on it", func(w *api.WebServing) bool {
		return slices.Equal(w.Listening, []string{want}) && w.Error == "" && !w.Any
	})
	res, err := (&http.Client{Timeout: time.Second}).Get("http://" + want + "/login")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("login page: %d", res.StatusCode)
	}
}

// Wrong passwords sent at the same time from one address cannot all slip
// past the check while the first is still being compared.
func TestWebConcurrentTries(t *testing.T) {
	w, srv, _ := webTestServer(t)
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	const n = 40
	codes := make(chan string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":"nope"}`)
			codes <- fmt.Sprint(m["reason_code"])
		}()
	}
	wg.Wait()
	close(codes)
	compared := 0
	for c := range codes {
		if c == "web.wrong_password" {
			compared++
		} else if c != "web.wait" {
			t.Fatalf("unexpected answer %q", c)
		}
	}
	if compared == 0 || compared > webFreeTries {
		t.Fatalf("%d of %d concurrent wrong passwords were compared; want 1 to %d", compared, n, webFreeTries)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if f := w.fails["127.0.0.1"]; f == nil || f.busy || f.n != compared {
		t.Fatalf("fails %+v, compared %d", f, compared)
	}
}

// TestWebHeaderSession: behind a proxy that drops cookies (a myco page),
// the sign-in answer carries the session id and the X-Linker-Session
// header works in place of the cookie.
func TestWebHeaderSession(t *testing.T) {
	w, srv, _ := webTestServer(t)
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }} // no cookies
	res, m := webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`)
	id, _ := m["session"].(string)
	if res.StatusCode != 200 || len(id) != 64 {
		t.Fatalf("login: %d %v", res.StatusCode, m)
	}
	if res, m := webDo(t, c, "GET", srv.URL+"/v1/app", ""); res.StatusCode != 401 || m["reason_code"] != "web.signed_out" {
		t.Fatalf("no header: %d %v", res.StatusCode, m)
	}
	if res, m := webDo(t, c, "GET", srv.URL+"/v1/app", "", webHeader, "nope"); res.StatusCode != 401 {
		t.Fatalf("wrong header: %d %v", res.StatusCode, m)
	}
	if res, m := webDo(t, c, "GET", srv.URL+"/v1/web/state", "", webHeader, id); res.StatusCode != 200 || m["signed_in"] != true {
		t.Fatalf("state: %d %v", res.StatusCode, m)
	}
	if res, m := webDo(t, c, "GET", srv.URL+"/v1/app", "", webHeader, id); res.StatusCode != 200 || m["web"] != true {
		t.Fatalf("with header: %d %v", res.StatusCode, m)
	}
	// The page and its files load without a session; the page only when
	// it says its session comes in a header.
	if res, _ := webDo(t, c, "GET", srv.URL+"/?session=header", ""); res.StatusCode != 200 {
		t.Fatalf("page: %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/", ""); res.StatusCode != http.StatusFound {
		t.Fatalf("page without marker: %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status?session=header", ""); res.StatusCode != 401 {
		t.Fatalf("api with marker only: %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "POST", srv.URL+"/v1/web/logout", "", webHeader, id); res.StatusCode != 200 {
		t.Fatalf("logout: %d", res.StatusCode)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/app", "", webHeader, id); res.StatusCode != 401 {
		t.Fatalf("after logout: %d", res.StatusCode)
	}
}

// While no password is set, the state names the command that sets it for
// this daemon's folder: with --home unless it is the CLI's default (#235:
// a router's service keeps its data in /etc/linker).
func TestWebPasswordCommand(t *testing.T) {
	t.Setenv("LINKER_HOME", "")
	defer func(b string) { BuiltinHome = b }(BuiltinHome)

	w, srv, _ := webTestServer(t)
	_, st := webDo(t, webClient(t), http.MethodGet, srv.URL+"/v1/web/state", "")
	want := "linker --home " + w.s.home + " web password"
	if st["password_set"] != false || st["password_command"] != want {
		t.Fatalf("state %v, want password_command %q", st, want)
	}
	res, m := webDo(t, webClient(t), http.MethodPost, srv.URL+"/v1/web/login", `{"password":"whatever-123"}`)
	if res.StatusCode != http.StatusUnauthorized || !strings.Contains(fmt.Sprint(m), want) {
		t.Fatalf("login without a password: %d %v", res.StatusCode, m)
	}

	BuiltinHome = w.s.home
	if got := webPasswordCommand(w.s.home); got != "linker web password" {
		t.Fatalf("default folder: %q", got)
	}
	if err := SetWebPassword(w.s.home, "a-good-password"); err != nil {
		t.Fatal(err)
	}
	_, st = webDo(t, webClient(t), http.MethodGet, srv.URL+"/v1/web/state", "")
	if st["password_set"] != true || st["password_command"] != nil {
		t.Fatalf("state with a password: %v", st)
	}
}

// A one-time sign-in link (OpenWrt's LuCI menu entry): made only with the
// API token, works once, within webLinkTTL, with or without a password.
func TestWebLoginLink(t *testing.T) {
	w, srv, now := webTestServer(t)
	apiSrv := httptest.NewServer(Handler(w.s, "tok"))
	t.Cleanup(apiSrv.Close)
	anon := webClient(t)

	// Only the API address with its token makes links.
	if res, _ := webDo(t, anon, "POST", apiSrv.URL+"/v1/web/login-link", ""); res.StatusCode != 401 {
		t.Fatalf("login-link without the token: %d", res.StatusCode)
	}
	if _, m := webDo(t, anon, "POST", apiSrv.URL+"/v1/web/login-link", `{"dry_run":true}`, "Authorization", "Bearer tok"); m["code"] != nil || m["dry_run"] != true || m["expires_in"] != float64(60) {
		t.Fatalf("dry run: %v", m)
	}
	res, m := webDo(t, anon, "POST", apiSrv.URL+"/v1/web/login-link", "", "Authorization", "Bearer tok")
	code, _ := m["code"].(string)
	if res.StatusCode != 200 || len(code) != 64 || m["path"] != "/login#code="+code {
		t.Fatalf("login-link: %d %v", res.StatusCode, m)
	}
	// The web address never makes one, signed in or not.
	if res, m := webDo(t, anon, "POST", srv.URL+"/v1/web/login-link", ""); res.StatusCode != 401 || m["code"] != nil {
		t.Fatalf("login-link on the web address: %d %v", res.StatusCode, m)
	}

	// No password set yet: the link still lets the browser in.
	c := webClient(t)
	res, m = webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"code":"`+code+`"}`)
	if res.StatusCode != 200 || m["signed_in"] != true || m["password_set"] != false || len(res.Cookies()) != 1 {
		t.Fatalf("sign-in with a link: %d %v", res.StatusCode, m)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != 200 {
		t.Fatalf("/v1/status after a link: %d", res.StatusCode)
	}
	if res, m := webDo(t, c, "POST", srv.URL+"/v1/web/login-link", "", "Origin", srv.URL); res.StatusCode != 401 || m["code"] != nil {
		t.Fatalf("login-link from a signed-in browser: %d %v", res.StatusCode, m)
	}
	// Once only.
	if res, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"code":"`+code+`"}`); res.StatusCode != 401 || m["reason_code"] != "web.link_invalid" {
		t.Fatalf("a used link: %d %v", res.StatusCode, m)
	}
	if res, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"code":"`+strings.Repeat("0", 64)+`"}`); res.StatusCode != 401 || m["reason_code"] != "web.link_invalid" {
		t.Fatalf("a made-up link: %d %v", res.StatusCode, m)
	}
	// Still nobody gets in with a password while none is set.
	if res, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":""}`); res.StatusCode != 401 || m["reason_code"] != "web.no_password" {
		t.Fatalf("empty password with none set: %d %v", res.StatusCode, m)
	}

	// Setting a password ends the session the link opened.
	if err := SetWebPassword(w.s.home, "correct horse"); err != nil {
		t.Fatal(err)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != 401 {
		t.Fatalf("link session after a password was set: %d", res.StatusCode)
	}
	// With a password: links still work, and the password is unchanged.
	c = webClient(t)
	if res, m := webDo(t, c, "POST", srv.URL+"/v1/web/login", `{"code":"`+w.s.webLinks.newCode(*now)+`"}`); res.StatusCode != 200 || m["password_set"] != true {
		t.Fatalf("link with a password set: %d %v", res.StatusCode, m)
	}
	if res, _ := webDo(t, c, "GET", srv.URL+"/v1/status", ""); res.StatusCode != 200 {
		t.Fatalf("/v1/status after a link: %d", res.StatusCode)
	}
	if res, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":"wrong one"}`); res.StatusCode != 401 || m["reason_code"] != "web.wrong_password" {
		t.Fatalf("wrong password: %d %v", res.StatusCode, m)
	}
	if res, _ := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"password":"correct horse"}`); res.StatusCode != 200 {
		t.Fatalf("right password: %d", res.StatusCode)
	}

	// Expired.
	old := w.s.webLinks.newCode(*now)
	*now = now.Add(webLinkTTL)
	if res, m := webDo(t, webClient(t), "POST", srv.URL+"/v1/web/login", `{"code":"`+old+`"}`); res.StatusCode != 401 || m["reason_code"] != "web.link_invalid" {
		t.Fatalf("an expired link: %d %v", res.StatusCode, m)
	}
	// Only so many open at a time: the oldest goes.
	first := w.s.webLinks.newCode(*now)
	for i := 0; i < webMaxLinks; i++ {
		*now = now.Add(time.Millisecond)
		w.s.webLinks.newCode(*now)
	}
	if w.s.webLinks.take(first, *now) {
		t.Fatal("the oldest link was kept past the limit")
	}
	if n := len(w.s.webLinks.codes); n != webMaxLinks {
		t.Fatalf("%d links open, want %d", n, webMaxLinks)
	}
}

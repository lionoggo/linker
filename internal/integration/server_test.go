package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/secretstore"
)

// The daemon as `linker server install` runs it: a temp home, the web UI on
// a test port, the password set with the CLI. A browser gets nothing but
// the sign-in page until it signs in with that password.
func TestServerWebUIRequiresThePassword(t *testing.T) {
	h := newHarness(t) // only for its CLI runner and home layout
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\n", freePort(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := h.runIn("s3cret-pw\n", "--home", home, "web", "password"); code != 0 {
		t.Fatalf("web password: %d %s", code, errs)
	}
	svc, err := daemon.New(daemon.Config{Home: home, Core: singbox.New(), SystemProxy: &fakeProxy{},
		Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets")), Server: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	webAddr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: fmt.Sprintf("127.0.0.1:%d", freePort(t)), WebAddr: webAddr, Ready: ready})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		svc.Shutdown()
	})
	<-ready
	base := "http://" + webAddr
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	do := func(method, path, body string) (*http.Response, map[string]any) {
		t.Helper()
		var res *http.Response
		var err error
		for i := 0; i < 50; i++ { // the web listener starts beside the API
			req, _ := http.NewRequest(method, base+path, strings.NewReader(body))
			if body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			if res, err = c.Do(req); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		return res, m
	}

	if res, _ := do("GET", "/", ""); res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/login" {
		t.Fatalf("/ signed out: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res, m := do("GET", "/v1/status", ""); res.StatusCode != http.StatusUnauthorized || m["reason_code"] != "web.signed_out" {
		t.Fatalf("/v1/status signed out: %d %v", res.StatusCode, m)
	}
	// The API token works on the API address, never on the web one.
	tok := readToken(t, home)
	req, _ := http.NewRequest("GET", base+"/v1/status", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	if res, err := c.Do(req); err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bearer on the web address: %v %v", err, res)
	}
	if res, m := do("POST", "/v1/web/login", `{"password":"wrong"}`); res.StatusCode != http.StatusUnauthorized || m["reason_code"] != "web.wrong_password" {
		t.Fatalf("wrong password: %d %v", res.StatusCode, m)
	}
	if res, m := do("POST", "/v1/web/login", `{"password":"s3cret-pw"}`); res.StatusCode != http.StatusOK || m["signed_in"] != true {
		t.Fatalf("sign in: %d %v", res.StatusCode, m)
	}
	if res, m := do("GET", "/v1/status", ""); res.StatusCode != http.StatusOK || m["mode"] != "rule" {
		t.Fatalf("/v1/status signed in: %d %v", res.StatusCode, m)
	}
	if _, m := do("GET", "/v1/app", ""); m["server"] != true || m["web"] != true || m["app"] != false {
		t.Fatalf("/v1/app: %v", m)
	}
	if res, _ := do("GET", "/", ""); res.StatusCode != http.StatusOK {
		t.Fatalf("UI signed in: %d", res.StatusCode)
	}
}

func readToken(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(daemon.EndpointPath(home))
	if err != nil {
		t.Fatal(err)
	}
	var ep daemon.Endpoint
	if err := json.Unmarshal(b, &ep); err != nil {
		t.Fatal(err)
	}
	return ep.Token
}

// OpenWrt's LuCI menu entry: `linker web login-link` (root, through the
// API token) gives a code that signs a browser in on the web address once,
// even before any web password is set.
func TestWebLoginLinkFromCLI(t *testing.T) {
	h := newHarness(t)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\n", freePort(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := daemon.New(daemon.Config{Home: home, Core: singbox.New(), SystemProxy: &fakeProxy{},
		Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	webAddr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: fmt.Sprintf("127.0.0.1:%d", freePort(t)), WebAddr: webAddr, Ready: ready})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		svc.Shutdown()
	})
	<-ready
	link := func() string {
		t.Helper()
		code, out, errs := h.run("--home", home, "web", "login-link")
		var l struct {
			Code      string `json:"code"`
			Path      string `json:"path"`
			ExpiresIn int    `json:"expires_in"`
		}
		if code != 0 || json.Unmarshal([]byte(out), &l) != nil || len(l.Code) != 64 || l.Path != "/login#code="+l.Code || l.ExpiresIn != 60 {
			t.Fatalf("web login-link: %d %s %s", code, out, errs)
		}
		return l.Code
	}
	login := func(c *http.Client, body string) (*http.Response, map[string]any) {
		t.Helper()
		var res *http.Response
		var err error
		for i := 0; i < 50; i++ { // the web listener starts beside the API
			req, _ := http.NewRequest("POST", "http://"+webAddr+"/v1/web/login", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if res, err = c.Do(req); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(res.Body).Decode(&m)
		return res, m
	}
	if code, out, _ := h.run("--home", home, "web", "login-link", "--dry-run"); !strings.Contains(out, `"dry_run": true`) || strings.Contains(out, `"code"`) {
		t.Fatalf("dry run: %d %s", code, out)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	code := link()
	if res, m := login(c, `{"code":"`+code+`"}`); res.StatusCode != http.StatusOK || m["signed_in"] != true || m["password_set"] != false {
		t.Fatalf("sign in with the link: %d %v", res.StatusCode, m)
	}
	res, err := c.Get("http://" + webAddr + "/v1/status")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("/v1/status after the link: %v %v", err, res)
	}
	res.Body.Close()
	if res, m := login(&http.Client{Timeout: 5 * time.Second}, `{"code":"`+code+`"}`); res.StatusCode != http.StatusUnauthorized || m["reason_code"] != "web.link_invalid" {
		t.Fatalf("the same link again: %d %v", res.StatusCode, m)
	}
	// With a password set, a new link works too.
	if code, _, errs := h.runIn("s3cret-pw\n", "--home", home, "web", "password"); code != 0 {
		t.Fatalf("web password: %d %s", code, errs)
	}
	if res, m := login(&http.Client{Timeout: 5 * time.Second}, `{"code":"`+link()+`"}`); res.StatusCode != http.StatusOK || m["password_set"] != true {
		t.Fatalf("link with a password: %d %v", res.StatusCode, m)
	}
}

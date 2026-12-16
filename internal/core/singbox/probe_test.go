package singbox

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// A probe through a direct outbound reaches a local TLS server (named
// example.com:443 for the probe's own checks, which stay as they are):
// allowed headers go, others are dropped, cookies never come back,
// redirects follow only when asked and only to https, and the body is
// capped.
func TestProbeThroughDirectOutbound(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/headers":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "x"})
			w.Header().Set("X-Region", "jp")
			fmt.Fprintf(w, "ua=%s;al=%s;cookie=%s;auth=%s;x=%s", r.Header.Get("User-Agent"), r.Header.Get("Accept-Language"),
				r.Header.Get("Cookie"), r.Header.Get("Authorization"), r.Header.Get("X-Custom"))
		case "/redirect":
			http.Redirect(w, r, "https://example.com/jp/title", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://example.com/jp/title", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "https://example.com/loop", http.StatusFound)
		case "/jp/title":
			fmt.Fprint(w, "ok")
		case "/to":
			// A redirect to an address or a local name (?where=...).
			http.Redirect(w, r, r.URL.Query().Get("where"), http.StatusFound)
		case "/big":
			fmt.Fprint(w, strings.Repeat("a", 5000))
		}
	}))
	defer srv.Close()
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs

	c := New()
	cfg := fmt.Sprintf(`{"log":{"level":"error"},"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":%d}],"outbounds":[{"type":"direct","tag":"DIRECT"}]}`, freePort(t))
	if err := c.Start([]byte(cfg)); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	addr := strings.TrimPrefix(srv.URL, "https://")
	c.probeTest = &probeHook{
		dialAddr: func(a string) string {
			if a == "example.com:443" {
				return addr
			}
			return "127.0.0.1:1" // anything else fails
		},
		tls: &tls.Config{RootCAs: pool},
	}
	ctx := context.Background()
	probe := func(r core.ProbeRequest) core.ProbeResponse {
		t.Helper()
		if r.Method == "" {
			r.Method = "GET"
		}
		resp, err := c.Probe(ctx, "DIRECT", r)
		if err != nil {
			t.Fatalf("%s: %v", r.URL, err)
		}
		return resp
	}

	r := probe(core.ProbeRequest{URL: "https://example.com/headers", Header: map[string]string{
		"user-agent": "Mozilla/5.0 test", "Accept-Language": "en", "Cookie": "a=b", "Authorization": "Bearer x", "X-Custom": "y"}})
	if got := string(r.Body); got != "ua=Mozilla/5.0 test;al=en;cookie=;auth=;x=" {
		t.Fatalf("headers sent: %s", got)
	}
	if _, ok := r.Header["Set-Cookie"]; ok || r.Header["X-Region"] != "jp" || r.Status != 200 {
		t.Fatalf("response headers: %v", r.Header)
	}

	if r := probe(core.ProbeRequest{URL: "https://example.com/redirect"}); r.Status != http.StatusFound || r.Header["Location"] != "https://example.com/jp/title" {
		t.Fatalf("not following: %d %v", r.Status, r.Header)
	}
	if r := probe(core.ProbeRequest{URL: "https://example.com/redirect", FollowRedirects: true}); r.Status != 200 || r.FinalURL != "https://example.com/jp/title" || string(r.Body) != "ok" {
		t.Fatalf("following: %d %s %q", r.Status, r.FinalURL, r.Body)
	}
	if r := probe(core.ProbeRequest{URL: "https://example.com/plain", FollowRedirects: true}); r.Status != http.StatusFound || r.FinalURL != "https://example.com/plain" {
		t.Fatalf("a redirect to http was followed: %d %s", r.Status, r.FinalURL)
	}
	if r := probe(core.ProbeRequest{URL: "https://example.com/loop", FollowRedirects: true}); r.Status != http.StatusFound {
		t.Fatalf("redirect loop: %d", r.Status)
	}
	// Redirects to addresses and local names are not followed: the
	// redirect is the answer, and nothing is dialled there.
	for _, where := range []string{"https://127.0.0.1/x", "https://[::1]/x", "https://10.0.0.1/x", "https://localhost/x",
		"https://printer.local/x", "https://intranet/x", "https://example.com:8443/x"} {
		u := "https://example.com/to?where=" + url.QueryEscape(where)
		if r := probe(core.ProbeRequest{URL: u, FollowRedirects: true}); r.Status != http.StatusFound || r.FinalURL != u || r.Header["Location"] != where {
			t.Fatalf("redirect to %s: %d %s", where, r.Status, r.FinalURL)
		}
	}

	if r := probe(core.ProbeRequest{URL: "https://example.com/big", MaxBody: 1000}); len(r.Body) != 1000 || !r.Truncated {
		t.Fatalf("cap: %d %v", len(r.Body), r.Truncated)
	}
	if r := probe(core.ProbeRequest{URL: "https://example.com/big"}); len(r.Body) != 5000 || r.Truncated {
		t.Fatalf("default cap: %d %v", len(r.Body), r.Truncated)
	}
	if r := probe(core.ProbeRequest{Method: "HEAD", URL: "https://example.com/big"}); r.Status != 200 || len(r.Body) != 0 {
		t.Fatalf("HEAD: %d %d", r.Status, len(r.Body))
	}

	// The limits hold whatever the hook maps.
	for _, bad := range []core.ProbeRequest{
		{Method: "POST", URL: "https://example.com/headers"},
		{Method: "GET", URL: "http://example.com/headers"},
		{Method: "GET", URL: "https://example.com:8443/headers"},
		{Method: "GET", URL: "https://127.0.0.1/headers"},
		{Method: "GET", URL: "https://localhost/headers"},
		{Method: "GET", URL: "https://example.com/big", MaxBody: core.MaxProbeBody + 1},
	} {
		if _, err := c.Probe(ctx, "DIRECT", bad); err == nil {
			t.Errorf("%s %s accepted", bad.Method, bad.URL)
		}
	}
	if _, err := c.Probe(ctx, "nope", core.ProbeRequest{Method: "GET", URL: "https://example.com/headers"}); err == nil {
		t.Error("unknown outbound accepted")
	}
}

func TestProbeNeedsRunningCore(t *testing.T) {
	if _, err := New().Probe(context.Background(), "DIRECT", core.ProbeRequest{Method: "GET", URL: "https://example.com/"}); err != core.ErrNotRunning {
		t.Fatalf("err = %v", err)
	}
}

package singbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

// TestLANSourcesOnly: the ports allow_lan opens without a password take
// connections from local networks only. A test has no second network to
// connect from, so the refusing run narrows the allowed sources to a
// documentation range, making this computer's own loopback "elsewhere".
func TestLANSourcesOnly(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer target.Close()
	port, socks, httpPort := freePort(t), freePort(t), freePort(t)
	b := compileProfile(t, fmt.Sprintf(`mode: direct
listen: 127.0.0.1:%d
socks_listen: 127.0.0.1:%d
http_listen: 127.0.0.1:%d
allow_lan: true
`, port, socks, httpPort), compile.Options{})
	ctx, cancel := context.WithCancel(New().baseContext())
	defer cancel()
	opts, err := parse(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(lanSourceRules(opts)) != 1 {
		t.Fatalf("no LAN source rule found in the compiled config:\n%s", b)
	}
	proxies := map[string]*url.URL{
		"mixed (HTTP)":  {Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)},
		"mixed (SOCKS)": {Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", port)},
		"socks port":    {Scheme: "socks5", Host: fmt.Sprintf("127.0.0.1:%d", socks)},
		"http port":     {Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", httpPort)},
	}
	get := func(proxy *url.URL) error {
		hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
		resp, err := hc.Get(target.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || string(body) != "ok" {
			return fmt.Errorf("status %d %q", resp.StatusCode, body)
		}
		return nil
	}

	t.Run("loopback is local", func(t *testing.T) {
		c := New()
		if err := c.Start(b); err != nil {
			t.Fatal(err)
		}
		defer c.Stop()
		for name, p := range proxies {
			if err := get(p); err != nil {
				t.Errorf("%s from 127.0.0.1: %v", name, err)
			}
		}
	})

	t.Run("elsewhere is refused", func(t *testing.T) {
		var mu sync.Mutex
		var lines []string
		c := New()
		c.SetLogSink(func(l core.LogLine) {
			mu.Lock()
			lines = append(lines, l.Text)
			mu.Unlock()
		})
		if err := c.Start(narrowSources(t, b, "192.0.2.0/24", "::ffff:192.0.2.0/120")); err != nil {
			t.Fatal(err)
		}
		defer c.Stop()
		for name, p := range proxies {
			if err := get(p); err == nil {
				t.Errorf("%s from 127.0.0.1 went through", name)
			}
		}
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, l := range lines {
			if strings.Contains(l, "port shared with the LAN") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d log lines about refusals, want 1 (one a minute):\n%s", n, strings.Join(lines, "\n"))
		}
	})
}

// narrowSources replaces the allowed sources of the LAN source rule.
func narrowSources(t *testing.T, config []byte, cidrs ...string) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(config, &m); err != nil {
		t.Fatal(err)
	}
	rules := m["route"].(map[string]any)["rules"].([]any)
	first := rules[0].(map[string]any)
	first["rules"].([]any)[1].(map[string]any)["source_ip_cidr"] = cidrs
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRefusalLogOnceAMinute(t *testing.T) {
	now := time.Unix(1000, 0)
	var lines []string
	l := &refusalLog{logf: func(s string) { lines = append(lines, s) }, every: time.Minute, now: func() time.Time { return now }}
	from := netip.MustParseAddr("203.0.113.9")
	for range 5 {
		l.refused(from)
	}
	now = now.Add(61 * time.Second)
	l.refused(from)
	if len(lines) != 2 || strings.Contains(lines[0], "more") || !strings.Contains(lines[1], "and 4 more") || !strings.Contains(lines[1], "203.0.113.9") {
		t.Fatalf("lines:\n%s", strings.Join(lines, "\n"))
	}
}

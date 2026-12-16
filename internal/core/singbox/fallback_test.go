package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/interrupt"
	"github.com/sagernet/sing-box/log"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/compile"
)

// fakeMember is enough of an outbound for the selection logic.
type fakeMember struct {
	adapter.Outbound
	tag string
}

func (f fakeMember) Tag() string       { return f.tag }
func (f fakeMember) Type() string      { return "fake" }
func (f fakeMember) Network() []string { return []string{N.NetworkTCP, N.NetworkUDP} }

func newTestFallback(tags ...string) *fallback {
	f := &fallback{tags: tags, health: make([]memberHealth, len(tags)), wake: make(chan struct{}, 1), interval: time.Minute,
		logger: log.NewNOPFactory().Logger(), lastUsed: time.Now()}
	for _, t := range tags {
		f.members = append(f.members, fakeMember{tag: t})
	}
	return f
}

func TestFallbackSelection(t *testing.T) {
	f := newTestFallback("A", "B", "C")
	now := func() string { return f.Selected("").Tag() }
	if now() != "A" {
		t.Fatalf("untested: %s", now())
	}
	ctx := context.Background()
	refused := errors.New("connection refused")
	// Fewer than three failures in a row keep A; a success resets the count.
	f.result(ctx, 0, N.NetworkTCP, refused)
	f.result(ctx, 0, N.NetworkTCP, refused)
	f.result(ctx, 0, N.NetworkTCP, nil)
	f.result(ctx, 0, N.NetworkTCP, refused)
	f.result(ctx, 0, N.NetworkTCP, refused)
	if now() != "A" || len(f.Unhealthy()) != 0 {
		t.Fatalf("two failures switched: %s %v", now(), f.Unhealthy())
	}
	// The third in a row takes A down, and asks for a check.
	f.result(ctx, 0, N.NetworkTCP, refused)
	if now() != "B" || !strings.Contains(f.Unhealthy()["A"], "3 connection failures") {
		t.Fatalf("after three failures: %s %v", now(), f.Unhealthy())
	}
	select {
	case <-f.wake:
	default:
		t.Fatal("no check requested")
	}
	// Health checks: B down too goes to C; A back goes back to A.
	f.health[1] = memberHealth{tested: true, reason: "health check failed: timeout", downAt: time.Now()}
	f.health[2] = memberHealth{tested: true, up: true}
	if now() != "C" {
		t.Fatalf("B down: %s", now())
	}
	f.health[0] = memberHealth{tested: true, up: true}
	if now() != "A" {
		t.Fatalf("A back: %s", now())
	}
	// Everything down: the one that went down longest ago, not nothing.
	old := time.Now().Add(-time.Hour)
	f.health[0] = memberHealth{tested: true, reason: "x", downAt: time.Now()}
	f.health[1] = memberHealth{tested: true, reason: "x", downAt: old}
	f.health[2] = memberHealth{tested: true, reason: "x", downAt: time.Now()}
	if now() != "B" {
		t.Fatalf("all down: %s", now())
	}
	// A connection that gets through a down member brings it back.
	f.result(ctx, 1, N.NetworkTCP, nil)
	if _, down := f.Unhealthy()["B"]; down {
		t.Fatal("B still down after a successful connection")
	}
	// Closed or canceled connections are not failures.
	g := newTestFallback("A", "B")
	for i := 0; i < 5; i++ {
		g.result(ctx, 0, N.NetworkTCP, context.Canceled)
	}
	if g.Selected("").Tag() != "A" {
		t.Fatal("canceled connections counted as failures")
	}
}

func TestNamedDNSFallbackClosesPreviousMember(t *testing.T) {
	f := newTestFallback("A", "B")
	f.dnsConns = map[string]*interrupt.Group{N.NetworkTCP: interrupt.NewGroup(), N.NetworkUDP: interrupt.NewGroup()}
	i, _, old := f.use(context.Background(), N.NetworkTCP)
	conn, peer := net.Pipe()
	defer peer.Close()
	pool := old.NewConn(conn, false)
	defer pool.Close()
	for j := 0; j < fallbackMaxFailures; j++ {
		f.result(context.Background(), i, N.NetworkTCP, errors.New("connection refused"))
	}
	i, ob, next := f.use(context.Background(), N.NetworkTCP)
	if i != 1 || ob.Tag() != "B" || next == old {
		t.Fatal("DNS would still use the previous fallback generation")
	}
	_ = peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("pooled DNS connection through previous member was not closed: %v", err)
	}
}

// TestEndToEndFallback runs real traffic through a fallback group: the
// first member goes down and the second takes over; the first comes back
// and takes over again. All on 127.0.0.1.
func TestEndToEndFallback(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()
	portA, serverA := serverOnFreePort(t, "fb-secret")
	portB, _ := serverOnFreePort(t, "fb-secret")
	mixed := freePort(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
test_url: %s/generate_204
proxies:
  - {name: A, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: fb-secret}
  - {name: B, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: fb-secret}
groups:
  - {name: Backup, type: fallback, proxies: [A, B], interval: 1s, timeout: 2000}
rules:
  - MATCH,Backup
`, mixed, backend.URL, portA, portB)
	cfg := compileProfile(t, y, compile.Options{})
	if !strings.Contains(string(cfg), `"type": "linker-fallback"`) {
		t.Fatalf("not compiled as linker-fallback:\n%s", cfg)
	}
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 3 * time.Second}
	state := func() (string, map[string]string) {
		gs, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			if g.Name == "Backup" {
				if g.Type != "fallback" {
					t.Fatalf("type %q", g.Type)
				}
				return g.Now, g.Unhealthy
			}
		}
		t.Fatal("group Backup missing")
		return "", nil
	}
	waitFor := func(want string, what string) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			resp, err := client.Get(backend.URL)
			if err == nil {
				resp.Body.Close()
			}
			if now, _ := state(); now == want && err == nil {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		now, down := state()
		t.Fatalf("%s: now %q, unhealthy %v", what, now, down)
	}
	waitFor("A", "both up")

	// A goes down: B takes over, and A is reported with a reason.
	serverA.Stop()
	waitFor("B", "A down")
	if _, down := state(); down["A"] == "" {
		t.Fatalf("no reason for A: %v", down)
	}
	// A comes back on the same port: it takes over again.
	startServer(t, portA, "fb-secret")
	waitFor("A", "A back")
	if _, down := state(); len(down) != 0 {
		t.Fatalf("still unhealthy: %v", down)
	}
}

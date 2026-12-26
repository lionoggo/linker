package singbox

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

// TestAppNamedAfterRouting: without a rule that needs the app, sing-box
// routes a connection without looking its app up; the core looks it up
// afterwards, and the open connection and then the closed one show it.
// With an app rule, sing-box looks it up first, as before.
func TestAppNamedAfterRouting(t *testing.T) {
	srv, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		for {
			c, err := srv.Accept()
			if err != nil {
				return
			}
			go func() {
				_, _ = io.Copy(io.Discard, c)
				_ = c.Close()
			}()
		}
	}()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app := strings.TrimSuffix(filepath.Base(exe), ".exe")

	for _, tc := range []struct {
		name, rules string
		router      bool // sing-box looks the app up before routing
	}{
		{"no app rule", `[]`, false},
		{"app rule", `[{"process_name":["no-such-app"],"action":"reject"}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port := freePort(t)
			cfg := fmt.Sprintf(`{"log":{"level":"error"},
"inbounds":[{"type":"mixed","tag":"mixed-in","listen":"127.0.0.1","listen_port":%d}],
"outbounds":[{"type":"direct","tag":"DIRECT"}],
"route":{"rules":%s,"final":"DIRECT"}}`, port, tc.rules)
			c := New()
			if err := c.Start([]byte(cfg)); err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			if c.owner == nil {
				t.Skip("no way to name a connection's app on this system")
			}
			if got := c.owner.routerLooks(); got != tc.router {
				t.Fatalf("sing-box looks apps up: %v, want %v", got, tc.router)
			}
			conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", srv.Addr(), srv.Addr())
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("CONNECT: %v %v", resp, err)
			}
			named := func(p string) bool {
				return strings.TrimSuffix(filepath.Base(p), ".exe") == app
			}
			var open string
			deadline := time.Now().Add(5 * time.Second)
			for open == "" && time.Now().Before(deadline) {
				list, err := c.Connections()
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range list {
					if x.DestPort == fmt.Sprint(srv.Addr().(*net.TCPAddr).Port) && x.Process != "" {
						open = x.Process
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !named(open) {
				t.Fatalf("open connection's app: %q, want %s", open, app)
			}
			_ = conn.Close()
			var closed string
			deadline = time.Now().Add(5 * time.Second)
			for closed == "" && time.Now().Before(deadline) {
				list, _, err := c.ClosedConnections(0)
				if err != nil {
					t.Fatal(err)
				}
				for _, x := range list {
					if x.DestPort == fmt.Sprint(srv.Addr().(*net.TCPAddr).Port) {
						closed = x.Process
					}
				}
				time.Sleep(20 * time.Millisecond)
			}
			if !named(closed) {
				t.Fatalf("closed connection's app: %q, want %s", closed, app)
			}
		})
	}
}

// countingSearcher names every socket "app" and counts its lookups and
// when each batch began.
type countingSearcher struct {
	mu    sync.Mutex
	calls []time.Time
}

func (s *countingSearcher) FindProcessInfo(context.Context, string, netip.AddrPort, netip.AddrPort) (*adapter.ConnectionOwner, error) {
	s.mu.Lock()
	s.calls = append(s.calls, time.Now())
	s.mu.Unlock()
	return &adapter.ConnectionOwner{ProcessPath: "/bin/app"}, nil
}
func (s *countingSearcher) ResetCache()  {}
func (s *countingSearcher) Close() error { return nil }

// TestOwnerLookupBatches: a lookup after a quiet moment starts at once;
// lookups that come while one ran wait for ownerGap and go together;
// connections closed by their turn are not looked up.
func TestOwnerLookupBatches(t *testing.T) {
	defer func(d time.Duration) { ownerGap = d }(ownerGap)
	ownerGap = 300 * time.Millisecond
	s := &countingSearcher{}
	o := &ownerLookup{searcher: s, routerLooks: func() bool { return false }, jobs: make(chan ownerJob, ownerQueue), stop: make(chan struct{}), done: make(chan struct{})}
	go o.run()
	defer o.Close()

	var mu sync.Mutex
	named := map[int]string{}
	md := adapter.InboundContext{Network: "tcp", Source: M.ParseSocksaddrHostPort("127.0.0.1", 40000)}
	add := func(i int, open bool) {
		o.later(md, func() bool { return open }, func(p string) {
			mu.Lock()
			named[i] = p
			mu.Unlock()
		})
	}
	start := time.Now()
	add(0, true)
	waitFor := func(n int) {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			s.mu.Lock()
			got := len(s.calls)
			s.mu.Unlock()
			if got >= n {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("lookups: want %d", n)
	}
	waitFor(1)
	s.mu.Lock()
	first := s.calls[0]
	s.mu.Unlock()
	if d := first.Sub(start); d > ownerGap/2 {
		t.Fatalf("the first lookup waited %v", d)
	}
	for i := 1; i <= 5; i++ {
		add(i, i != 3) // the third closed before its turn
	}
	waitFor(5)
	time.Sleep(50 * time.Millisecond)
	s.mu.Lock()
	calls := append([]time.Time(nil), s.calls...)
	s.mu.Unlock()
	if len(calls) != 5 {
		t.Fatalf("%d lookups, want 5 (one skipped as closed)", len(calls))
	}
	if gap := calls[1].Sub(calls[0]); gap < ownerGap*8/10 {
		t.Fatalf("the second batch began %v after the first, want at least %v", gap, ownerGap)
	}
	if spread := calls[4].Sub(calls[1]); spread > ownerGap/2 {
		t.Fatalf("one batch spread over %v", spread)
	}
	mu.Lock()
	defer mu.Unlock()
	if named[3] != "" || named[5] != "/bin/app" || len(named) != 5 {
		t.Fatalf("named: %v", named)
	}

	// Another computer's connection (allow_lan) is not looked up.
	o.later(adapter.InboundContext{Network: "tcp", Source: M.ParseSocksaddrHostPort("192.0.2.7", 40000)}, nil, func(string) { t.Error("looked up another device's connection") })
	time.Sleep(ownerGap + 100*time.Millisecond)
}

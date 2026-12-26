package singbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/protocol/socks"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

func TestBucket(t *testing.T) {
	now := time.Unix(0, 0)
	b := bucket{now: func() time.Time { return now }}
	b.setRate(1 << 20) // 1 MiB/s, a burst of 100 ms
	burst := int64(b.burst)
	if d := b.take(burst); d != 0 {
		t.Fatalf("burst held for %v", d)
	}
	if d := b.take(1 << 20); d < time.Second-time.Millisecond || d > time.Second {
		t.Fatalf("a second of debt held for %v", d)
	}
	now = now.Add(time.Second)
	if d := b.take(1); d <= 0 {
		t.Fatal("debt paid early")
	}
	now = now.Add(2 * time.Second)
	if d := b.take(burst / 2); d != 0 {
		t.Fatalf("after waiting, held for %v", d)
	}
	b.setRate(0)
	if d := b.take(1 << 30); d != 0 {
		t.Fatalf("no limit held for %v", d)
	}
}

func TestSplitLimits(t *testing.T) {
	cfg := []byte(`{"log":{"level":"warn"}}`)
	if rest, l, err := splitLimits(cfg); err != nil || string(rest) != string(cfg) || l != nil {
		t.Fatalf("no limits: %s %v %v", rest, l, err)
	}
	rest, l, err := splitLimits([]byte(`{"log":{"level":"warn"},"linker_limits":{"listener-a":{"down":1000},"listener-b":{}}}`))
	if err != nil || string(rest) != `{"log":{"level":"warn"}}` || l["listener-a"].Down != 1000 || l["listener-b"] != (core.Limit{}) {
		t.Fatalf("limits: %s %v %v", rest, l, err)
	}
	if _, _, err := splitLimits([]byte(`{"linker_limits":{"a":{"up":-1}}}`)); err == nil {
		t.Fatal("negative rate taken")
	}
}

// limitCore runs a core with two socks listeners, a (limited) and b, that
// go direct.
func limitCore(t *testing.T, limits map[string]core.Limit) (*Core, []byte, int, int) {
	t.Helper()
	pa, pb := freePort(t), freePort(t)
	cfg := map[string]any{
		"log": map[string]any{"level": "error"},
		"inbounds": []any{
			map[string]any{"type": "socks", "tag": "listener-a", "listen": "127.0.0.1", "listen_port": pa},
			map[string]any{"type": "socks", "tag": "listener-b", "listen": "127.0.0.1", "listen_port": pb},
		},
		"outbounds":    []any{map[string]any{"type": "direct", "tag": "DIRECT"}},
		"route":        map[string]any{"final": "DIRECT"},
		core.KeyLimits: limits,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := New()
	if err := c.Start(b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop() })
	return c, b, pa, pb
}

func socksDial(t *testing.T, port int, target string) net.Conn {
	t.Helper()
	cl := socks.NewClient(N.SystemDialer, M.ParseSocksaddrHostPort("127.0.0.1", uint16(port)), socks.Version5, "", "")
	conn, err := cl.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddr(target))
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

// source serves endless data to whoever connects, and counts what it is
// sent.
func source(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var got atomic.Int64
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var mode [1]byte
				if _, err := io.ReadFull(c, mode[:]); err != nil {
					return
				}
				if mode[0] == 'u' {
					buf := make([]byte, 32<<10)
					for {
						n, err := c.Read(buf)
						got.Add(int64(n))
						if err != nil {
							return
						}
					}
				}
				buf := make([]byte, 32<<10)
				for {
					if _, err := c.Write(buf); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String(), &got
}

// rate runs conns connections through port for d and returns bytes per
// second, counted after a warm-up so the first burst does not count.
// Downloads are counted by the client, uploads by the server (got): what
// the client writes first fills socket buffers.
func rate(t *testing.T, port int, target string, got *atomic.Int64, up bool, conns int, d time.Duration) float64 {
	t.Helper()
	var moved atomic.Int64
	var counting atomic.Bool
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range conns {
		c := socksDial(t, port, target)
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer c.Close()
			mode := []byte{'d'}
			if up {
				mode[0] = 'u'
			}
			if _, err := c.Write(mode); err != nil {
				return
			}
			go func() { <-stop; c.Close() }()
			buf := make([]byte, 16<<10)
			for {
				var n int
				var err error
				if up {
					n, err = c.Write(buf)
				} else {
					n, err = c.Read(buf)
				}
				if counting.Load() && !up {
					moved.Add(int64(n))
				}
				if err != nil {
					return
				}
			}
		}()
	}
	time.Sleep(500 * time.Millisecond)
	counting.Store(true)
	before := got.Load()
	start := time.Now()
	time.Sleep(d)
	counting.Store(false)
	elapsed := time.Since(start)
	if up {
		moved.Store(got.Load() - before)
	}
	close(stop)
	wg.Wait()
	return float64(moved.Load()) / elapsed.Seconds()
}

const mbit = 1e6 / 8 // bytes per second

// offCap says what is wrong with a rate measured against a cap, "" when it
// is about right: wide enough for a slow CI machine; a missing cap is far
// outside it.
func offCap(what string, got, want float64) string {
	if got < 0.6*want || got > 1.35*want {
		return fmt.Sprintf("%s: %.1f Mbit/s, want about %.1f", what, got/mbit, want/mbit)
	}
	return ""
}

func within(t *testing.T, what string, got, want float64) {
	t.Helper()
	if p := offCap(what, got, want); p != "" {
		t.Error(p)
	} else {
		t.Logf("%s: %.1f Mbit/s (cap %.1f)", what, got/mbit, want/mbit)
	}
}

// measured runs a rate measurement up to three times and fails with the
// last attempt's problems only if none came out right. A shared CI machine
// is sometimes too busy to move data for a moment (macOS runners: both
// listeners at once well below the cap, #400); a wrong or missing cap is
// wrong on every attempt.
func measured(t *testing.T, what string, attempt func() []string) {
	t.Helper()
	var problems []string
	for i := 1; i <= 3; i++ {
		if problems = attempt(); len(problems) == 0 {
			return
		}
		t.Logf("%s, attempt %d: %s", what, i, strings.Join(problems, "; "))
	}
	t.Errorf("%s: %s", what, strings.Join(problems, "; "))
}

func TestListenerLimitTCP(t *testing.T) {
	if testing.Short() {
		t.Skip("measures rates")
	}
	target, got := source(t)
	down, up := 8*mbit, 4*mbit
	_, _, pa, pb := limitCore(t, map[string]core.Limit{"listener-a": {Down: int64(down), Up: int64(up)}, "listener-b": {}})
	for _, m := range []struct {
		what string
		up   bool
		cap  float64
	}{{"download, 4 connections", false, down}, {"upload, 4 connections", true, up}} {
		measured(t, m.what, func() []string {
			r := rate(t, pa, target, got, m.up, 4, 2*time.Second)
			if p := offCap(m.what, r, m.cap); p != "" {
				return []string{p}
			}
			t.Logf("%s: %.1f Mbit/s (cap %.1f)", m.what, r/mbit, m.cap/mbit)
			return nil
		})
	}

	// Side by side: b has no limit and is not slowed by a's.
	measured(t, "side by side", func() []string {
		var ra, rb float64
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); ra = rate(t, pa, target, got, false, 2, 2*time.Second) }()
		go func() { defer wg.Done(); rb = rate(t, pb, target, got, false, 2, 2*time.Second) }()
		wg.Wait()
		var problems []string
		if p := offCap("a beside b", ra, down); p != "" {
			problems = append(problems, p)
		}
		if rb < 5*down {
			problems = append(problems, fmt.Sprintf("b (no limit) beside a: %.1f Mbit/s, want far above %.1f", rb/mbit, down/mbit))
		}
		if len(problems) == 0 {
			t.Logf("a beside b: %.1f Mbit/s (cap %.1f); b (no limit): %.1f Mbit/s", ra/mbit, down/mbit, rb/mbit)
		}
		return problems
	})
}

func TestListenerLimitChangeKeepsConnections(t *testing.T) {
	if testing.Short() {
		t.Skip("measures rates")
	}
	target, _ := source(t)
	c, cfg, pa, _ := limitCore(t, map[string]core.Limit{"listener-a": {Down: int64(4 * mbit)}})
	conn := socksDial(t, pa, target)
	defer conn.Close()
	if _, err := conn.Write([]byte{'d'}); err != nil {
		t.Fatal(err)
	}
	read := func(d time.Duration) float64 {
		buf := make([]byte, 16<<10)
		var n int64
		start := time.Now()
		for time.Since(start) < d {
			m, err := conn.Read(buf)
			if err != nil {
				t.Fatalf("connection cut: %v", err)
			}
			n += int64(m)
		}
		return float64(n) / time.Since(start).Seconds()
	}
	read(300 * time.Millisecond) // past the first burst
	slow := read(time.Second)
	box := c.box
	var m map[string]any
	_ = json.Unmarshal(cfg, &m)
	m[core.KeyLimits] = map[string]core.Limit{"listener-a": {Down: int64(32 * mbit)}}
	faster, _ := json.Marshal(m)
	if err := c.Start(faster); err != nil {
		t.Fatal(err)
	}
	if c.box != box {
		t.Fatal("a change of limits only restarted the core")
	}
	read(300 * time.Millisecond)
	fast := read(time.Second)
	within(t, "before", slow, 4*mbit)
	within(t, "after", fast, 32*mbit)
}

func TestListenerLimitUDP(t *testing.T) {
	if testing.Short() {
		t.Skip("measures rates")
	}
	// A UDP source: each packet it is sent asks for a stream of packets back.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		buf := make([]byte, 2048)
		_, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		out := make([]byte, 1200)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := pc.WriteTo(out, from); err != nil {
				return
			}
			time.Sleep(20 * time.Microsecond) // about 400 Mbit/s at most
		}
	}()
	down := 4 * mbit
	_, _, pa, _ := limitCore(t, map[string]core.Limit{"listener-a": {Down: int64(down)}})
	cl := socks.NewClient(N.SystemDialer, M.ParseSocksaddrHostPort("127.0.0.1", uint16(pa)), socks.Version5, "", "")
	dst := M.ParseSocksaddr(pc.LocalAddr().String())
	conn, err := cl.ListenPacket(context.Background(), dst)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.WriteTo([]byte("go"), dst.UDPAddr()); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 2048)
	var n int64
	warm := time.Now().Add(500 * time.Millisecond)
	var start time.Time
	end := warm.Add(2 * time.Second)
	for time.Now().Before(end) {
		_ = conn.SetReadDeadline(end)
		m, _, err := conn.ReadFrom(buf)
		if err != nil {
			break
		}
		if time.Now().After(warm) {
			if start.IsZero() {
				start = time.Now()
			}
			n += int64(m)
		}
	}
	if start.IsZero() {
		t.Fatal("no UDP data")
	}
	within(t, "UDP download", float64(n)/time.Since(start).Seconds(), down)
}

func TestBucketTakeWithin(t *testing.T) {
	now := time.Unix(0, 0)
	b := bucket{now: func() time.Time { return now }}
	b.setRate(1 << 20)
	burst := int64(b.burst)
	if d, ok := b.takeWithin(burst, maxUDPDelay); !ok || d != 0 {
		t.Fatalf("burst: %v %v", d, ok)
	}
	// 100 ms of debt waits; 300 ms more is dropped and not counted.
	if d, ok := b.takeWithin(1<<20/10, maxUDPDelay); !ok || d < 99*time.Millisecond || d > 100*time.Millisecond {
		t.Fatalf("100 ms: %v %v", d, ok)
	}
	if _, ok := b.takeWithin(1<<20*3/10, maxUDPDelay); ok {
		t.Fatal("past the bound and not dropped")
	}
	if d, ok := b.takeWithin(1, maxUDPDelay); !ok || d > 101*time.Millisecond {
		t.Fatalf("a dropped packet was counted: %v %v", d, ok)
	}
}

// TestSameConfigRestarts: only a change of the limits alone keeps the box.
// The very same config starts it afresh, as Linker does after a network
// change; so does the same config when no listener has a limit.
func TestSameConfigRestarts(t *testing.T) {
	port, extra := freePort(t), freePort(t)
	cfg := func(limit string) []byte {
		return compileProfile(t, fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\nlisteners:\n  - {name: a, type: socks, listen: \"127.0.0.1:%d\"%s}\nrules:\n  - MATCH,DIRECT\n",
			port, extra, limit), compile.Options{})
	}
	capped, other, plain := cfg(", limit: {down: 5}"), cfg(", limit: {down: 9}"), cfg("")
	c := New()
	defer c.Stop()
	start := func(b []byte) any {
		t.Helper()
		if err := c.Start(b); err != nil {
			t.Fatal(err)
		}
		return c.box
	}
	first := start(capped)
	if start(capped) == first {
		t.Error("the same config with the same limits did not restart")
	}
	second := c.box
	if start(other) != any(second) {
		t.Error("a change of the limit alone restarted")
	}
	if start(plain) != any(second) {
		t.Error("removing the limit alone restarted")
	}
	if start(plain) == any(second) {
		t.Error("the same config without limits did not restart")
	}
}

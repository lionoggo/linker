package singbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// destMember is a smart group member that connects after a delay, or
// fails, depending on the host.
type destMember struct {
	outbound.Adapter
	delay   func(host string) (time.Duration, error)
	mu      sync.Mutex
	dials   map[string]int
	conns   []*destConn
	packets int
}

func newDestMember(tag string, delay func(host string) (time.Duration, error)) *destMember {
	return &destMember{Adapter: outbound.NewAdapter("fake", tag, []string{N.NetworkTCP, N.NetworkUDP}, nil), delay: delay, dials: map[string]int{}}
}

// tcpOnly makes a member that carries TCP only.
func (f *destMember) tcpOnly() *destMember {
	f.Adapter = outbound.NewAdapter("fake", f.Tag(), []string{N.NetworkTCP}, nil)
	return f
}

func (f *destMember) host(dest M.Socksaddr) string {
	if dest.IsFqdn() {
		return dest.Fqdn
	}
	return dest.Addr.String()
}

func (f *destMember) DialContext(ctx context.Context, _ string, dest M.Socksaddr) (net.Conn, error) {
	h := f.host(dest)
	f.mu.Lock()
	f.dials[h]++
	f.mu.Unlock()
	d, err := f.delay(h)
	select {
	case <-time.After(d):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	a, b := net.Pipe()
	go func() { _ = b.Close() }()
	c := &destConn{Conn: a, member: f.Tag()}
	f.mu.Lock()
	f.conns = append(f.conns, c)
	f.mu.Unlock()
	return c, nil
}

func (f *destMember) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	f.mu.Lock()
	f.packets++
	f.mu.Unlock()
	return nil, errors.New("fake: no packets")
}

func (f *destMember) dialsTo(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials[host]
}

func (f *destMember) connCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.conns)
}

func (f *destMember) allClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		if !c.closed.Load() {
			return false
		}
	}
	return true
}

type destConn struct {
	net.Conn
	member string
	closed atomic.Bool
}

func (c *destConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

// memberOf is the member a connection the group returned came from.
func memberOf(t *testing.T, conn net.Conn) string {
	t.Helper()
	sc, ok := conn.(*smartConn)
	if !ok {
		t.Fatalf("not a smart connection: %T", conn)
	}
	var c any = sc.CounterConn.Upstream()
	for {
		switch x := c.(type) {
		case *destConn:
			return x.member
		case interface{ Upstream() any }:
			c = x.Upstream()
		default:
			t.Fatalf("no fake connection under %T", c)
		}
	}
}

// testSmart is a smart group over members with a clock the test moves.
type testSmart struct {
	*smart
	clock time.Time
}

func newTestSmart(t *testing.T, members ...*destMember) *testSmart {
	t.Helper()
	tags := make([]string, len(members))
	for i, m := range members {
		tags[i] = m.Tag()
	}
	ob, err := newSmart(context.Background(), nil, log.NewNOPFactory().Logger(), "Auto", smartOptions{Outbounds: tags})
	if err != nil {
		t.Fatal(err)
	}
	ts := &testSmart{smart: ob.(*smart), clock: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	ts.now = func() time.Time { return ts.clock }
	ts.rnd = func() float64 { return 0.99 } // never explore unless a test says so
	for _, m := range members {
		ts.members = append(ts.members, m)
	}
	return ts
}

func (ts *testSmart) wait(d time.Duration) { ts.clock = ts.clock.Add(d) }

// seed gives every member health check results with these latencies (0:
// the check failed) and lets the group decide.
func (ts *testSmart) seed(ms ...int) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	for range 3 {
		for i, v := range ms {
			if v == 0 {
				ts.hist[i].add(smartResult{at: ts.clock, test: true})
			} else {
				ts.hist[i].add(smartResult{at: ts.clock, ok: true, ms: v, test: true})
			}
		}
	}
	ts.decideLocked(ts.clock)
}

func (ts *testSmart) dial(t *testing.T, host string) (net.Conn, error) {
	t.Helper()
	return ts.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort(host, 443))
}

func (ts *testSmart) dialOK(t *testing.T, host string) string {
	t.Helper()
	c, err := ts.dial(t, host)
	if err != nil {
		t.Fatalf("%s: %v", host, err)
	}
	defer c.Close()
	return memberOf(t, c)
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestSmartDestKey(t *testing.T) {
	for _, c := range []struct {
		meta *adapter.InboundContext
		dest M.Socksaddr
		want string
	}{
		{nil, M.ParseSocksaddrHostPort("www.example.co.uk", 443), "example.co.uk"},
		{nil, M.ParseSocksaddrHostPort("API.Example.com.", 443), "example.com"},
		{nil, M.ParseSocksaddrHostPort("localhost", 443), "localhost"},
		// A domain the connection carries (sniffed, or from the request)
		// wins over the address it was resolved to.
		{&adapter.InboundContext{Domain: "video.example.net"}, M.SocksaddrFrom(netip.MustParseAddr("192.0.2.7"), 443), "example.net"},
		{&adapter.InboundContext{}, M.SocksaddrFrom(netip.MustParseAddr("192.0.2.7"), 443), "192.0.2.0/24"},
		{nil, M.SocksaddrFrom(netip.MustParseAddr("::ffff:198.51.100.9"), 443), "198.51.100.0/24"},
		{nil, M.SocksaddrFrom(netip.MustParseAddr("2001:db8:1:2::5"), 443), "2001:db8:1::/48"},
		{nil, M.Socksaddr{}, ""},
	} {
		if got := smartDestKey(c.meta, c.dest); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.meta, c.dest, got, c.want)
		}
	}
}

func TestSmartDestsBounded(t *testing.T) {
	c := newSmartDests(3)
	for _, k := range []string{"a", "b", "c"} {
		c.get(k).cur = 1
	}
	c.get("a") // a is now the most recent; b the least
	c.get("d")
	if c.len() != 3 || c.peek("b") != nil || c.peek("a") == nil || c.peek("c") == nil || c.peek("d") == nil {
		t.Fatalf("kept: a=%v b=%v c=%v d=%v", c.peek("a") != nil, c.peek("b") != nil, c.peek("c") != nil, c.peek("d") != nil)
	}
	if c.peek("a").cur != 1 || c.peek("d").cur != -1 {
		t.Fatal("state lost")
	}
	// Per destination and member, results stay bounded too.
	d := c.get("a")
	for range 3 * smartDestSamples {
		d.history(0).add(smartResult{ok: true, ms: 1})
	}
	if n := len(d.history(0).results); n != smartDestSamples {
		t.Fatalf("%d results kept", n)
	}
}

func TestRaceDelay(t *testing.T) {
	for _, c := range []struct {
		latency float64
		want    time.Duration
	}{{0, smartRaceCap}, {10, smartRaceMin}, {100, 150 * time.Millisecond}, {1000, smartRaceCap}} {
		if got := raceDelay(c.latency); got != c.want {
			t.Errorf("%v ms: %v, want %v", c.latency, got, c.want)
		}
	}
}

// A dead member is left at once, and only for the destination it fails
// for: other destinations keep it.
func TestSmartDestFailureStaysLocal(t *testing.T) {
	a := newDestMember("A", func(h string) (time.Duration, error) {
		if h == "blocked.example" {
			return 0, errors.New("connection refused")
		}
		return ms(1), nil
	})
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(20), nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 20)
	// The first connection to the blocked site fails on A and, without
	// waiting for the race, goes through B.
	if m := g.dialOK(t, "blocked.example"); m != "B" {
		t.Fatalf("first connection through %s", m)
	}
	// The next ones go straight to B: A is down for this site.
	for range 3 {
		if m := g.dialOK(t, "blocked.example"); m != "B" {
			t.Fatalf("through %s", m)
		}
	}
	if n := a.dialsTo("blocked.example"); n != 1 {
		t.Fatalf("A tried %d times", n)
	}
	// Other sites keep A, and B is never dialed for them.
	for range 5 {
		if m := g.dialOK(t, "www.fine.example"); m != "A" {
			t.Fatalf("fine site through %s", m)
		}
	}
	if b.dialsTo("www.fine.example") != 0 {
		t.Fatal("B raced for a site A serves fast")
	}
	if sc, _ := g.Scores(); sc["A"].Down {
		t.Fatalf("A down for the whole group: %+v", sc["A"])
	}
}

// When the best member is slow to connect, the runner-up is raced; the
// faster connection is used and the other closed. The destination then
// moves to the faster member once the cooldown is over.
func TestSmartRaceAndMove(t *testing.T) {
	a := newDestMember("A", func(h string) (time.Duration, error) {
		if h == "far.example" {
			return ms(400), nil
		}
		return ms(1), nil
	})
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(1), nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	for range 4 {
		start := time.Now()
		if m := g.dialOK(t, "far.example"); m != "B" {
			t.Fatalf("raced connection through %s", m)
		}
		if took := time.Since(start); took > 200*time.Millisecond {
			t.Fatalf("waited %v for the slow member", took)
		}
	}
	// The slow member's connections are closed once they open, and
	// recorded as slower, not as failures.
	deadline := time.Now().Add(3 * time.Second)
	for !(a.allClosed() && a.connCount() == 4) {
		if time.Now().After(deadline) {
			t.Fatalf("A's late connections: %d, all closed %v", a.connCount(), a.allClosed())
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Each result is recorded by the goroutine that dialed, which can run
	// after the connection closed: wait for all eight, reading under g.mu.
	type hist struct{ results, failures int }
	read := func() (a, b *hist) {
		g.mu.Lock()
		defer g.mu.Unlock()
		d := g.dests.peek("far.example")
		if h := d.hist[0]; h != nil {
			a = &hist{len(h.results), h.failures}
		}
		if h := d.hist[1]; h != nil {
			b = &hist{len(h.results), h.failures}
		}
		return a, b
	}
	deadline = time.Now().Add(3 * time.Second)
	ha, hb := read()
	for ha == nil || hb == nil || ha.results < 4 || hb.results < 4 {
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
		ha, hb = read()
	}
	if ha == nil || ha.failures != 0 || ha.results != 4 || hb == nil || hb.results != 4 {
		t.Fatalf("results: A %+v, B %+v", ha, hb)
	}
	// Within the cooldown the destination stays on A (racing covers it).
	if p := g.plan("far.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("moved within the cooldown: %+v", p)
	}
	// After it, new connections go to B first.
	g.wait(smartCooldown + time.Second)
	if p := g.plan("far.example", N.NetworkTCP); p.first != 1 || p.second != 0 {
		t.Fatalf("after the cooldown: %+v", p)
	}
	// A new destination starts where the group is.
	if p := g.plan("near.example", N.NetworkTCP); p.first != g.cur {
		t.Fatalf("near: %+v, group on %d", p, g.cur)
	}
}

// Without racing, a destination sticks to its member for the cooldown even
// when another scores better there, and moves after it; a member that
// goes down is left at once.
func TestSmartDestSticky(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, nil })
	b := newDestMember("B", func(string) (time.Duration, error) { return 0, nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 5)
	if p := g.plan("shop.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("start: %+v", p)
	}
	record := func(i, ms int, ok bool) {
		g.mu.Lock()
		g.dests.peek("shop.example").history(i).add(smartResult{at: g.clock, ok: ok, ms: ms})
		g.mu.Unlock()
	}
	for range 6 {
		record(0, 900, true)
		record(1, 10, true)
	}
	g.wait(time.Minute)
	if p := g.plan("shop.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("left within the cooldown: %+v", p)
	}
	g.wait(smartCooldown)
	if p := g.plan("shop.example", N.NetworkTCP); p.first != 1 {
		t.Fatalf("not moved after the cooldown: %+v", p)
	}
	// B fails there: left at once, cooldown or not.
	record(1, 0, false)
	if p := g.plan("shop.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("kept a member down for the destination: %+v", p)
	}
}

// Now and then a connection to a destination with results tries the
// runner-up; never one that is down.
func TestSmartExplore(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, nil })
	b := newDestMember("B", func(string) (time.Duration, error) { return 0, nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 20)
	g.rnd = func() float64 { return 0 }
	// No results for this destination yet: no exploring.
	if p := g.plan("new.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("explored without results: %+v", p)
	}
	g.mu.Lock()
	g.dests.peek("new.example").history(0).add(smartResult{at: g.clock, ok: true, ms: 5})
	g.mu.Unlock()
	if p := g.plan("new.example", N.NetworkTCP); p.first != 1 || p.second != 0 {
		t.Fatalf("explore: %+v", p)
	}
	g.rnd = func() float64 { return smartExplore + 0.01 }
	if p := g.plan("new.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("explored too often: %+v", p)
	}
	g.rnd = func() float64 { return 0 }
	g.seed(5, 0) // B's health check fails: B is down
	if p := g.plan("new.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("explored a member that is down: %+v", p)
	}
}

// With racing off (the internal switch), the best member is dialed alone.
func TestSmartRacingOff(t *testing.T) {
	smartRacing = false
	defer func() { smartRacing = true }()
	a := newDestMember("A", func(string) (time.Duration, error) { return ms(80), nil })
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(1), nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	if m := g.dialOK(t, "x.example"); m != "A" || b.dialsTo("x.example") != 0 {
		t.Fatalf("through %s, B dialed %d", m, b.dialsTo("x.example"))
	}
}

// When both members fail, the first member's error is returned.
func TestSmartRaceBothFail(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, errors.New("A refused") })
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(5), errors.New("B refused") })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	if _, err := g.dial(t, "x.example"); err == nil || err.Error() != "A refused" {
		t.Fatalf("error: %v", err)
	}
}

// UDP is not raced: the member that scores best for the destination is
// used.
func TestSmartUDPNotRaced(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, nil })
	b := newDestMember("B", func(string) (time.Duration, error) { return 0, nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	_, _ = g.ListenPacket(context.Background(), M.ParseSocksaddrHostPort("dns.example", 53))
	if a.packets != 1 || b.packets != 0 {
		t.Fatalf("A %d, B %d", a.packets, b.packets)
	}
}

// A long download reports its speed, and a fast member then scores more.
func TestSmartRate(t *testing.T) {
	var h smartHistory
	now := time.Now()
	for range 3 {
		h.add(smartResult{at: now, ok: true, ms: 100})
	}
	plain := h.score(now).Score
	h.addRate(smartRate{at: now, bps: 20 << 20})
	fast := h.score(now)
	if fast.Rate != 20<<20 || fast.Score <= plain*1.2 || fast.Score > plain*4/3 {
		t.Fatalf("plain %.1f, fast %.1f", plain, fast.Score)
	}
	var slow smartHistory
	slow.results = h.results
	slow.addRate(smartRate{at: now, bps: 50 << 10})
	if s := slow.score(now).Score; s >= plain*0.75 || s < plain*2/3 {
		t.Fatalf("plain %.1f, slow %.1f", plain, s)
	}

	// An old speed fades toward no effect.
	var old smartHistory
	old.results = h.results
	old.addRate(smartRate{at: now.Add(-3 * smartHalfLife), bps: 20 << 20})
	if s := old.score(now).Score; s <= plain || s >= plain*1.1 {
		t.Fatalf("plain %.1f, with an old fast speed %.1f", plain, s)
	}
}

// A connection reports the speed of its fastest burst of back-to-back
// reads; one the app reads slowly or that sits mostly idle reports
// nothing.
func TestSmartConnBursts(t *testing.T) {
	run := func(reads func(c *smartConn, t0 time.Time)) (float64, bool) {
		var got []float64
		c := &smartConn{done: func(bps float64) { got = append(got, bps) }}
		x, _ := net.Pipe()
		c.CounterConn = newCounter(x, c.count)
		reads(c, time.Unix(1000, 0))
		_ = c.Close()
		_ = c.Close() // reported once
		if len(got) > 1 {
			t.Fatalf("reported %d times", len(got))
		}
		if len(got) == 0 {
			return 0, false
		}
		return got[0], true
	}
	// 8 MB in 1 s, reads every 2 ms: 8 MB/s (minus the first read).
	bps, ok := run(func(c *smartConn, t0 time.Time) {
		for k := range 501 {
			c.countAt(t0.Add(time.Duration(k)*2*time.Millisecond), 16<<10)
		}
	})
	if !ok || bps < 7.5*(1<<20) || bps > 8.5*(1<<20) {
		t.Fatalf("burst: %v %v", bps, ok)
	}
	// A long, mostly idle connection: 16 KB every 200 ms for an hour.
	if bps, ok := run(func(c *smartConn, t0 time.Time) {
		for k := range 18000 {
			c.countAt(t0.Add(time.Duration(k)*200*time.Millisecond), 16<<10)
		}
	}); ok {
		t.Fatalf("idle connection reported %v", bps)
	}
	// A short burst (300 ms) is not enough, however fast.
	if bps, ok := run(func(c *smartConn, t0 time.Time) {
		for k := range 150 {
			c.countAt(t0.Add(time.Duration(k)*2*time.Millisecond), 64<<10)
		}
	}); ok {
		t.Fatalf("short burst reported %v", bps)
	}
	// The best burst counts: a slow start, then a fast stretch.
	bps, ok = run(func(c *smartConn, t0 time.Time) {
		at := t0
		for range 300 { // 1 MB/s for 3 s
			at = at.Add(10 * time.Millisecond)
			c.countAt(at, 10<<10)
		}
		at = at.Add(time.Second) // a pause ends the burst
		for range 400 {          // then 8 MB/s for 0.8 s
			at = at.Add(2 * time.Millisecond)
			c.countAt(at, 16<<10)
		}
	})
	if !ok || bps < 7*(1<<20) {
		t.Fatalf("best burst: %v %v", bps, ok)
	}
}

func newCounter(c net.Conn, f N.CountFunc) *bufio.CounterConn {
	return bufio.NewCounterConn(c, []N.CountFunc{f}, nil)
}

// A health check round in a big group tests the current member, the best
// ones and a few others in turn, not every member.
func TestSmartCheckCapped(t *testing.T) {
	var members []*destMember
	for i := range 30 {
		members = append(members, newDestMember(string(rune('a'+i%26))+string(rune('0'+i/26)), func(string) (time.Duration, error) { return 0, nil }))
	}
	g := newTestSmart(t, members...)
	lat := make([]int, 30)
	for i := range lat {
		lat[i] = 10 + i
	}
	g.seed(lat...)
	g.mu.Lock()
	first := g.checkSetLocked(g.clock, false)
	second := g.checkSetLocked(g.clock, false)
	all := g.checkSetLocked(g.clock, true)
	g.mu.Unlock()
	// The current member (0), the 6 best others (1–6), 6 in turn.
	if len(first) != 1+smartCheckBest+smartCheckRotate || len(second) != len(first) || len(all) != 30 {
		t.Fatalf("sizes %d %d %d", len(first), len(second), len(all))
	}
	for i := range 1 + smartCheckBest {
		if first[i] != i || second[i] != i {
			t.Fatalf("current and best not tested: %v / %v", first, second)
		}
	}
	// The rotating part moves on between rounds.
	if first[1+smartCheckBest] == second[1+smartCheckBest] {
		t.Fatalf("no rotation: %v then %v", first, second)
	}
}

// The first round in a big group (and the one after a reload, which
// starts a new group) tests every member: none is known yet.
func TestSmartFirstCheckTestsAll(t *testing.T) {
	var members []*destMember
	for i := range 30 {
		members = append(members, newDestMember(fmt.Sprintf("n%02d", i), func(string) (time.Duration, error) { return 0, nil }))
	}
	g := newTestSmart(t, members...)
	g.mu.Lock()
	set := g.checkSetLocked(g.clock, false)
	g.mu.Unlock()
	if len(set) != 30 {
		t.Fatalf("first round tests %d of 30", len(set))
	}
	// A member added untested (or never answered yet) is tested in the
	// next round too, besides the usual ones.
	lat := make([]int, 30)
	for i := range lat {
		lat[i] = 10 + i
	}
	g.seed(lat...)
	g.mu.Lock()
	g.hist[29] = smartHistory{}
	set = g.checkSetLocked(g.clock, false)
	g.mu.Unlock()
	if !slices.Contains(set, 29) || len(set) != 1+1+smartCheckBest+smartCheckRotate {
		t.Fatalf("round after a new member: %v", set)
	}
}

// A member down for a destination is tried there again after the
// cooldown; one down over the whole group is down for every destination.
func TestSmartDestDownExpires(t *testing.T) {
	now := time.Now()
	group := smartScore{Known: true, Score: 90}
	h := &smartHistory{limit: smartDestSamples}
	h.add(smartResult{at: now, ok: true, ms: 10})
	h.add(smartResult{at: now})
	if s := smartDestScore(group, h, now.Add(time.Minute)); !s.Down {
		t.Fatalf("not down after failing: %+v", s)
	}
	if s := smartDestScore(group, h, now.Add(smartCooldown+time.Second)); s.Down {
		t.Fatalf("still down after the cooldown: %+v", s)
	}
	if s := smartDestScore(smartScore{Known: true, Down: true}, nil, now); !s.Down {
		t.Fatal("group-wide down ignored without results")
	}
	ok := &smartHistory{limit: smartDestSamples}
	for range 4 {
		ok.add(smartResult{at: now, ok: true, ms: 10})
	}
	if s := smartDestScore(smartScore{Known: true, Down: true, DownCode: smartDownCheck}, ok, now); !s.Down || s.DownCode != smartDownCheck {
		t.Fatalf("group-wide down ignored: %+v", s)
	}
}

// A member that fails for three destinations in a row is down for the
// whole group: new destinations no longer start on it.
func TestSmartDownAcrossDestinations(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, errors.New("connection refused") })
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(1), nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	for _, h := range []string{"one.example", "two.example", "three.example"} {
		if m := g.dialOK(t, h); m != "B" {
			t.Fatalf("%s through %s", h, m)
		}
	}
	sc, last := g.Scores()
	if !sc["A"].Down || last == nil || last.To != "B" || !last.Failover {
		t.Fatalf("A: %+v, switch %+v", sc["A"], last)
	}
	before := a.dialsTo("four.example")
	if m := g.dialOK(t, "four.example"); m != "B" || a.dialsTo("four.example") != before {
		t.Fatalf("new destination through %s, A dialed %d", m, a.dialsTo("four.example"))
	}
}

// A select group over a smart group reports the node the smart group uses
// now, not the smart group's name (the Home page shows its place); while
// the smart group is still testing, it reports no node at all.
func TestGroupsFollowSmart(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer backend.Close()
	mixed := freePort(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
test_url: %s/generate_204
groups:
  - {name: Proxy, type: select, proxies: [Auto]}
  - {name: Auto, type: smart, proxies: [DIRECT], interval: 1h}
rules:
  - MATCH,Proxy
`, mixed, backend.URL)
	c := New()
	if err := c.Start(compileProfile(t, y, compile.Options{})); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	deadline := time.Now().Add(10 * time.Second)
	for {
		gs, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		var proxy core.GroupState
		for _, g := range gs {
			if g.Name == "Proxy" {
				proxy = g
			}
		}
		if proxy.Selected != "Auto" || proxy.Now == "Auto" {
			t.Fatalf("Proxy: selected %q, now %q", proxy.Selected, proxy.Now)
		}
		if proxy.Now == "DIRECT" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Proxy never on Auto's node: now %q", proxy.Now)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Any number of failures to one destination (a site that refuses a line,
// or an app opening many connections to it at once) take the member down
// for that destination only; failures to different destinations in a row
// take it down for the whole group.
func TestSmartOneSiteNeverTakesAMemberDown(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return ms(1), nil })
	b := newDestMember("B", func(string) (time.Duration, error) { return ms(1), nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	refused := errors.New("connection refused")
	g.mu.Lock()
	d := g.dests.get("blocks-a.example")
	g.mu.Unlock()
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.result(context.Background(), d, 0, N.NetworkTCP, 0, refused)
		}()
	}
	wg.Wait()
	if sc, _ := g.Scores(); sc["A"].Down || sc["A"].Failures != 1 {
		t.Fatalf("one site's failures: %+v", sc["A"])
	}
	if p := g.plan("blocks-a.example", N.NetworkTCP); p.first != 1 {
		t.Fatalf("the site still on A: %+v", p)
	}
	if p := g.plan("other.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("another site moved: %+v", p)
	}
	// Two more sites fail on A, one after the other: down everywhere.
	for _, k := range []string{"two.example", "three.example"} {
		g.mu.Lock()
		d := g.dests.get(k)
		g.mu.Unlock()
		g.result(context.Background(), d, 0, N.NetworkTCP, 0, refused)
	}
	if sc, _ := g.Scores(); !sc["A"].Down {
		t.Fatalf("failures to three sites: %+v", sc["A"])
	}
	if p := g.plan("fresh.example", N.NetworkTCP); p.first != 1 {
		t.Fatalf("a new site on a member down everywhere: %+v", p)
	}
}

// A UDP flow to a site whose member carries no UDP goes elsewhere for
// that flow only: the site's TCP connections keep their member.
func TestSmartNetworkDoesNotMoveTheSite(t *testing.T) {
	a := newDestMember("A", func(string) (time.Duration, error) { return 0, nil }).tcpOnly()
	b := newDestMember("B", func(string) (time.Duration, error) { return 0, nil })
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	if p := g.plan("video.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("TCP: %+v", p)
	}
	if p := g.plan("video.example", N.NetworkUDP); p.first != 1 || p.second != -1 {
		t.Fatalf("UDP: %+v", p)
	}
	g.mu.Lock()
	d := g.dests.peek("video.example")
	cur, switched := d.cur, d.switched
	g.mu.Unlock()
	if cur != 0 {
		t.Fatalf("UDP moved the site to %d", cur)
	}
	g.wait(time.Second)
	if p := g.plan("video.example", N.NetworkTCP); p.first != 0 {
		t.Fatalf("TCP after UDP: %+v", p)
	}
	if d.switched != switched {
		t.Fatal("the site's cooldown restarted")
	}
}

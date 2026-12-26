package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// How a fake connection answers.
const (
	replyOK     = "ok"     // the first read returns data
	replyEOF    = "eof"    // the first read ends the connection: the line did not reach the site
	replySilent = "silent" // reads block until the connection closes
)

// lazyMember is a member whose dials always succeed (like a protocol
// that returns once the proxy server accepts) and whose connections then
// answer as reply says for the host.
type lazyMember struct {
	outbound.Adapter
	reply func(host string) string
	delay time.Duration // how long a dial takes (the proxy server's distance)
	mu    sync.Mutex
	dials map[string]int
}

func newLazyMember(tag string, reply func(host string) string) *lazyMember {
	return &lazyMember{Adapter: outbound.NewAdapter("fake", tag, []string{N.NetworkTCP}, nil), reply: reply, dials: map[string]int{}}
}

func (f *lazyMember) DialContext(_ context.Context, _ string, dest M.Socksaddr) (net.Conn, error) {
	time.Sleep(f.delay)
	h := dest.AddrString()
	f.mu.Lock()
	f.dials[h]++
	f.mu.Unlock()
	return &lazyConn{member: f.Tag(), mode: f.reply(h), closed: make(chan struct{})}, nil
}

func (f *lazyMember) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errors.New("fake: no packets")
}

func (f *lazyMember) dialsTo(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials[host]
}

type lazyConn struct {
	net.Conn // nil: only the methods below are used
	member   string
	mode     string
	once     sync.Once
	closed   chan struct{}
}

func (c *lazyConn) Write(p []byte) (int, error) { return len(p), nil }

func (c *lazyConn) Read(p []byte) (int, error) {
	switch c.mode {
	case replyOK:
		return copy(p, "HTTP/1.1 200 OK\r\n"), nil
	case replyEOF:
		return 0, io.EOF
	}
	<-c.closed
	return 0, net.ErrClosed
}

func (c *lazyConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return nil
}

func (c *lazyConn) SetDeadline(time.Time) error      { return nil }
func (c *lazyConn) SetReadDeadline(time.Time) error  { return nil }
func (c *lazyConn) SetWriteDeadline(time.Time) error { return nil }

// newLazySmart is a smart group over lazy members with a clock the test
// moves; its debug lines go to lines.
func newLazySmart(t *testing.T, members ...*lazyMember) (*testSmart, *debugLines) {
	t.Helper()
	tags := make([]string, len(members))
	for i, m := range members {
		tags[i] = m.Tag()
	}
	lines := &debugLines{ContextLogger: log.NewNOPFactory().Logger()}
	ob, err := newSmart(context.Background(), nil, lines, "Auto", smartOptions{Outbounds: tags})
	if err != nil {
		t.Fatal(err)
	}
	ts := &testSmart{smart: ob.(*smart), clock: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	ts.now = func() time.Time { return ts.clock }
	ts.rnd = func() float64 { return 0.99 }
	for _, m := range members {
		ts.members = append(ts.members, m)
	}
	return ts, lines
}

type debugLines struct {
	log.ContextLogger
	mu    sync.Mutex
	lines []string
}

func (l *debugLines) DebugContext(_ context.Context, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprint(args...))
}

func (l *debugLines) has(sub string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.lines {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// use opens a connection to host:port the way an app does: it writes a
// request, reads the answer and closes. It returns the member and whether
// an answer came.
func (ts *testSmart) use(t *testing.T, host string, port uint16) (string, bool) {
	t.Helper()
	c, err := ts.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort(host, port))
	if err != nil {
		t.Fatalf("%s: %v", host, err)
	}
	defer c.Close()
	var up any = c.(*smartConn).CounterConn.Upstream()
	for {
		if u, ok := up.(interface{ Upstream() any }); ok {
			up = u.Upstream()
			continue
		}
		break
	}
	member := up.(*lazyConn).member
	if _, err := c.Write([]byte("GET / HTTP/1.1\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	n, _ := c.Read(make([]byte, 64))
	return member, n > 0
}

func (ts *testSmart) destCur(key string) int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if d := ts.dests.peek(key); d != nil {
		return d.cur
	}
	return -2
}

// The owner's case: the fastest line dials fine but cannot reach one site
// (the proxy server closes at once). The site moves to a working line
// within two connections; the line stays the group's member, up for the
// group and for other sites.
func TestSmartLazyDialFailureMovesDestination(t *testing.T) {
	a := newLazyMember("A", func(host string) string {
		if host == "hub.myco.example" {
			return replyEOF
		}
		return replyOK
	})
	b := newLazyMember("B", func(string) string { return replyOK })
	g, lines := newLazySmart(t, a, b)
	g.seed(5, 30)

	if m, ok := g.use(t, "hub.myco.example", 443); m != "A" || ok {
		t.Fatalf("first connection: %s, answered %v", m, ok)
	}
	if m, ok := g.use(t, "hub.myco.example", 443); m != "B" || !ok {
		t.Fatalf("second connection: %s, answered %v", m, ok)
	}
	for range 3 {
		if m, ok := g.use(t, "hub.myco.example", 443); m != "B" || !ok {
			t.Fatalf("later connection: %s, answered %v", m, ok)
		}
	}
	if a.dialsTo("hub.myco.example") != 1 {
		t.Fatalf("A dialed %d times for the site", a.dialsTo("hub.myco.example"))
	}
	// A is still the group's member, up, and other sites use it.
	if sel := g.Selected(N.NetworkTCP); sel == nil || sel.Tag() != "A" {
		t.Fatalf("group member: %v", sel)
	}
	if sc, _ := g.Scores(); sc["A"].Down {
		t.Fatalf("A down for the group: %+v", sc["A"])
	}
	if m, ok := g.use(t, "news.example", 443); m != "A" || !ok {
		t.Fatalf("another site: %s, answered %v", m, ok)
	}
	if n := g.SiteMoves(); n != 1 {
		t.Fatalf("%d site moves", n)
	}
	for _, want := range []string{
		"new destination myco.example: on A",
		"failure through A for myco.example: no reply",
		"destination myco.example moved from A to B",
	} {
		if !lines.has(want) {
			t.Errorf("no debug line %q in %q", want, lines.lines)
		}
	}
}

// Several sites failing through a member take it down for the group, as
// dial errors do (one count per site, however often each fails).
func TestSmartLazyDialFailuresAcrossSitesTakeTheMemberDown(t *testing.T) {
	a := newLazyMember("A", func(string) string { return replyEOF })
	b := newLazyMember("B", func(string) string { return replyOK })
	g, _ := newLazySmart(t, a, b)
	g.seed(5, 30)
	for range 5 {
		g.use(t, "one.example", 443) // one site, five failures: counts once
	}
	if sc, _ := g.Scores(); sc["A"].Down {
		t.Fatalf("one site took A down: %+v", sc["A"])
	}
	for i := range smartMaxFailures {
		g.use(t, fmt.Sprintf("site%d.example", i), 443)
	}
	if sc, _ := g.Scores(); !sc["A"].Down {
		t.Fatalf("A up after %d sites failed: %+v", smartMaxFailures+1, sc["A"])
	}
}

// A TLS connection that gets no first byte soon after the app wrote counts
// as failed; a plain one (a long poll may wait) does not; nor does a
// connection the app closes before writing.
func TestSmartFirstByteTimeout(t *testing.T) {
	smartFirstByteMin, smartFirstByteMax = 50*time.Millisecond, 50*time.Millisecond
	defer func() { smartFirstByteMin, smartFirstByteMax = 3*time.Second, 8*time.Second }()
	a := newLazyMember("A", func(string) string { return replySilent })
	b := newLazyMember("B", func(string) string { return replyOK })
	g, lines := newLazySmart(t, a, b)
	g.seed(5, 30)
	failures := func(key string) int {
		g.mu.Lock()
		defer g.mu.Unlock()
		if d := g.dests.peek(key); d != nil && d.hist[0] != nil {
			return d.hist[0].failures
		}
		return 0
	}
	open := func(host string, port uint16, write bool) net.Conn {
		c, err := g.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort(host, port))
		if err != nil {
			t.Fatal(err)
		}
		if write {
			_, _ = c.Write([]byte("hello"))
		}
		return c
	}
	tlsConn := open("tls.example", 443, true)
	plain := open("poll.example", 80, true)
	unused := open("idle.example", 443, false)
	time.Sleep(200 * time.Millisecond)
	if failures("tls.example") != 1 {
		t.Fatal("no first-byte timeout on TLS")
	}
	if failures("poll.example") != 0 || failures("idle.example") != 0 {
		t.Fatal("a plain or unused connection counted as failed while open")
	}
	_ = tlsConn.Close() // counted once, not again at close
	_ = unused.Close()  // the app never wrote: nothing to count
	if failures("tls.example") != 1 || failures("idle.example") != 0 {
		t.Fatalf("after close: tls %d, idle %d", failures("tls.example"), failures("idle.example"))
	}
	_ = plain.Close() // closed with nothing back after a write: no reply
	if failures("poll.example") != 1 {
		t.Fatal("a plain connection closed without an answer was not counted")
	}
	if !lines.has("first-byte timeout") {
		t.Errorf("no debug line for the timeout: %q", lines.lines)
	}
}

// After a failed connection the destination is probed at once: a probe
// that fails through the member and gets through another moves the site
// before the app's next connection.
func TestSmartProbesAtOnceAfterAFailure(t *testing.T) {
	a := newLazyMember("A", func(host string) string {
		if host == "hub.myco.example" {
			return replyEOF
		}
		return replyOK
	})
	b := newLazyMember("B", func(string) string { return replyOK })
	g, lines := newLazySmart(t, a, b)
	g.seed(5, 30)
	g.runCtx = context.Background()
	probed := make(chan int, 2)
	g.measure = func(_ context.Context, i int, _ M.Socksaddr, host string) (time.Duration, error) {
		probed <- i
		if i == 0 && host == "hub.myco.example" {
			return 0, io.EOF
		}
		return ms(20), nil
	}
	g.use(t, "hub.myco.example", 443)
	deadline := time.Now().Add(2 * time.Second)
	for g.destCur("myco.example") != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the probe did not move the site")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(probed) != 2 {
		t.Fatalf("%d probes", len(probed))
	}
	if !lines.has("probe myco.example: A failed, B 20ms") {
		t.Errorf("no probe line: %q", lines.lines)
	}
}

// Debug lines are limited per group; the next window says how many were
// skipped.
func TestSmartDebugLinesAreLimited(t *testing.T) {
	g, lines := newLazySmart(t, newLazyMember("A", func(string) string { return replyOK }))
	for i := range smartLogMax + 5 {
		g.debugf(context.Background(), "line %d", i)
	}
	if n := len(lines.lines); n != smartLogMax {
		t.Fatalf("%d lines", n)
	}
	g.logLimit.mu.Lock()
	g.logLimit.start = g.logLimit.start.Add(-smartLogEvery)
	g.logLimit.mu.Unlock()
	g.debugf(context.Background(), "after")
	if !lines.has("5 debug lines skipped") || !lines.has("after") {
		t.Fatalf("lines: %q", lines.lines[smartLogMax:])
	}
}

// Names under wildcard DNS services each stand for a server of their own.
func TestSmartDestKeyWildcardDNS(t *testing.T) {
	for host, want := range map[string]string{
		"193-46-198-17.sslip.io":   "193-46-198-17.sslip.io",
		"app.10.0.0.1.nip.io":      "app.10.0.0.1.nip.io",
		"hub-1-2-3-4.example.com":  "hub-1-2-3-4.example.com",
		"www.example.com":          "example.com",
		"cdn-2024.example.com":     "example.com",
		"v1-2-3.api.example.co.uk": "example.co.uk",
	} {
		if got := smartDestKey(nil, M.ParseSocksaddrHostPort(host, 443)); got != want {
			t.Errorf("%s: %s, want %s", host, got, want)
		}
	}
}

// Once probes timed a site, faster dials through another member (which
// only time the proxy server) never move it back; a member down for it
// still is left.
func TestSmartProbedSiteStaysOnTheProbedMember(t *testing.T) {
	a := newLazyMember("A", func(string) string { return replyOK })
	b := newLazyMember("B", func(string) string { return replyOK })
	a.delay, b.delay = 5*time.Millisecond, 120*time.Millisecond
	g, _ := newLazySmart(t, a, b)
	g.seed(5, 120) // A's proxy server is much nearer
	g.measure = func(_ context.Context, i int, _ M.Socksaddr, _ string) (time.Duration, error) {
		return ms([]int{400, 40}[i]), nil // but B reaches the site much faster
	}
	g.use(t, "hub.example", 443)
	for range 6 {
		g.probeRound(context.Background())
		g.wait(2 * time.Minute)
		g.use(t, "hub.example", 443)
	}
	if cur := g.destCur("hub.example"); cur != 1 {
		t.Fatalf("site on %d after probes", cur)
	}
	for range 5 {
		g.wait(smartCooldown + time.Minute)
		if m, _ := g.use(t, "hub.example", 443); m != "B" {
			t.Fatalf("moved back to %s on dial times", m)
		}
	}
}

// A long connection keeps its destination in use for probing.
func TestSmartLongConnectionKeepsItsDestinationInUse(t *testing.T) {
	g, _ := newLazySmart(t, newLazyMember("A", func(string) string { return replyOK }), newLazyMember("B", func(string) string { return replyOK }))
	g.seed(5, 30)
	c, err := g.DialContext(context.Background(), N.NetworkTCP, M.ParseSocksaddrHostPort("ws.example", 443))
	if err != nil {
		t.Fatal(err)
	}
	g.wait(smartProbeActive + time.Minute)
	_ = c.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	if jobs := g.probeJobsLocked(g.clock); len(jobs) != 1 {
		t.Fatalf("%d probe jobs for a destination used until now", len(jobs))
	}
}

// group probe times every member for one destination, sorts them, and
// says which member the group uses there and why, recording nothing.
func TestSmartDiagnose(t *testing.T) {
	a := newLazyMember("A", func(string) string { return replyOK })
	b := newLazyMember("B", func(string) string { return replyOK })
	c := newLazyMember("C", func(string) string { return replyOK })
	g, _ := newLazySmart(t, a, b, c)
	g.seed(5, 30, 40)
	g.measure = func(_ context.Context, i int, _ M.Socksaddr, _ string) (time.Duration, error) {
		if i == 2 {
			return 0, io.EOF
		}
		return ms([]int{300, 50}[i]), nil
	}
	dest := M.ParseSocksaddrHostPort("193-46-198-17.sslip.io", 443)
	p := g.diagnose(context.Background(), dest, false)
	if p.Key != "193-46-198-17.sslip.io" || p.Kind != "tls" || p.Pick != "A" || !strings.Contains(p.PickReason, "starts on the group's member") {
		t.Fatalf("probe: %+v", p)
	}
	if p.Fastest != "B" || len(p.Members) != 3 || p.Members[0].Member != "B" || p.Members[1].Member != "A" || p.Members[2].Error == "" {
		t.Fatalf("members: %+v", p.Members)
	}
	if !strings.Contains(p.Members[2].Error, "no answer") {
		t.Fatalf("error: %q", p.Members[2].Error)
	}
	g.mu.Lock()
	known := g.dests.peek(p.Key)
	g.mu.Unlock()
	if known != nil {
		t.Fatal("the probe recorded the destination")
	}
	// After a connection there, the reason says how long it has been on A.
	g.use(t, "193-46-198-17.sslip.io", 443)
	g.wait(time.Minute)
	p = g.diagnose(context.Background(), dest, true)
	if p.Pick != "A" || !strings.Contains(p.PickReason, "on A for 1m0s") || p.Fastest != "" || p.Members[0].MS != 0 {
		t.Fatalf("dry run: %+v", p)
	}
}

// The group remembers which member each open connection went through,
// by its source address, until it closes.
func TestSmartRemembersEachConnectionsMember(t *testing.T) {
	a := newLazyMember("A", func(string) string { return replyOK })
	b := newLazyMember("B", func(string) string { return replyOK })
	g, _ := newLazySmart(t, a, b)
	g.seed(5, 30)
	g.mu.Lock()
	d := g.dests.get("other.example")
	d.cur, d.switched = 1, g.clock // this site is on B, the group on A
	g.mu.Unlock()
	open := func(host, src string) net.Conn {
		meta := &adapter.InboundContext{Source: M.ParseSocksaddr(src)}
		c, err := g.DialContext(adapter.WithContext(context.Background(), meta), N.NetworkTCP, M.ParseSocksaddrHostPort(host, 443))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c1 := open("www.example.com", "10.0.0.2:50001")
	c2 := open("www.other.example", "[::ffff:10.0.0.2]:50002")
	for src, want := range map[string]string{"10.0.0.2:50001": "A", "10.0.0.2:50002": "B"} {
		if m, ok := g.MemberFor(src); !ok || m != want {
			t.Fatalf("%s: %q %v, want %s", src, m, ok, want)
		}
	}
	_ = c1.Close()
	_ = c2.Close()
	if _, ok := g.MemberFor("10.0.0.2:50001"); ok {
		t.Fatal("still remembered after close")
	}
}

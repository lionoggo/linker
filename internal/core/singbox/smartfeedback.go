package singbox

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// Many proxy protocols (Shadowsocks, VMess, VLESS, Trojan, ...) return
// from a dial as soon as the proxy server accepts, before the server has
// reached the site; some send the request only with the app's first
// write. A line that cannot reach a site then looks like one that dials
// fine. So a smart group also watches each TCP connection it hands out:
// one that the app wrote to and that closes without a byte back ("no
// reply"), or a TLS one whose first byte does not come within a few
// seconds of the app's first write ("first-byte timeout"), counts as a
// failed connection to its destination, like a dial error. The member is
// then down for that destination (smartDestScore), the next connection
// races the others, and a probe checks the destination at once.
//
// The first-byte timeout is for TLS only: a ClientHello always gets a
// prompt answer, while a plain-text request (a long poll) may wait for
// minutes legitimately.
var (
	// tests shorten these
	smartFirstByteMin = 3 * time.Second
	smartFirstByteMax = 8 * time.Second
)

const (
	smartFirstByteFactor = 3.0 // × the member's connect latency

	smartLogEvery = 10 * time.Second // debug lines are limited to ...
	smartLogMax   = 20               // ... this many per smartLogEvery
)

// Failure kinds, for debug lines.
const (
	smartFailDial      = "dial error"
	smartFailNoReply   = "no reply (closed with 0 bytes received)"
	smartFailFirstByte = "first-byte timeout"
)

// smartTLSPort says a TCP port is TLS by convention.
func smartTLSPort(port uint16) bool { return port == 443 || port == 8443 || port == 853 }

// smartLogLimit limits a group's debug lines.
type smartLogLimit struct {
	mu      sync.Mutex
	start   time.Time
	n       int
	skipped int
}

// debugf writes one debug line (to the core log, which stays on this
// machine), at most smartLogMax per smartLogEvery; then one line says how
// many were skipped. Lines may name destinations (domains or IP
// prefixes), never secrets.
func (s *smart) debugf(ctx context.Context, format string, args ...any) {
	if s.logger == nil {
		return
	}
	l := &s.logLimit
	l.mu.Lock()
	now := time.Now()
	skipped := 0
	if now.Sub(l.start) >= smartLogEvery {
		skipped = l.skipped
		l.start, l.n, l.skipped = now, 0, 0
	}
	if l.n >= smartLogMax {
		l.skipped++
		l.mu.Unlock()
		return
	}
	l.n++
	l.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	prefix := "smart[" + s.Tag() + "]: "
	if skipped > 0 {
		s.logger.DebugContext(ctx, prefix, skipped, " debug lines skipped")
	}
	s.logger.DebugContext(ctx, prefix+fmt.Sprintf(format, args...))
}

// smartMoveWhy says in a few words why a destination moved.
func smartMoveWhy(m smartMove) string {
	switch m {
	case smartFailover:
		return "its member is down for it"
	case smartBetter:
		return "the other scores clearly better"
	}
	return "its member is not tested yet"
}

// failLocked records a failed connection through member i to destination
// d. It counts against the member there; in the group's run of failures
// it counts once per destination (see result).
func (s *smart) failLocked(ctx context.Context, d *smartDest, i int, now time.Time, kind string) {
	h := &s.hist[i]
	if !slices.Contains(h.failDests, d.key) {
		h.failDests = append(h.failDests, d.key)
		if len(h.failDests) > 2*smartMaxFailures {
			h.failDests = h.failDests[1:]
		}
		h.failures++
	}
	d.history(i).add(smartResult{at: now})
	s.debugf(ctx, "failure through %s for %s: %s", s.tags[i], d.key, kind)
	if s.cur >= 0 {
		s.decideLocked(now)
	}
}

// connFailed records that a connection through member i to d failed
// after it opened, and probes the destination at once.
func (s *smart) connFailed(ctx context.Context, d *smartDest, i int, kind string) {
	s.mu.Lock()
	s.failLocked(ctx, d, i, s.now(), kind)
	s.mu.Unlock()
	go s.probeNow(d, i)
}

// confirm records that a connection through member i (to d, when not nil)
// got its first byte back: the line reaches the far end, which ends the
// member's run of failures (for d too).
func (s *smart) confirm(d *smartDest, i int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := &s.hist[i]
	if h.failures > 0 {
		h.failures, h.failDests = 0, nil
		if s.cur >= 0 {
			s.decideLocked(s.now())
		}
	}
	if d != nil {
		d.history(i).failures = 0
		d.used = s.now() // a long connection keeps its destination in use
	}
}

// closed records that a connection to d ended: the destination was in use
// until now (for probing).
func (s *smart) closed(d *smartDest) {
	if d == nil {
		return
	}
	s.mu.Lock()
	if now := s.now(); now.After(d.used) {
		d.used = now
	}
	s.mu.Unlock()
}

// smartConn watches a TCP connection: whether a reply came (see the top of
// this file) and, when it closes, the fastest burst it saw: reads arriving
// back to back (no pause of smartBurstGap) for at least smartBurstTime that
// moved at least smartRateBytes. A connection the app reads slowly or that
// sits idle (a websocket, a push channel) has no such burst and reports no
// speed, so only the line's speed is measured, not the app's pace.
// Counting goes through sing's counter conn, so copying keeps its fast
// paths.
type smartConn struct {
	*bufio.CounterConn
	mu          sync.Mutex
	start, last time.Time // the current burst
	n           int64     // bytes in it after its first read
	best        float64   // bytes/s of the fastest burst so far
	read, wrote int64     // bytes so far
	firstByte   time.Duration
	timer       *time.Timer
	failed      bool // counted as failed (once)
	once        sync.Once
	done        func(bps float64)
	fail        func(kind string) // nil: the connection is not watched
	replied     func()            // the first byte came back
	ended       func()            // it closed
}

// smartLiveMax open connections are remembered by source address (for
// Connections: the member each went through).
const smartLiveMax = 1 << 16

// sourceKey is how an open connection is found again: its source address.
func sourceKey(addr M.Socksaddr) string {
	if !addr.Addr.IsValid() || addr.Port == 0 {
		return ""
	}
	return net.JoinHostPort(addr.Addr.Unmap().String(), strconv.Itoa(int(addr.Port)))
}

// remember notes that the connection from source went through member i,
// until forget.
func (s *smart) remember(source string, i int) {
	if source == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live == nil {
		s.live = map[string]int{}
	}
	if len(s.live) < smartLiveMax {
		s.live[source] = i
	}
}

func (s *smart) forget(source string) {
	if source == "" {
		return
	}
	s.mu.Lock()
	delete(s.live, source)
	s.mu.Unlock()
}

// MemberFor is the member the open connection from source (ip:port) went
// through, if it is one of this group's.
func (s *smart) MemberFor(source string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.live[source]
	if !ok || i < 0 || i >= len(s.tags) {
		return "", false
	}
	return s.tags[i], true
}

// wrap watches conn, which member i opened to dest for plan p.
func (s *smart) wrap(ctx context.Context, conn net.Conn, p smartPlan, i int, dest M.Socksaddr) net.Conn {
	d := p.dest
	source := ""
	if meta := adapter.ContextFrom(ctx); meta != nil {
		source = sourceKey(meta.Source)
	}
	s.remember(source, i)
	c := &smartConn{done: func(bps float64) { s.rate(d, i, bps) }, replied: func() { s.confirm(d, i) }, ended: func() { s.closed(d); s.forget(source) }}
	if d != nil {
		c.fail = func(kind string) { s.connFailed(ctx, d, i, kind) }
		tls := smartTLSPort(dest.Port)
		if meta := adapter.ContextFrom(ctx); meta != nil && meta.Protocol == C.ProtocolTLS {
			tls = true
		}
		if tls {
			lat := 0.0
			if k := slices.Index(p.cands, i); k >= 0 && k < len(p.lats) {
				lat = p.lats[k]
			}
			c.firstByte = smartFirstByteWait(lat)
		}
	}
	c.CounterConn = bufio.NewCounterConn(conn, []N.CountFunc{c.count}, []N.CountFunc{c.countWrite})
	return c
}

// smartFirstByteWait is how long a TLS connection waits for its first
// byte after the app's first write: smartFirstByteFactor × the member's
// connect latency (ms; 0 unknown), between smartFirstByteMin and
// smartFirstByteMax.
func smartFirstByteWait(latency float64) time.Duration {
	d := time.Duration(smartFirstByteFactor * latency * float64(time.Millisecond))
	return min(max(d, smartFirstByteMin), smartFirstByteMax)
}

func (c *smartConn) count(n int64) {
	if c.countAt(time.Now(), n) && c.replied != nil {
		c.replied()
	}
}

// countAt counts n bytes read at now; it says whether they are the first.
func (c *smartConn) countAt(now time.Time, n int64) (first bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	first = c.read == 0 && n > 0
	if first && c.timer != nil {
		c.timer.Stop()
	}
	c.read += n
	if c.start.IsZero() || now.Sub(c.last) >= smartBurstGap {
		// A new burst: its first read only marks the start (those bytes
		// arrived before it).
		c.start, c.last, c.n = now, now, 0
		return first
	}
	c.n += n
	c.last = now
	if d := now.Sub(c.start); d >= smartBurstTime && c.n >= smartRateBytes {
		c.best = max(c.best, float64(c.n)/d.Seconds())
	}
	return first
}

func (c *smartConn) countWrite(n int64) {
	if n <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.wrote == 0 && c.read == 0 && c.fail != nil && c.firstByte > 0 {
		c.timer = time.AfterFunc(c.firstByte, c.firstByteTimeout)
	}
	c.wrote += n
}

func (c *smartConn) firstByteTimeout() {
	c.mu.Lock()
	if c.read > 0 || c.failed {
		c.mu.Unlock()
		return
	}
	c.failed = true
	c.mu.Unlock()
	c.fail(smartFailFirstByte)
}

func (c *smartConn) Close() error {
	c.once.Do(func() {
		c.mu.Lock()
		best := c.best
		if c.timer != nil {
			c.timer.Stop()
		}
		// The app wrote and nothing came back: the line did not reach the
		// site (a connection the app closed before writing says nothing).
		noReply := c.fail != nil && c.wrote > 0 && c.read == 0 && !c.failed
		c.failed = c.failed || noReply
		c.mu.Unlock()
		if best > 0 {
			c.done(best)
		}
		if noReply {
			c.fail(smartFailNoReply)
		}
		if c.ended != nil {
			c.ended()
		}
	})
	return c.CounterConn.Close()
}

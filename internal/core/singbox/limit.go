package singbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/core"
)

// Listener speed limits (core.KeyLimits). A limited listener's
// connections have their client side wrapped: what passes is taken from
// the listener's bucket and, when that is in debt, the copy waits until
// the debt is paid: the cap, shared by all the listener's connections.
//
// TCP goes through limitConn, which moves at most limitChunk at a time and
// does not let sing's copy unwrap it: splice would move a megabyte at once
// and turn the cap into bursts. A limited connection is capped anyway, so
// it loses nothing by the plain copy. UDP goes through limitPacketConn,
// which drops a packet rather than hold the copy past maxUDPDelay: one
// packet conn carries every flow of a client, and a game on a capped port
// would feel a growing delay worse than a lost packet. Listeners without
// a limit are not wrapped and keep every fast path.

// splitLimits takes the limits out of config. Without them config comes
// back as it is.
func splitLimits(config []byte) ([]byte, map[string]core.Limit, error) {
	if !bytes.Contains(config, []byte(`"`+core.KeyLimits+`"`)) {
		return config, nil, nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(config, &top); err != nil {
		return nil, nil, fmt.Errorf("sing-box config: %w", err)
	}
	raw, ok := top[core.KeyLimits]
	if !ok {
		return config, nil, nil
	}
	var limits map[string]core.Limit
	if err := json.Unmarshal(raw, &limits); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", core.KeyLimits, err)
	}
	for tag, l := range limits {
		if l.Down < 0 || l.Up < 0 {
			return nil, nil, fmt.Errorf("%s: %s: negative rate", core.KeyLimits, tag)
		}
	}
	delete(top, core.KeyLimits)
	rest, err := json.Marshal(top)
	if err != nil {
		return nil, nil, err
	}
	if limits == nil {
		limits = map[string]core.Limit{}
	}
	return rest, limits, nil
}

// canonical is config with its top level's keys sorted and no extra
// space, to compare configs: taking the limits out rewrites it that way.
func canonical(config []byte) []byte {
	var top map[string]json.RawMessage
	if json.Unmarshal(config, &top) != nil {
		return config
	}
	b, err := json.Marshal(top)
	if err != nil {
		return config
	}
	return b
}

// bucket is one direction of one listener: a token bucket that may go
// into debt.
type bucket struct {
	mu     sync.Mutex
	rate   float64 // bytes per second; 0: no limit
	burst  float64
	tokens float64
	last   time.Time
	now    func() time.Time
}

// minBurst is the least a bucket lets pass at once: smaller would make
// the copy wake for every few packets.
const minBurst = 64 << 10

func (b *bucket) setRate(rate int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fresh := b.last.IsZero()
	b.refill()
	b.rate = float64(rate)
	b.burst = max(b.rate/10, minBurst) // about 100 ms
	if fresh || b.rate == 0 || b.tokens > b.burst {
		b.tokens = b.burst
	}
}

func (b *bucket) refill() {
	t := b.now()
	if !b.last.IsZero() && b.rate > 0 {
		b.tokens = min(b.burst, b.tokens+t.Sub(b.last).Seconds()*b.rate)
	}
	b.last = t
}

func (b *bucket) limited() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rate > 0
}

// takeWithin counts n bytes unless that would hold the copy longer than
// most: then it counts nothing and says false.
func (b *bucket) takeWithin(n int64, most time.Duration) (time.Duration, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == 0 {
		return 0, true
	}
	b.refill()
	left := b.tokens - float64(n)
	if left >= 0 {
		b.tokens = left
		return 0, true
	}
	d := time.Duration(-left / b.rate * float64(time.Second))
	if d > most {
		return 0, false
	}
	b.tokens = left
	return d, true
}

// take counts n bytes and says how long to hold the copy.
func (b *bucket) take(n int64) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == 0 {
		return 0
	}
	b.refill()
	b.tokens -= float64(n)
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

// limiter is one listener's two buckets.
type limiter struct{ down, up bucket }

// limits holds every listener's limiter. It outlives a box, so a new
// config with other limits only sets the rates (setAll).
type limits struct {
	mu   sync.RWMutex
	tags map[string]*limiter
	now  func() time.Time
}

func newLimits() *limits { return &limits{tags: map[string]*limiter{}, now: time.Now} }

func (l *limits) setAll(m map[string]core.Limit) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for tag, lim := range l.tags {
		if _, ok := m[tag]; !ok {
			lim.down.setRate(0)
			lim.up.setRate(0)
		}
	}
	for tag, v := range m {
		lim := l.tags[tag]
		if lim == nil {
			lim = &limiter{down: bucket{now: l.now}, up: bucket{now: l.now}}
			l.tags[tag] = lim
		}
		lim.down.setRate(v.Down)
		lim.up.setRate(v.Up)
	}
}

// of is the limiter of an inbound tag; nil when it is not a listener the
// config named (the main port, the TUN).
func (l *limits) of(tag string) *limiter {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.tags[tag]
}

// limitChunk is the most a limited TCP connection moves at once.
const limitChunk = 16 << 10

// limitTracker wraps limited listeners' connections.
type limitTracker struct{ limits *limits }

var _ adapter.ConnectionTracker = (*limitTracker)(nil)

// limited is the limiter of a listener with a limit, else nil. A limit
// set later reaches the listener's new connections; a changed or removed
// one also its open ones.
func (t *limitTracker) limited(tag string) *limiter {
	lim := t.limits.of(tag)
	if lim == nil || (!lim.down.limited() && !lim.up.limited()) {
		return nil
	}
	return lim
}

func (t *limitTracker) RoutedConnection(_ context.Context, conn net.Conn, md adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) net.Conn {
	lim := t.limited(md.Inbound)
	if lim == nil {
		return conn
	}
	return &limitConn{Conn: conn, lim: lim, hold: newHold()}
}

func (t *limitTracker) RoutedPacketConnection(_ context.Context, conn N.PacketConn, md adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) N.PacketConn {
	lim := t.limited(md.Inbound)
	if lim == nil {
		return conn
	}
	return &limitPacketConn{PacketConn: conn, lim: lim, hold: newHold()}
}

// Listeners do not forward TUN flows.
func (t *limitTracker) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

// hold makes a connection's copy wait for its bucket, until it closes.
type hold struct {
	done chan struct{}
	once sync.Once
}

func newHold() *hold { return &hold{done: make(chan struct{})} }

func (h *hold) wait(b *bucket, n int64) {
	if d := b.take(n); d > 0 {
		h.sleep(d)
	}
}

func (h *hold) sleep(d time.Duration) {
	t := time.NewTimer(d)
	select {
	case <-t.C:
	case <-h.done:
		t.Stop()
	}
}

func (h *hold) close() { h.once.Do(func() { close(h.done) }) }

// limitConn is a limited listener's TCP connection, client side: reads
// are up, writes down. It is not ReaderReplaceable or a counter, so sing's
// copy reads and writes through it.
type limitConn struct {
	net.Conn
	lim  *limiter
	hold *hold
}

func (c *limitConn) Read(p []byte) (int, error) {
	if len(p) > limitChunk {
		p = p[:limitChunk]
	}
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.hold.wait(&c.lim.up, int64(n))
	}
	return n, err
}

func (c *limitConn) Write(p []byte) (int, error) {
	var done int
	for len(p) > 0 {
		piece := p[:min(len(p), limitChunk)]
		n, err := c.Conn.Write(piece)
		done += n
		if n > 0 {
			c.hold.wait(&c.lim.down, int64(n))
		}
		if err != nil {
			return done, err
		}
		p = p[n:]
	}
	return done, nil
}

func (c *limitConn) Close() error {
	c.hold.close()
	return c.Conn.Close()
}

// Upstream lets casts (common.Cast) reach the connection underneath; the
// copy does not unwrap it (no ReaderReplaceable).
func (c *limitConn) Upstream() any { return c.Conn }

// maxUDPDelay is the most a limited listener's UDP waits for its bucket;
// past it packets are dropped.
const maxUDPDelay = 200 * time.Millisecond

// limitPacketConn is a limited listener's UDP, client side: packets read
// are up, written down. Like limitConn it is not unwrapped by the copy.
type limitPacketConn struct {
	N.PacketConn
	lim  *limiter
	hold *hold
}

// pass says whether a packet of n bytes goes, after waiting its turn.
func (c *limitPacketConn) pass(b *bucket, n int) bool {
	d, ok := b.takeWithin(int64(n), maxUDPDelay)
	if ok && d > 0 {
		c.hold.sleep(d)
	}
	return ok
}

func (c *limitPacketConn) ReadPacket(buffer *buf.Buffer) (M.Socksaddr, error) {
	for {
		dest, err := c.PacketConn.ReadPacket(buffer)
		if err != nil || c.pass(&c.lim.up, buffer.Len()) {
			return dest, err
		}
		buffer.Reset() // dropped: over the cap
	}
}

func (c *limitPacketConn) WritePacket(buffer *buf.Buffer, dest M.Socksaddr) error {
	if !c.pass(&c.lim.down, buffer.Len()) {
		buffer.Release() // dropped: over the cap
		return nil
	}
	return c.PacketConn.WritePacket(buffer, dest)
}

func (c *limitPacketConn) Close() error {
	c.hold.close()
	return c.PacketConn.Close()
}

func (c *limitPacketConn) Upstream() any { return c.PacketConn }

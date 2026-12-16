package singbox

import (
	"context"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/interrupt"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/protocol/group"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
)

// fallbackOptions configure a linker-fallback outbound: connections go to
// the first member, in order, that is up; when it fails the next takes
// over, and when an earlier one recovers it takes over again.
type fallbackOptions struct {
	Outbounds []string           `json:"outbounds"`
	URL       string             `json:"url,omitempty"`
	Interval  badoption.Duration `json:"interval,omitempty"`
	// Timeout is how long one health check may take.
	Timeout badoption.Duration `json:"timeout,omitempty"`
	// Reset pooled internal connections when a DNS bound group moves.
	InterruptDNSConnections bool `json:"interrupt_dns_connections,omitempty"`
}

const (
	fallbackDefaultInterval = 3 * time.Minute
	fallbackDefaultTimeout  = 5 * time.Second
	// fallbackMaxFailures connection failures in a row take a member down
	// until a health check passes again.
	fallbackMaxFailures = 3
	// fallbackIdle: a group unused for this long (or its interval, when
	// longer) stops testing until it is used again.
	fallbackIdle = 30 * time.Minute
)

// memberHealth is what the fallback knows about one member.
type memberHealth struct {
	tested   bool   // a health check finished
	up       bool   // the last check passed and no failures since
	failures int    // connection failures in a row
	reason   string // why it is down
	downAt   time.Time
}

// fallback is a plain outbound (not an adapter.OutboundGroup) so that it
// sees every connection and can count failures; Core.Groups lists it as a
// group all the same.
type fallback struct {
	outbound.Adapter
	ctx      context.Context
	manager  adapter.OutboundManager
	logger   log.ContextLogger
	tags     []string
	link     string
	interval time.Duration
	timeout  time.Duration
	history  *urltest.HistoryStorage

	members []adapter.Outbound

	mu       sync.Mutex
	health   []memberHealth
	lastUsed time.Time
	checking bool
	wake     chan struct{}
	cancel   context.CancelFunc
	// One generation of pooled internal connections per network, under mu.
	dnsConns map[string]*interrupt.Group
}

func newFallback(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, opt fallbackOptions) (adapter.Outbound, error) {
	if len(opt.Outbounds) == 0 {
		return nil, E.New("missing tags")
	}
	for i, t := range opt.Outbounds {
		if slices.Contains(opt.Outbounds[:i], t) {
			return nil, E.New("duplicate tag: ", t)
		}
	}
	f := &fallback{
		Adapter:  outbound.NewAdapter(compile.TypeFallback, tag, []string{N.NetworkTCP, N.NetworkUDP}, opt.Outbounds),
		ctx:      ctx,
		manager:  service.FromContext[adapter.OutboundManager](ctx),
		logger:   logger,
		tags:     opt.Outbounds,
		link:     opt.URL,
		interval: time.Duration(opt.Interval),
		timeout:  time.Duration(opt.Timeout),
		health:   make([]memberHealth, len(opt.Outbounds)),
		wake:     make(chan struct{}, 1),
	}
	if f.interval <= 0 {
		f.interval = fallbackDefaultInterval
	}
	if f.timeout <= 0 {
		f.timeout = fallbackDefaultTimeout
	}
	if opt.InterruptDNSConnections {
		f.dnsConns = map[string]*interrupt.Group{
			N.NetworkTCP: interrupt.NewGroup(), N.NetworkUDP: interrupt.NewGroup(),
		}
	}
	return f, nil
}

func (f *fallback) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	switch stage {
	case adapter.StartStateStart:
		for i, t := range f.tags {
			ob, ok := f.manager.Outbound(t)
			if !ok {
				return E.New("outbound ", i, " not found: ", t)
			}
			f.members = append(f.members, ob)
		}
		f.history = service.PtrFromContext[urltest.HistoryStorage](f.ctx)
	case adapter.StartStateStarted:
		ctx, cancel := context.WithCancel(f.ctx)
		f.cancel = cancel
		f.mu.Lock()
		f.lastUsed = time.Now() // test once at start
		f.mu.Unlock()
		go f.loop(ctx)
		scope.Add(func() error { cancel(); return nil })
	}
	return nil
}

// idle is how long without connections pauses the checks.
func (f *fallback) idle() time.Duration { return max(fallbackIdle, f.interval) }

// loop runs health checks every interval while the group is in use, and
// at once when woken (a member went down, or the group was used after
// being idle).
func (f *fallback) loop(ctx context.Context) {
	tick := time.NewTicker(f.interval)
	defer tick.Stop()
	f.check(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			f.mu.Lock()
			active := time.Since(f.lastUsed) < f.idle()
			f.mu.Unlock()
			if active {
				f.check(ctx)
			}
		case <-f.wake:
			f.check(ctx)
		}
	}
}

// poke asks the loop for a check now (without blocking).
func (f *fallback) poke() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// check tests every member concurrently.
func (f *fallback) check(ctx context.Context) {
	f.mu.Lock()
	if f.checking {
		f.mu.Unlock()
		return
	}
	f.checking = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.checking = false
		f.mu.Unlock()
	}()
	var wg sync.WaitGroup
	for i, ob := range f.members {
		wg.Add(1)
		go func(i int, ob adapter.Outbound) {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, f.timeout)
			defer cancel()
			ms, err := urltest.URLTest(tctx, f.link, ob)
			if ctx.Err() != nil {
				return
			}
			tag := group.RealTag(ob, "")
			f.mu.Lock()
			before := f.dnsPicksLocked()
			defer f.unlockDNSChange(before)
			h := &f.health[i]
			h.tested = true
			if err != nil {
				if h.up || h.reason == "" {
					h.downAt = time.Now()
				}
				h.up, h.reason = false, "health check failed: "+shortErr(err)
				if f.history != nil {
					f.history.DeleteURLTestHistory(tag)
				}
				return
			}
			h.up, h.failures, h.reason = true, 0, ""
			if f.history != nil {
				f.history.StoreURLTestHistory(tag, &adapter.URLTestHistory{Time: time.Now(), Delay: ms})
			}
		}(i, ob)
	}
	wg.Wait()
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 120 {
		s = s[:120] + "…"
	}
	return s
}

// pickLocked returns the index of the member to use: the first one that is
// up (or not tested yet); if none is, the one that went down longest ago,
// so the group keeps trying rather than failing outright.
func (f *fallback) pickLocked(network string) int {
	best := -1
	for i, ob := range f.members {
		if !slicesContains(ob.Network(), network) {
			continue
		}
		h := f.health[i]
		if h.up || (!h.tested && h.reason == "") {
			return i
		}
		if best < 0 || h.downAt.Before(f.health[best].downAt) {
			best = i
		}
	}
	return best
}

func slicesContains(list []string, s string) bool { return slices.Contains(list, s) }

// dnsPicksLocked and unlockDNSChange bracket a change in member health.
func (f *fallback) dnsPicksLocked() [2]int {
	if f.dnsConns == nil {
		return [2]int{}
	}
	return [2]int{f.pickLocked(N.NetworkTCP), f.pickLocked(N.NetworkUDP)}
}

func (f *fallback) unlockDNSChange(before [2]int) {
	var interrupted []*interrupt.Group
	if f.dnsConns != nil {
		for i, network := range []string{N.NetworkTCP, N.NetworkUDP} {
			if before[i] != f.pickLocked(network) {
				interrupted = append(interrupted, f.dnsConns[network])
				f.dnsConns[network] = interrupt.NewGroup()
			}
		}
	}
	f.mu.Unlock()
	for _, g := range interrupted {
		g.Interrupt(false)
	}
}

func (f *fallback) use(ctx context.Context, network string) (int, adapter.Outbound, *interrupt.Group) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wasIdle := time.Since(f.lastUsed) >= f.idle()
	f.lastUsed = time.Now()
	if wasIdle {
		f.poke()
	}
	i := f.pickLocked(network)
	if i < 0 {
		return -1, nil, nil
	}
	if interrupt.IsExternalConnectionFromContext(ctx) {
		return i, f.members[i], nil
	}
	return i, f.members[i], f.dnsConns[network]
}

// result records the outcome of a connection through member i.
func (f *fallback) result(ctx context.Context, i int, network string, err error) {
	f.mu.Lock()
	before := f.dnsPicksLocked()
	defer f.unlockDNSChange(before)
	h := &f.health[i]
	if err == nil {
		h.failures = 0
		if !h.up && h.tested {
			// A real connection got through: it is back.
			h.up, h.reason = true, ""
		}
		return
	}
	if E.IsClosedOrCanceled(err) {
		return
	}
	f.logger.ErrorContext(ctx, err)
	h.failures++
	if h.failures >= fallbackMaxFailures && (h.up || !h.tested) {
		h.up, h.tested = false, true
		h.downAt = time.Now()
		h.reason = fmt.Sprintf("%d connection failures in a row: %s", h.failures, shortErr(err))
		if f.history != nil {
			f.history.DeleteURLTestHistory(group.RealTag(f.members[i], network))
		}
		f.poke() // see whether it is really down, and who else is up
	}
}

// All lists the members.
func (f *fallback) All() []string { return f.tags }

// Selected is the member connections on network go to now.
func (f *fallback) Selected(network string) adapter.Outbound {
	if network == "" {
		network = N.NetworkTCP
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if i := f.pickLocked(network); i >= 0 {
		return f.members[i]
	}
	return nil
}

// Unhealthy maps members that are down to the reason.
func (f *fallback) Unhealthy() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for i, h := range f.health {
		if !h.up && h.reason != "" {
			out[f.tags[i]] = h.reason
		}
	}
	return out
}

// URLTest tests every member now.
func (f *fallback) URLTest(ctx context.Context) (map[string]uint16, error) {
	f.check(ctx)
	out := map[string]uint16{}
	for _, ob := range f.members {
		if f.history != nil {
			if h := f.history.LoadURLTestHistory(group.RealTag(ob, "")); h != nil {
				out[ob.Tag()] = h.Delay
			}
		}
	}
	return out, nil
}

// DialContext implements adapter.Outbound.
func (f *fallback) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	nw := N.NetworkName(network)
	i, ob, generation := f.use(ctx, nw)
	if ob == nil {
		return nil, E.New("missing supported outbound")
	}
	conn, err := ob.DialContext(ctx, network, dest)
	f.result(ctx, i, nw, err)
	if err == nil && generation != nil {
		f.mu.Lock()
		if generation != f.dnsConns[nw] {
			f.mu.Unlock()
			_ = conn.Close()
			return nil, net.ErrClosed
		}
		conn = generation.NewConn(conn, false)
		f.mu.Unlock()
	}
	return conn, err
}

// ListenPacket implements adapter.Outbound.
func (f *fallback) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	i, ob, generation := f.use(ctx, N.NetworkUDP)
	if ob == nil {
		return nil, E.New("missing supported outbound")
	}
	conn, err := ob.ListenPacket(ctx, dest)
	f.result(ctx, i, N.NetworkUDP, err)
	if err == nil && generation != nil {
		f.mu.Lock()
		if generation != f.dnsConns[N.NetworkUDP] {
			f.mu.Unlock()
			_ = conn.Close()
			return nil, net.ErrClosed
		}
		conn = generation.NewPacketConn(conn, false)
		f.mu.Unlock()
	}
	return conn, err
}

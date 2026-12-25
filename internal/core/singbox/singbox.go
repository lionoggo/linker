// Package singbox embeds sing-box as Linker's proxy core.
//
// Protocol support depends on build tags (see Makefile TAGS): QUIC-based
// protocols (Hysteria2, TUIC) need with_quic, uTLS and REALITY need
// with_utls, the TUN stack needs with_gvisor.
package singbox

import (
	"context"
	"fmt"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"sync"
	"sync/atomic"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

// Core runs sing-box in-process.
type Core struct {
	mu     sync.Mutex
	box    *box.Box
	cancel context.CancelFunc
	ctrl   *controller
	// totals counts bytes in process, so the once-a-second traffic sample
	// does not fetch and decode every connection over the clash API.
	totals *trafficcontrol.Manager
	closed *closedLog // numbers totals' closed connections (ClosedConnections)
	notes  *connNotes // failure reasons and direct destinations (noteTracker)
	ctx    context.Context
	dnsVia map[string]string // named DNS transports and their detours
	// platform, when set, is the host's platform interface (the iOS
	// Packet Tunnel): it opens the TUN interface and watches the default
	// network for the core.
	platform adapter.PlatformInterface
	// sink receives the core's log lines (SetLogSink).
	sink atomic.Pointer[func(core.LogLine)]
	// logRank is the least important log level passed to sink.
	logRank atomic.Int32
	// probeTest is set by tests only (probe.go).
	probeTest *probeHook
	// tn watches the config's tailnet endpoint, when it has one (tailnet.go).
	tn *tailnetWatch
}

var _ core.Core = (*Core)(nil)

// New returns a stopped core.
func New() *Core { return &Core{} }

// NewWithPlatform returns a stopped core whose TUN interface and network
// monitoring come from p, as on iOS, where only the Network Extension
// may create the interface.
func NewWithPlatform(p adapter.PlatformInterface) *Core { return &Core{platform: p} }

// Name implements core.Core.
func (c *Core) Name() string { return "sing-box" }

// Version implements core.Core.
func (c *Core) Version() string { return C.Version }

func parse(ctx context.Context, config []byte) (option.Options, error) {
	opts, err := json.UnmarshalExtendedContext[option.Options](ctx, config)
	if err != nil {
		return option.Options{}, fmt.Errorf("sing-box config: %w", err)
	}
	if err := prepareNamedDNSRuleSets(ctx, &opts); err != nil {
		return option.Options{}, err
	}
	return opts, nil
}

// Check implements core.Core: it parses the config and builds (but does
// not start) a box, which catches unknown fields and bad references.
func (c *Core) Check(config []byte) error {
	_, err := c.CheckRules(config)
	return err
}

// CheckRules implements core.RuleChecker: Check, and the text of each
// route rule as Connections reports it (cleanRule).
func (c *Core) CheckRules(config []byte) ([]string, error) {
	core.ClearTailscaleEnv()
	ctx, cancel := context.WithCancel(c.baseContext())
	defer cancel()
	opts, err := parse(ctx, config)
	if err != nil {
		return nil, err
	}
	ctx = withULAQueryFilter(ctx, opts)
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		return nil, fmt.Errorf("sing-box: %w", err)
	}
	var names []string
	for _, r := range b.Router().Rules() {
		names = append(names, cleanRule(r.String()))
	}
	// Start enforces this too, but only after the running core is stopped:
	// catch it here, while the previous core still serves.
	routeErr := prepareNamedDNSRouting(b.Router(), opts)
	// A WireGuard endpoint builds its network stack when created but
	// registers the stack's cleanup only when it starts, and a checked
	// box never starts: run just that registration and clean up, or every
	// check of such a config leaks a stack and its goroutines.
	scope := adapter.NewScope(ctx, log.NewNOPFactory().Logger())
	for _, e := range b.Endpoint().Endpoints() {
		if e.Type() == C.TypeWireGuard {
			_ = e.Start(adapter.StartStateInitialize, scope)
		}
	}
	err = b.Close()
	_ = scope.Close()
	if err != nil {
		return nil, err
	}
	if routeErr != nil {
		return nil, routeErr
	}
	return names, nil
}

// baseContext is the box context, with the platform interface when the
// core has one. Check uses it too: without a platform, sing-box watches the
// network itself, through a netlink socket that Android does not allow apps
// to open, so even checking a config would fail there.
func (c *Core) baseContext() context.Context {
	local, _ := c.platform.(LocalDNS)
	ctx := boxContext(context.Background(), local)
	if c.platform != nil {
		ctx = service.ContextWith[adapter.PlatformInterface](ctx, c.platform)
	}
	return ctx
}

// Start implements core.Core.
func (c *Core) Start(config []byte) error {
	// The Tailscale library reads an auth key and a control server from
	// the environment when the config leaves them empty.
	core.ClearTailscaleEnv()
	ctx, cancel := context.WithCancel(c.baseContext())
	opts, err := parse(ctx, config)
	if err != nil {
		cancel()
		return err
	}
	ctx = withULAQueryFilter(ctx, opts)
	c.mu.Lock()
	defer c.mu.Unlock()
	// Listeners must be released before the new box binds the same ports.
	c.stopLocked()
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		cancel()
		return fmt.Errorf("sing-box: %w", err)
	}
	dnsVia := dnsDetours(opts)
	prepareDNSSelections(ctx, b.Outbound(), dnsVia, opts.Outbounds)
	if err := prepareNamedDNSRouting(b.Router(), opts); err != nil {
		_ = b.Close()
		cancel()
		return err
	}
	// The log factory takes the writer after the box is made: passed as
	// box.Options.PlatformLogWriter, it would also turn on the cache file
	// (cache.db in the working directory) and the traffic API.
	if f := service.FromContext[log.Factory](ctx); f != nil {
		f.AttachPlatformWriter(logWriter{c})
	}
	totals := trafficcontrol.NewManager()
	b.Router().AppendTracker(totals)
	// After totals: notes why connections failed and where direct ones went.
	notes := newConnNotes()
	b.Router().AppendTracker(&noteTracker{notes: notes})
	if err := b.Start(); err != nil {
		_ = b.Close()
		cancel()
		return fmt.Errorf("sing-box start: %w", err)
	}
	c.box, c.cancel, c.ctrl, c.totals, c.closed, c.ctx, c.notes = b, cancel, controllerFrom(opts), totals, newClosedLog(), ctx, notes
	c.dnsVia = dnsVia
	c.tn = nil
	if ep, tag := tailnetEndpoint(b.Endpoint().Endpoints()); ep != nil {
		c.tn = watchTailnet(ctx, ep, tag)
	}
	return nil
}

// Stop implements core.Core.
func (c *Core) Stop() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopLocked()
}

func (c *Core) stopLocked() error {
	if c.box == nil {
		return nil
	}
	c.cancel()
	err := c.box.Close()
	c.box, c.cancel, c.ctrl, c.dnsVia, c.tn = nil, nil, nil, nil, nil
	return err
}

// URLTestAlive implements core.URLTestHistory. sing-box keeps a url-test
// result per outbound and drops it when a test fails, so a running url-test
// group's member without a result did not answer its last test.
func (c *Core) URLTestAlive(tag string) (alive, known bool) {
	c.mu.Lock()
	ctx := c.ctx
	running := c.box != nil
	c.mu.Unlock()
	if !running || ctx == nil {
		return false, false
	}
	h := service.PtrFromContext[urltest.HistoryStorage](ctx)
	if h == nil {
		return false, false
	}
	return h.LoadURLTestHistory(tag) != nil, true
}

// Running implements core.Core.
func (c *Core) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.box != nil
}

func (c *Core) running() (*box.Box, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.box == nil {
		return nil, core.ErrNotRunning
	}
	return c.box, nil
}

// Groups implements core.Core.
func (c *Core) Groups() ([]core.GroupState, error) {
	b, err := c.running()
	if err != nil {
		return nil, err
	}
	var out []core.GroupState
	for _, ob := range b.Outbound().Outbounds() {
		if fb, ok := ob.(*fallback); ok {
			st := core.GroupState{Name: ob.Tag(), Type: "fallback", Members: fb.All()}
			if sel := fb.Selected(""); sel != nil {
				st.Selected = sel.Tag()
				st.Now = nowOf(b, sel)
			}
			if u := fb.Unhealthy(); len(u) > 0 {
				st.Unhealthy = u
			}
			out = append(out, st)
			continue
		}
		if sm, ok := ob.(*smart); ok {
			st := core.GroupState{Name: ob.Tag(), Type: "smart", Members: sm.All()}
			if sel := sm.Selected(""); sel != nil {
				st.Selected = sel.Tag()
				st.Now = nowOf(b, sel)
			}
			st.Scores, st.LastSwitch = sm.Scores()
			st.SiteMoves = sm.SiteMoves()
			out = append(out, st)
			continue
		}
		if lb, ok := ob.(*loadBalance); ok {
			st := core.GroupState{Name: ob.Tag(), Type: "load-balance", Strategy: "round-robin", Members: lb.All()}
			if lb.hashing {
				st.Strategy = "consistent-hashing"
			}
			if sel := lb.Selected(""); sel != nil {
				st.Selected = sel.Tag()
				st.Now = nowOf(b, sel)
			}
			out = append(out, st)
			continue
		}
		g, ok := ob.(adapter.OutboundGroup)
		if !ok {
			continue
		}
		st := core.GroupState{Name: ob.Tag(), Members: g.All()}
		switch ob.Type() {
		case C.TypeSelector:
			st.Type = "select"
		case C.TypeURLTest:
			st.Type = "url-test"
		default:
			st.Type = ob.Type()
		}
		if sel := g.Selected(""); sel != nil {
			st.Selected = sel.Tag()
			st.Now = nowOf(b, ob)
		}
		out = append(out, st)
	}
	return out, nil
}

// nowOf is the node a group's traffic goes to now. sing-box's RealTag
// follows its own groups; Linker's fallback, smart and load-balance
// outbounds are plain outbounds to it, so they are followed here (a
// select group over the smart "Auto" reports Auto's node, not "Auto").
func nowOf(b *box.Box, ob adapter.Outbound) string {
	tag := group.RealTag(ob, "")
	for range 8 {
		x, ok := b.Outbound().Outbound(tag)
		if !ok {
			return tag
		}
		var next adapter.Outbound
		switch g := x.(type) {
		case *smart:
			next = g.Selected("")
		case *fallback:
			next = g.Selected("")
		case *loadBalance:
			next = g.Selected("")
		default:
			return tag
		}
		if next == nil {
			return "" // no member yet (a smart group still testing)
		}
		tag = group.RealTag(next, "")
	}
	return tag
}

// Select implements core.Core.
func (c *Core) Select(groupName, member string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.box == nil {
		return core.ErrNotRunning
	}
	ob, ok := c.box.Outbound().Outbound(groupName)
	if !ok {
		return fmt.Errorf("group %q not found", groupName)
	}
	sel, ok := ob.(*group.Selector)
	if !ok {
		return fmt.Errorf("group %q is %s, only select groups can be switched", groupName, ob.Type())
	}
	old := sel.Selected("")
	if !sel.SelectOutbound(member) {
		return fmt.Errorf("group %q has no member %q", groupName, member)
	}
	if old != sel.Selected("") {
		// Besides the selector's own interrupt, close pooled connections
		// (including a dial that was still in flight) to the old member.
		c.resetDetouredDNS(groupName)
	}
	return nil
}

// Test implements core.Core. Names are tested concurrently.
func (c *Core) Test(ctx context.Context, names []string, url string, timeout time.Duration) ([]core.Delay, error) {
	b, err := c.running()
	if err != nil {
		return nil, err
	}
	out := make([]core.Delay, len(names))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 16)
	for i, name := range names {
		out[i].Name = name
		ob, ok := b.Outbound().Outbound(name)
		if !ok {
			out[i].Error = "not found"
			continue
		}
		wg.Add(1)
		go func(i int, ob adapter.Outbound) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			ms, err := urltest.URLTest(tctx, url, ob)
			if err != nil {
				out[i].Error = err.Error()
				return
			}
			// A success reports at least 1 ms: 0 would read as "no result"
			// (and is dropped from JSON by omitempty).
			out[i].MS = max(int(ms), 1)
		}(i, ob)
	}
	wg.Wait()
	return out, nil
}

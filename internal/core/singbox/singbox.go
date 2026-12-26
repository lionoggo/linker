// Package singbox embeds sing-box as Linker's proxy core.
//
// Protocol support depends on build tags (see Makefile TAGS): QUIC-based
// protocols (Hysteria2, TUIC) need with_quic, uTLS and REALITY need
// with_utls, the TUN stack needs with_gvisor.
package singbox

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/uuid/v5"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/neighbor"
)

// Core runs sing-box in-process.
type Core struct {
	mu  sync.Mutex
	box *box.Box
	// pending is the box CheckRules built last, for Start (prepared).
	pmu     sync.Mutex
	pending *prepared
	cancel  context.CancelFunc
	ctrl    *controller
	// totals counts bytes in process, so the once-a-second traffic sample
	// does not fetch and decode every connection over the clash API.
	totals *trafficcontrol.Manager
	closed *closedLog   // numbers totals' closed connections (ClosedConnections)
	notes  *connNotes   // failure reasons and direct destinations (noteTracker)
	owner  *ownerLookup // apps looked up after routing (noteTracker), or nil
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
	// limits are the listeners' speed limits (limit.go); runConfig is the
	// running config without them (canonical), so a config that changes only the
	// limits keeps the box and its connections.
	limits    *limits
	runConfig []byte
	runLimits map[string]core.Limit
	// runPinned are the rule-set files the running box read once and does
	// not watch (prepared).
	runPinned []fileStamp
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

// decode reads a config (without Linker's own limits key) into options.
func decode(ctx context.Context, config []byte) (option.Options, error) {
	opts, err := json.UnmarshalExtendedContext[option.Options](ctx, config)
	if err != nil {
		return option.Options{}, fmt.Errorf("sing-box config: %w", err)
	}
	return opts, nil
}

func parse(ctx context.Context, config []byte) (option.Options, error) {
	config, _, err := splitLimits(config)
	if err != nil {
		return option.Options{}, err
	}
	opts, err := decode(ctx, config)
	if err != nil {
		return option.Options{}, err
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
//
// On a desktop or the Helper (no platform interface), the box it built is
// kept for a moment (prepared), and a Start of the same config right after
// starts that box instead of building it again: with a large profile,
// building is most of the time a start takes. A check of another config,
// or preparedTTL without a start, closes it.
//
// A config with a tailnet is not kept: its identity may be replaced on the
// disk between the check and the start (core.TailnetState), and the endpoint
// must be built after that.
func (c *Core) CheckRules(config []byte) ([]string, error) {
	rest, _, err := splitLimits(config)
	if err != nil {
		return nil, err
	}
	keep := c.platform == nil
	var key []byte
	if keep {
		key = canonical(rest)
		if names, ok := c.preparedNames(key); ok {
			return names, nil
		}
	}
	p, err := c.parseBox(rest)
	if err != nil {
		return nil, err
	}
	// Whatever Start would refuse is refused here, while the previous core
	// still serves.
	if err := p.build(); err != nil {
		return nil, err
	}
	if keep && !hasTailscale(p.opts) {
		p.key = key
		c.prepare(p)
		return p.names, nil
	}
	c.takePrepared(nil) // the box of a config checked before
	if err := p.discard(); err != nil {
		return nil, err
	}
	return p.names, nil
}

// preparedTTL is how long a checked box waits for its Start.
var preparedTTL = 30 * time.Second

// prepared is a config parsed and built, not started (CheckRules, Start).
type prepared struct {
	key    []byte // canonical config without limits
	box    *box.Box
	ctx    context.Context
	cancel context.CancelFunc
	opts   option.Options
	names  []string
	timer  *time.Timer
	// files are the local rule sets the box read when it was built;
	// pinned are those it does not watch (prepareNamedDNSRuleSets).
	files, pinned []fileStamp
}

// parseBox reads config (without limits) for build. It changes nothing
// outside itself, so Start calls it while the previous core still runs.
func (c *Core) parseBox(config []byte) (*prepared, error) {
	// The Tailscale library reads an auth key and a control server from
	// the environment when the config leaves them empty.
	core.ClearTailscaleEnv()
	ctx, cancel := context.WithCancel(c.baseContext())
	p := &prepared{ctx: ctx, cancel: cancel}
	var err error
	if p.opts, err = decode(ctx, config); err != nil {
		cancel()
		return nil, err
	}
	// Stamped before anything reads them: a later change is then seen.
	local := localRuleSets(p.opts)
	for _, i := range local {
		p.files = append(p.files, stampRuleSet(ctx, p.opts.Route.RuleSet[i])...)
	}
	var sets []option.RuleSet
	if p.opts.Route != nil {
		sets = slices.Clone(p.opts.Route.RuleSet)
	}
	if err := prepareNamedDNSRuleSets(ctx, &p.opts); err != nil {
		cancel()
		return nil, err
	}
	for _, i := range local {
		if p.opts.Route.RuleSet[i].Type == C.RuleSetTypeInline {
			p.pinned = append(p.pinned, stampRuleSet(ctx, sets[i])...)
		}
	}
	// The DNS servers read this from the context when they are made, so it
	// stays with the box.
	p.ctx = withULAQueryFilter(ctx, p.opts)
	return p, nil
}

// build makes p's box: everything that can be refused before it starts, and
// everything that may be done only once to a box (prepareNamedDNSRouting
// wraps its rules). On an error nothing is left behind.
func (p *prepared) build() error {
	b, err := box.New(box.Options{Options: p.opts, Context: p.ctx})
	if err != nil {
		p.cancel()
		return fmt.Errorf("sing-box: %w", err)
	}
	p.box = b
	// The device rule (bindDeviceIdentity) wraps the first rule and
	// names it as the rule it wraps.
	for _, r := range b.Router().Rules() {
		p.names = append(p.names, cleanRule(r.String()))
	}
	if err := prepareNamedDNSRouting(b.Router(), p.opts); err != nil {
		_ = p.discard()
		return err
	}
	return nil
}

func (p *prepared) discard() error { return discard(p.ctx, p.box, p.cancel) }

func hasTailscale(opts option.Options) bool {
	return slices.ContainsFunc(opts.Endpoints, func(e option.Endpoint) bool { return e.Type == C.TypeTailscale })
}

// prepare keeps p for a Start of the same config, closing the box kept
// before it.
func (c *Core) prepare(p *prepared) {
	c.pmu.Lock()
	old := c.pending
	c.pending = p
	p.timer = time.AfterFunc(preparedTTL, func() {
		c.pmu.Lock()
		mine := c.pending == p
		if mine {
			c.pending = nil
		}
		c.pmu.Unlock()
		if mine {
			_ = p.discard()
		}
	})
	c.pmu.Unlock()
	if old != nil {
		old.timer.Stop()
		_ = old.discard()
	}
}

// preparedNames is the rule names of the kept box when it was built from
// the config key and the rule-set files are still the ones it read.
func (c *Core) preparedNames(key []byte) ([]string, bool) {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	if c.pending == nil || !bytes.Equal(c.pending.key, key) || !unchanged(c.pending.files) {
		return nil, false
	}
	c.pending.timer.Reset(preparedTTL)
	return c.pending.names, true
}

// takePrepared hands the kept box to Start when it was built from the
// config key and the rule-set files are still the ones it read; any other
// kept box is closed.
func (c *Core) takePrepared(key []byte) *prepared {
	c.pmu.Lock()
	p := c.pending
	c.pending = nil
	c.pmu.Unlock()
	if p == nil {
		return nil
	}
	p.timer.Stop()
	if !bytes.Equal(p.key, key) || !unchanged(p.files) {
		_ = p.discard()
		return nil
	}
	return p
}

// discard closes a box that was built and never started.
//
// A WireGuard endpoint (sing-box's, or Linker's AmneziaWG one) builds its
// network stack when created but registers the stack's cleanup only when
// it starts, and such a box never starts: run just that registration and
// clean up, or every check of such a config leaks a stack and its
// goroutines.
func discard(ctx context.Context, b *box.Box, cancel context.CancelFunc) error {
	defer cancel()
	scope := adapter.NewScope(ctx, log.NewNOPFactory().Logger())
	for _, e := range b.Endpoint().Endpoints() {
		if t := e.Type(); t == C.TypeWireGuard || t == core.TypeAmneziaWG {
			_ = e.Start(adapter.StartStateInitialize, scope)
		}
	}
	err := b.Close()
	_ = scope.Close()
	return err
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
	rest, lims, err := splitLimits(config)
	if err != nil {
		return err
	}
	same := canonical(rest)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.limits == nil {
		c.limits = newLimits()
	}
	if c.box != nil && bytes.Equal(same, c.runConfig) && !maps.Equal(lims, c.runLimits) && unchanged(c.runPinned) {
		// Only the limits changed: open connections keep going, at the
		// new rates. The same config with the same limits still restarts:
		// it is how Linker starts afresh after a network change.
		c.limits.setAll(lims)
		c.runLimits = lims
		return nil
	}
	p := c.takePrepared(same)
	if p != nil {
		// Checked just now (CheckRules): start the box that check built.
		// A box binds its ports when it starts, not when it is built.
		c.stopLocked()
	} else {
		if p, err = c.parseBox(rest); err != nil {
			return err
		}
		// Listeners must be released before the new box binds the same ports.
		c.stopLocked()
		if err := p.build(); err != nil {
			return err
		}
	}
	ctx, cancel, opts, b := p.ctx, p.cancel, p.opts, p.box
	// Refusals of public IPv6 (IPv6 off) are recorded as requests. Before
	// bindDeviceIdentity: the first rule binds the device before any rule
	// records it.
	closed := newClosedLog()
	// Desktop and Helper: name the apps sing-box does not look up.
	var owner *ownerLookup
	if c.platform == nil {
		owner = newOwnerLookup(log.NewNOPFactory().Logger(), b.Router().NeedFindProcess)
	}
	recordRefusals(b.Router().Rules(), ipv6OffRules(opts), closed, owner)
	if c.platform != nil {
		bindOwnerRules(b.Router().Rules(), opts, c.platform.UsePlatformConnectionOwnerFinder(), selfUID())
	}
	logLANRefusals(b.Router().Rules(), lanSourceRules(opts), c.lanRefusalLogf)
	if c.platform == nil && opts.Route != nil {
		bindDeviceIdentity(b.Router().Rules(), neighbor.Lookup)
	}
	dnsVia := dnsDetours(opts)
	prepareDNSSelections(ctx, b.Outbound(), dnsVia, opts.Outbounds)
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
	b.Router().AppendTracker(&noteTracker{notes: notes, owner: owner, open: func(id uuid.UUID) bool { return totals.Connection(id) != nil }})
	// Last: listeners' speed limits wrap what the others hand on.
	c.limits.setAll(lims)
	b.Router().AppendTracker(&limitTracker{limits: c.limits})
	if err := b.Start(); err != nil {
		_ = b.Close()
		owner.Close()
		cancel()
		return fmt.Errorf("sing-box start: %w", err)
	}
	c.owner = owner
	c.box, c.cancel, c.ctrl, c.totals, c.closed, c.ctx, c.notes = b, cancel, controllerFrom(opts), totals, closed, ctx, notes
	c.runConfig, c.runLimits, c.runPinned = same, lims, p.pinned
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
	// The context first: it ends dials in flight, which Close would wait for.
	c.cancel()
	err := c.box.Close()
	c.owner.Close()
	c.owner = nil
	c.box, c.cancel, c.ctrl, c.dnsVia, c.tn = nil, nil, nil, nil, nil
	c.runConfig, c.runLimits, c.runPinned = nil, nil, nil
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
	c.recordSpeedTest(ctx, b, out)
	return out, nil
}

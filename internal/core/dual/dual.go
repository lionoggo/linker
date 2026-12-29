// Package dual switches between two cores: the in-process one for normal
// use, and one in the Linker Helper for enhanced mode (which needs
// administrator rights). Only one runs at a time; switching stops the other
// first, since both would listen on the same proxy port.
package dual

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helperrev"
)

// Remote is the helper side: a core that can say whether it is reachable.
type Remote interface {
	core.Core
	Ping(ctx context.Context) error
}

// ErrNoHelper means enhanced mode was asked for but the helper does not answer.
var ErrNoHelper = errors.New("the Linker Helper is not running")

// Core is a core.Core (and Stats, Fetcher, Downloader) over Local and Remote.
type Core struct {
	Local  core.Core
	Remote Remote // nil: enhanced mode is not available here

	mu       sync.Mutex
	remote   bool
	switched time.Time // when UseRemote last changed cores
	sink     func(core.LogLine)
	polling  bool   // pollLogs runs
	logLevel string // asked of the helper's log ("" until set: all it keeps)
	hooks    HelperHooks
}

// HelperHooks are told when the Helper's core is about to start or stop:
// the daemon hands the tailnet's identity over to it and takes it back,
// and moves the files it received. They get the Helper directly and must
// not call this Core.
type HelperHooks interface {
	BeforeHelperStart(r Remote, config []byte)
	AfterHelperStart(r Remote, config []byte, err error)
	BeforeHelperStop(r Remote)
}

// SetHelperHooks sets the hooks (nil: none).
func (d *Core) SetHelperHooks(h HelperHooks) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hooks = h
}

// Helper is the Helper's core (nil when there is none here), whether it
// is the current one or not.
func (d *Core) Helper() Remote { return d.Remote }

// helperHooks is the hooks when the Helper's core is the current one.
func (d *Core) helperHooks() HelperHooks {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.remote && d.Remote != nil {
		return d.hooks
	}
	return nil
}

// New returns a Core that starts in normal (local) mode.
func New(local core.Core, remote Remote) *Core { return &Core{Local: local, Remote: remote} }

// UseRemote picks the core the next Start runs on, stopping the other one
// if it runs. Asking for the helper fails with ErrNoHelper when it does not
// answer; the current core is left alone then.
func (d *Core) UseRemote(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if on == d.remote {
		return nil
	}
	if on {
		if d.Remote == nil {
			return ErrNoHelper
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := d.Remote.Ping(ctx)
		cancel()
		if err != nil {
			return ErrNoHelper
		}
		if d.Local.Running() {
			if err := d.Local.Stop(); err != nil {
				return err
			}
		}
	} else if d.Remote != nil {
		if d.remote && d.hooks != nil {
			d.hooks.BeforeHelperStop(d.Remote)
		}
		// Stop it whatever it reports: stopping a stopped core is a no-op,
		// and a core left running would keep its ports.
		if err := d.Remote.Stop(); err != nil {
			return err
		}
	}
	d.remote = on
	d.switched = time.Now()
	return nil
}

// HelperRunning reports whether the helper runs a core now (whichever core
// is current here): one left running for an update can be taken over.
func (d *Core) HelperRunning() bool {
	return d.Remote != nil && d.Remote.Running()
}

// Remoted reports whether the helper's core is the current one.
func (d *Core) Remoted() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.remote
}

// PrivateRuleSets reports whether the current core runs on private copies
// of the rule set files, made when it started, and so does not see a file
// change: the Linker Helper's does (UpdateRuleSet hands it new contents).
// A core in this process reads and watches the files themselves, also the
// elevated one on Windows, which says so.
func (d *Core) PrivateRuleSets() bool {
	c, remote := d.current()
	if p, ok := c.(interface{ PrivateRuleSets() bool }); ok {
		return remote && p.PrivateRuleSets()
	}
	return remote
}

// UpdateRuleSet implements core.RuleSetUpdater on the core in use.
func (d *Core) UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error {
	if u, ok := d.cur().(core.RuleSetUpdater); ok {
		return u.UpdateRuleSet(ctx, tag, format, size, body)
	}
	return core.ErrRuleSetUpdateUnsupported
}

// HelperFeatures are what the helper can do (core.HelperFeatures).
func (d *Core) HelperFeatures() []string {
	if v, ok := d.Remote.(interface{ HelperFeatures() []string }); ok {
		return v.HelperFeatures()
	}
	return nil
}

// HelperRevision is the revision of the helper (internal/helperrev; ""
// when it does not answer or predates revisions).
func (d *Core) HelperRevision() string {
	if v, ok := d.Remote.(interface{ HelperRevision() string }); ok {
		return v.HelperRevision()
	}
	return ""
}

// HelperLogs returns the ends of the Linker Helper's own logs; ErrNoHelper
// where there is no Helper that keeps any (the Windows app runs its
// privileged core in its own process).
func (d *Core) HelperLogs(ctx context.Context) (core.HelperLogs, error) {
	if r, ok := d.Remote.(core.HelperLogReader); ok {
		return r.HelperLogs(ctx)
	}
	return core.HelperLogs{}, ErrNoHelper
}

// HelperReady reports whether the helper answers now.
func (d *Core) HelperReady(ctx context.Context) bool {
	return d.Remote != nil && d.Remote.Ping(ctx) == nil
}

// HelperCompatible checks RPC and core compatibility without coupling the
// installed helper to the desktop application's release number.
func (d *Core) HelperCompatible(ctx context.Context) (bool, error) {
	ok, _, err := d.HelperCompatibility(ctx)
	return ok, err
}

// HelperCompatibility is HelperCompatible plus the Linker release the
// Helper comes from ("" when it cannot say), read at once.
func (d *Core) HelperCompatibility(ctx context.Context) (bool, string, error) {
	if h, ok := d.Remote.(interface {
		CompatibilityContext(context.Context, string, string) (bool, string, error)
	}); ok {
		return h.CompatibilityContext(ctx, d.Local.Name(), d.Local.Version())
	}
	ok, err := d.helperCompatible(ctx)
	return ok, "", err
}

func (d *Core) helperCompatible(ctx context.Context) (bool, error) {
	if h, ok := d.Remote.(interface {
		CompatibleContext(context.Context, string, string) (bool, error)
	}); ok {
		return h.CompatibleContext(ctx, d.Local.Name(), d.Local.Version())
	}
	if d.Remote == nil {
		return false, ErrNoHelper
	}
	// In-process adapters already implement the Go core contract directly.
	// Network-backed clients above additionally verify the wire generation.
	if err := d.Remote.Ping(ctx); err != nil {
		return false, err
	}
	return d.Remote.Name() == d.Local.Name() && d.Remote.Version() != "" &&
		strings.TrimPrefix(d.Remote.Version(), "v") == strings.TrimPrefix(d.Local.Version(), "v"), nil
}

// HelperStatus is whether the Helper can be used and whether an update of it
// is due (core.HelperStatus), read at once.
func (d *Core) HelperStatus(ctx context.Context) (core.HelperStatus, error) {
	if h, ok := d.Remote.(interface {
		StatusContext(context.Context, string, string) (core.HelperStatus, error)
	}); ok {
		return h.StatusContext(ctx, d.Local.Name(), d.Local.Version())
	}
	compatible, release, err := d.HelperCompatibility(ctx)
	if err != nil {
		return core.HelperStatus{}, err
	}
	// The core in this process (Windows) is always this build's.
	st := core.HelperStatus{Compatible: compatible, Linker: release, Revision: d.HelperRevision(), Features: d.HelperFeatures()}
	st.Outdated = !compatible || st.Revision != helperrev.Revision
	return st, nil
}

func (d *Core) HelperSupportsNamedDNS(ctx context.Context) bool {
	supported, err := d.HelperSupportsNamedDNSContext(ctx)
	return err == nil && supported
}

// HelperSupportsNamedDNSContext is HelperSupportsNamedDNS with the probe's
// error, so a caller can tell an unreachable Helper from one that lacks
// the capability.
func (d *Core) HelperSupportsNamedDNSContext(ctx context.Context) (bool, error) {
	if h, ok := d.Remote.(interface {
		SupportsNamedDNSContext(context.Context) (bool, error)
	}); ok {
		return h.SupportsNamedDNSContext(ctx)
	}
	return false, nil
}

// HelperSupportsTailnetContext reports whether the Helper runs the
// embedded tailnet, with the probe's error.
func (d *Core) HelperSupportsTailnetContext(ctx context.Context) (bool, error) {
	if h, ok := d.Remote.(interface {
		SupportsTailnetContext(context.Context) (bool, error)
	}); ok {
		return h.SupportsTailnetContext(ctx)
	}
	return false, nil
}

// HelperSupportsIPv6ULAContext reports whether the Helper's core filters
// public IPv6 DNS answers for ipv6_allow_ula, with the probe's error.
func (d *Core) HelperSupportsIPv6ULAContext(ctx context.Context) (bool, error) {
	if h, ok := d.Remote.(interface {
		SupportsIPv6ULAContext(context.Context) (bool, error)
	}); ok {
		return h.SupportsIPv6ULAContext(ctx)
	}
	return false, nil
}

func (d *Core) cur() core.Core {
	c, _ := d.current()
	return c
}

// current is the current core, and whether it is the Helper's.
func (d *Core) current() (core.Core, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.remote && d.Remote != nil {
		return d.Remote, true
	}
	return d.Local, false
}

func (d *Core) Name() string              { return d.cur().Name() }
func (d *Core) Version() string           { return d.Local.Version() }
func (d *Core) Check(config []byte) error { return d.Local.Check(config) }

// CheckRules implements core.RuleChecker when the local core does: both
// cores run the same sing-box, so they name rules alike.
func (d *Core) CheckRules(config []byte) ([]string, error) {
	if rc, ok := d.Local.(core.RuleChecker); ok {
		return rc.CheckRules(config)
	}
	return nil, d.Local.Check(config)
}

// SwitchRetry is how long Start keeps trying a busy address right after a
// switch. Connections the other core closed linger (TIME_WAIT, about 30
// seconds on macOS), and macOS does not let another user bind a port
// root's lingering connections still use, so a port the helper's core
// served (the proxy port, say) can stay busy that long.
var SwitchRetry = 45 * time.Second

// HelperRestartWait is how long a start on the Linker Helper waits for a
// Helper that is not there to come back. While it restarts (into a new
// build after an app update, or launchd starting it again) its socket is
// there with nothing listening, or not there at all, for a few seconds.
var HelperRestartWait = 20 * time.Second

// ErrHelperRestarting begins the error of a start given up on after
// HelperRestartWait.
var ErrHelperRestarting = errors.New("the Linker Helper is restarting; try again in a moment")

// Start runs config on the current core, retrying a busy address for up
// to SwitchRetry right after a switch, and waiting for a restarting
// Helper (see startLoop).
func (d *Core) Start(config []byte) error {
	return d.withHooks(config, func() error {
		return d.startLoop(func(c core.Core) error { return c.Start(config) })
	})
}

// withHooks runs a start of config between the Helper's hooks, when it goes
// to the Helper's core: every way to start it must hand the tailnet over.
func (d *Core) withHooks(config []byte, start func() error) error {
	h := d.helperHooks()
	if h == nil {
		return start()
	}
	h.BeforeHelperStart(d.Remote, config)
	err := start()
	h.AfterHelperStart(d.Remote, config, err)
	return err
}

// StartForwarding implements core.ForwardingStarter on the Helper's core;
// on the local core it starts config and says forwarding is not the
// Helper's to do ("local").
func (d *Core) StartForwarding(config []byte, forward bool) (string, error) {
	if _, ok := d.cur().(core.ForwardingStarter); !ok {
		return "local", d.Start(config)
	}
	fw := "local"
	err := d.withHooks(config, func() error {
		return d.startLoop(func(c core.Core) (err error) {
			if f, ok := c.(core.ForwardingStarter); ok {
				fw, err = f.StartForwarding(config, forward)
				return err
			}
			fw = "local"
			return c.Start(config)
		})
	})
	return fw, err
}

// startLoop runs start on the current core, and again while it fails:
//   - on an address still busy, up to SwitchRetry after a switch;
//   - on the Helper's core, while the Helper refuses the connection or its
//     socket is not there (helperAway), up to HelperRestartWait, with a
//     short backoff. A start right after an app update meets the Helper
//     restarting into the new build. That is safe to repeat: the
//     connection failed, so the Helper never had the request. An answer
//     from the Helper, an error included, is not tried again.
func (d *Core) startLoop(start func(core.Core) error) error {
	c, remote := d.current()
	err := start(c)
	d.mu.Lock()
	busyUntil := d.switched.Add(SwitchRetry)
	d.mu.Unlock()
	var awayUntil time.Time
	wait := 100 * time.Millisecond
	for err != nil {
		switch {
		case busy(err) && time.Now().Before(busyUntil):
			time.Sleep(500 * time.Millisecond)
		case remote && helperAway(err):
			if awayUntil.IsZero() {
				awayUntil = time.Now().Add(HelperRestartWait)
				log.Printf("linkerd: the Linker Helper is not answering (%v); waiting up to %s for it to come back", err, HelperRestartWait)
			}
			if time.Until(awayUntil) < wait {
				return fmt.Errorf("%w (%w)", ErrHelperRestarting, err)
			}
			time.Sleep(wait)
			wait = min(wait*2, time.Second)
		default:
			return err
		}
		c, remote = d.current() // the core in use now, should it have changed
		err = start(c)
	}
	return nil
}

// helperAway reports whether err is a connection to the Helper that could
// not be made because nothing listens on its socket or the socket is not
// there: the Helper is between processes. Its answers are not, nor any
// other network error.
func helperAway(err error) bool {
	var oe *net.OpError
	if !errors.As(err, &oe) || oe.Op != "dial" {
		return false
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, fs.ErrNotExist)
}

func busy(err error) bool {
	s := err.Error()
	return strings.Contains(s, "address already in use") || strings.Contains(s, "Only one usage of each socket address")
}
func (d *Core) Stop() error {
	if h := d.helperHooks(); h != nil {
		h.BeforeHelperStop(d.Remote)
	}
	return d.cur().Stop()
}

// ForceStop is Stop for a core that cannot restore the network first.
func (d *Core) ForceStop() error {
	if h := d.helperHooks(); h != nil {
		h.BeforeHelperStop(d.Remote)
	}
	c := d.cur()
	if fs, ok := c.(core.ForceStopper); ok {
		return fs.ForceStop()
	}
	return c.Stop()
}
func (d *Core) Running() bool                      { return d.cur().Running() }
func (d *Core) Groups() ([]core.GroupState, error) { return d.cur().Groups() }

func (d *Core) RunningContext(ctx context.Context) (bool, error) {
	c := d.cur()
	if q, ok := c.(core.RunningQuerier); ok {
		return q.RunningContext(ctx)
	}
	return c.Running(), nil
}

// StopHelper also works before the new daemon has adopted a core left in
// the helper during an update handoff.
func (d *Core) StopHelper() error {
	if d.Remote == nil {
		return ErrNoHelper
	}
	d.mu.Lock()
	h := d.hooks
	d.mu.Unlock()
	if h != nil {
		h.BeforeHelperStop(d.Remote)
	}
	return d.Remote.Stop()
}

func (d *Core) SuspendHelperDNSReload() error {
	if c, ok := d.Remote.(core.DNSReloadSuspender); ok {
		return c.SuspendDNSReload()
	}
	return errors.New("the previous Linker Helper does not support suspension without restoring DNS")
}

func (d *Core) SuspendDNSReload() error {
	if h := d.helperHooks(); h != nil {
		h.BeforeHelperStop(d.Remote)
	}
	c := d.cur()
	if s, ok := c.(core.DNSReloadSuspender); ok {
		return s.SuspendDNSReload()
	}
	return c.Stop() // local core: it does not own the OS DNS settings
}

// URLTestAlive implements core.URLTestHistory when the core in use does.
func (d *Core) URLTestAlive(tag string) (alive, known bool) {
	if h, ok := d.cur().(core.URLTestHistory); ok {
		return h.URLTestAlive(tag)
	}
	return false, false
}
func (d *Core) Select(group, member string) error { return d.cur().Select(group, member) }

// ProbeGroup implements core.GroupProber when the core in use does.
func (d *Core) ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	if p, ok := d.cur().(core.GroupProber); ok {
		return p.ProbeGroup(ctx, group, dest, dryRun)
	}
	return core.GroupProbe{}, errors.New("this core cannot probe groups")
}

func (d *Core) Test(ctx context.Context, names []string, url string, timeout time.Duration) ([]core.Delay, error) {
	return d.cur().Test(ctx, names, url, timeout)
}

func (d *Core) Totals() (int64, int64, error) {
	if s, ok := d.cur().(core.Stats); ok {
		return s.Totals()
	}
	return 0, 0, core.ErrNotRunning
}

func (d *Core) Connections() ([]core.Connection, error) {
	if s, ok := d.cur().(core.Stats); ok {
		return s.Connections()
	}
	return nil, core.ErrNotRunning
}

// ConnectionCount implements core.ConnCounter for the current core.
func (d *Core) ConnectionCount() (int, error) {
	if cc, ok := d.cur().(core.ConnCounter); ok {
		return cc.ConnectionCount()
	}
	list, err := d.Connections()
	return len(list), err
}

// ClosedConnections implements core.History for the current core. Each
// core numbers its own cursor; one from the other core gets everything the
// current one remembers.
func (d *Core) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	if h, ok := d.cur().(core.History); ok {
		return h.ClosedConnections(since)
	}
	return nil, since, core.ErrNotRunning
}

func (d *Core) CloseConnection(id string) error {
	if s, ok := d.cur().(core.Stats); ok {
		return s.CloseConnection(id)
	}
	return core.ErrNotRunning
}

func (d *Core) Fetch(ctx context.Context, outbound, url string) ([]byte, error) {
	if f, ok := d.cur().(core.Fetcher); ok {
		return f.Fetch(ctx, outbound, url)
	}
	return nil, errors.New("this core cannot fetch")
}

// Probe implements core.Prober on the core in use.
func (d *Core) Probe(ctx context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	if p, ok := d.cur().(core.Prober); ok {
		return p.Probe(ctx, outbound, req)
	}
	return core.ProbeResponse{}, errors.New("this core cannot check services")
}

func (d *Core) Download(ctx context.Context, outbound, url string, max int64) (int64, time.Duration, error) {
	if f, ok := d.cur().(core.Downloader); ok {
		return f.Download(ctx, outbound, url, max)
	}
	return 0, 0, errors.New("this core cannot measure downloads")
}

// QueryDNS implements core.DNSResolver on the core in use.
func (d *Core) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	if r, ok := d.cur().(core.DNSResolver); ok {
		return r.QueryDNS(ctx, name, qtype)
	}
	return nil, errors.New("this core cannot answer DNS queries")
}

// DNSHealth implements core.DNSHealthReporter on the core in use.
func (d *Core) DNSHealth() (core.DNSHealth, error) {
	if r, ok := d.cur().(core.DNSHealthReporter); ok {
		return r.DNSHealth()
	}
	return core.DNSHealth{}, nil
}

// NetworkState remains readable after stopping enhanced mode.
func (d *Core) NetworkState() (json.RawMessage, error) {
	if n, ok := d.Remote.(interface {
		NetworkState() (json.RawMessage, error)
	}); ok {
		return n.NetworkState()
	}
	return nil, errors.New("helper has no network change report")
}

var (
	_ core.Stats          = (*Core)(nil)
	_ core.History        = (*Core)(nil)
	_ core.RuleSetUpdater = (*Core)(nil)
)

// TailnetStatus implements core.Tailnet on the core in use.
func (d *Core) TailnetStatus(ctx context.Context) (core.TailnetStatus, error) {
	if t, ok := d.cur().(core.Tailnet); ok {
		return t.TailnetStatus(ctx)
	}
	return core.TailnetStatus{}, core.ErrTailnetUnsupported
}

// TailnetSetExitNode implements core.Tailnet on the core in use.
func (d *Core) TailnetSetExitNode(ctx context.Context, peer string) error {
	if t, ok := d.cur().(core.Tailnet); ok {
		return t.TailnetSetExitNode(ctx, peer)
	}
	return core.ErrTailnetUnsupported
}

// TailnetLogout implements core.Tailnet on the core in use.
func (d *Core) TailnetLogout(ctx context.Context) error {
	if t, ok := d.cur().(core.Tailnet); ok {
		return t.TailnetLogout(ctx)
	}
	return core.ErrTailnetUnsupported
}

func (d *Core) taildrop() (core.Taildrop, error) {
	if t, ok := d.cur().(core.Taildrop); ok {
		return t, nil
	}
	return nil, core.ErrTailnetUnsupported
}

// TaildropInbox implements core.Taildrop on the core in use.
func (d *Core) TaildropInbox(ctx context.Context) (core.TaildropInbox, error) {
	t, err := d.taildrop()
	if err != nil {
		return core.TaildropInbox{}, err
	}
	return t.TaildropInbox(ctx)
}

// TaildropOpen implements core.Taildrop on the core in use.
func (d *Core) TaildropOpen(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	t, err := d.taildrop()
	if err != nil {
		return nil, 0, err
	}
	return t.TaildropOpen(ctx, name)
}

// TaildropDelete implements core.Taildrop on the core in use.
func (d *Core) TaildropDelete(name string) error {
	t, err := d.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropDelete(name)
}

// TaildropCancel implements core.Taildrop on the core in use.
func (d *Core) TaildropCancel(sender, name string) error {
	t, err := d.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropCancel(sender, name)
}

// TaildropSend implements core.Taildrop on the core in use.
func (d *Core) TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, progress func(int64)) error {
	t, err := d.taildrop()
	if err != nil {
		return err
	}
	return t.TaildropSend(ctx, peer, name, size, r, progress)
}

// SupportsTailnet implements core.TailnetCapability for this build (the
// local core; the Helper runs the same binary).
func (d *Core) SupportsTailnet() bool {
	c, ok := d.Local.(core.TailnetCapability)
	return ok && c.SupportsTailnet()
}

var (
	_ core.Tailnet  = (*Core)(nil)
	_ core.Taildrop = (*Core)(nil)
)

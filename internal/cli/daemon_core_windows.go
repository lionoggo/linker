//go:build windows

package cli

import (
	"context"
	"errors"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/helperrev"
	"github.com/chenhg5/linker/internal/version"
)

// inProcessRemote is the "privileged" core on Windows: it runs in the same
// elevated app process, so TUN needs no Helper service. Ping always answers;
// the version is this Linker's, which is what daemon.helperState compares.
type inProcessRemote struct {
	core.Core
	logs *inProcessLogs
}

// inProcessLogs keeps the core's log lines until dual.Core reads them, as
// the Linker Helper does.
type inProcessLogs struct {
	mu    sync.Mutex
	level string
	ring  *core.LogRing
}

func newInProcessRemote(c core.Core) inProcessRemote {
	r := inProcessRemote{Core: c, logs: &inProcessLogs{level: "info", ring: core.NewLogRing(remote.HelperLogLines, remote.HelperLogBytes)}}
	if lv, ok := c.(core.LogLeveler); ok {
		lv.SetLogLevel("info")
	}
	if ls, ok := c.(core.LogSource); ok {
		ls.SetLogSink(r.logs.ring.Add)
	}
	return r
}

// Every optional interface dual.Core asks the core in use for: one that
// is missing here is missing in enhanced mode on Windows (#315: service
// checks failed at once, "this core cannot check services"). The unnamed
// ones are asked of the Helper by dual.Core and the daemon.
//
// Left out on purpose, because the core runs in the daemon's own process:
//   - core.ForwardingStarter: the daemon turns LAN forwarding on itself
//     when the Helper does not ("local");
//   - SetTailnetState and TailnetState: the core uses the daemon's own
//     tailnet folder, so there is no identity to hand over and no received
//     file to move (internal/daemon/tailnet_helper.go);
//   - ProcessStats: its memory and CPU are already the daemon's;
//   - core.RunningQuerier: Running cannot fail to answer;
//   - the Helper's own logs, restart and network journal, and macOS's lid
//     and sleep control: there is no such Helper on Windows.
var (
	_ core.Stats             = inProcessRemote{}
	_ core.History           = inProcessRemote{}
	_ core.Fetcher           = inProcessRemote{}
	_ core.Downloader        = inProcessRemote{}
	_ core.Prober            = inProcessRemote{}
	_ core.GroupProber       = inProcessRemote{}
	_ core.DNSResolver       = inProcessRemote{}
	_ core.DNSHealthReporter = inProcessRemote{}
	_ core.URLTestHistory    = inProcessRemote{}
	_ core.ConnCounter       = inProcessRemote{}

	_ core.NamedDNSCapability = inProcessRemote{}
	_ core.IPv6ULACapability  = inProcessRemote{}
	_ core.TailnetCapability  = inProcessRemote{}
	_ core.Tailnet            = inProcessRemote{}
	_ core.Taildrop           = inProcessRemote{}
	_ core.DNSReloadSuspender = inProcessRemote{}
	_ core.ForceStopper       = inProcessRemote{}

	_ interface {
		LinkerVersion() string
		HelperRevision() string
		HelperFeatures() []string
		PrivateRuleSets() bool
		SupportsNamedDNSContext(context.Context) (bool, error)
		SupportsIPv6ULAContext(context.Context) (bool, error)
		SupportsTailnetContext(context.Context) (bool, error)
		Logs(ctx context.Context, since int64, level string) ([]core.NumberedLine, int64, string, error)
	} = inProcessRemote{}
)

func (r inProcessRemote) Ping(context.Context) error { return nil }

// LinkerVersion and HelperRevision are this process's: the core runs here,
// so helperState never sees it "outdated".
func (r inProcessRemote) LinkerVersion() string { return version.Version }

func (r inProcessRemote) HelperRevision() string { return helperrev.Revision }

func (r inProcessRemote) HelperFeatures() []string { return core.HelperFeatures }

// PrivateRuleSets is false: the core runs in this process, reads the rule
// set files themselves and loads one that changes by itself, unlike a core in
// the Linker Helper.
func (r inProcessRemote) PrivateRuleSets() bool { return false }

// The optional interfaces the daemon and the app use (traffic, requests,
// exit-IP probes, speed tests) are forwarded to the real core; embedding
// core.Core alone would hide them.
func (r inProcessRemote) Totals() (int64, int64, error) {
	if s, ok := r.Core.(core.Stats); ok {
		return s.Totals()
	}
	return 0, 0, core.ErrNotRunning
}

func (r inProcessRemote) Connections() ([]core.Connection, error) {
	if s, ok := r.Core.(core.Stats); ok {
		return s.Connections()
	}
	return nil, core.ErrNotRunning
}

func (r inProcessRemote) CloseConnection(id string) error {
	if s, ok := r.Core.(core.Stats); ok {
		return s.CloseConnection(id)
	}
	return core.ErrNotRunning
}

func (r inProcessRemote) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	if h, ok := r.Core.(core.History); ok {
		return h.ClosedConnections(since)
	}
	return nil, since, core.ErrNotRunning
}

func (r inProcessRemote) Fetch(ctx context.Context, outbound, url string) ([]byte, error) {
	if f, ok := r.Core.(core.Fetcher); ok {
		return f.Fetch(ctx, outbound, url)
	}
	return nil, core.ErrNotRunning
}

func (r inProcessRemote) Download(ctx context.Context, outbound, url string, max int64) (int64, time.Duration, error) {
	if d, ok := r.Core.(core.Downloader); ok {
		return d.Download(ctx, outbound, url, max)
	}
	return 0, 0, core.ErrNotRunning
}

func (r inProcessRemote) Probe(ctx context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	if p, ok := r.Core.(core.Prober); ok {
		return p.Probe(ctx, outbound, req)
	}
	return core.ProbeResponse{}, errors.New("this core cannot check services")
}

func (r inProcessRemote) ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	if p, ok := r.Core.(core.GroupProber); ok {
		return p.ProbeGroup(ctx, group, dest, dryRun)
	}
	return core.GroupProbe{}, errors.New("this core cannot probe groups")
}

func (r inProcessRemote) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	if d, ok := r.Core.(core.DNSResolver); ok {
		return d.QueryDNS(ctx, name, qtype)
	}
	return nil, errors.New("this core cannot answer DNS queries")
}

func (r inProcessRemote) DNSHealth() (core.DNSHealth, error) {
	if d, ok := r.Core.(core.DNSHealthReporter); ok {
		return d.DNSHealth()
	}
	return core.DNSHealth{}, nil
}

func (r inProcessRemote) URLTestAlive(tag string) (alive, known bool) {
	if h, ok := r.Core.(core.URLTestHistory); ok {
		return h.URLTestAlive(tag)
	}
	return false, false
}

func (r inProcessRemote) ConnectionCount() (int, error) {
	if c, ok := r.Core.(core.ConnCounter); ok {
		return c.ConnectionCount()
	}
	list, err := r.Connections()
	return len(list), err
}

// What this process's core can do: the daemon refuses named DNS,
// ipv6_allow_ula and the tailnet in enhanced mode unless it says so.

func (r inProcessRemote) SupportsNamedDNS() bool {
	c, ok := r.Core.(core.NamedDNSCapability)
	return ok && c.SupportsNamedDNS()
}

func (r inProcessRemote) SupportsIPv6ULA() bool {
	c, ok := r.Core.(core.IPv6ULACapability)
	return ok && c.SupportsIPv6ULA()
}

func (r inProcessRemote) SupportsTailnet() bool {
	c, ok := r.Core.(core.TailnetCapability)
	return ok && c.SupportsTailnet()
}

func (r inProcessRemote) SupportsNamedDNSContext(context.Context) (bool, error) {
	return r.SupportsNamedDNS(), nil
}

func (r inProcessRemote) SupportsIPv6ULAContext(context.Context) (bool, error) {
	return r.SupportsIPv6ULA(), nil
}

func (r inProcessRemote) SupportsTailnetContext(context.Context) (bool, error) {
	return r.SupportsTailnet(), nil
}

// SuspendDNSReload closes the core's listeners. Nothing else is held here:
// Windows' DNS settings are the tunnel interface's, which goes with it.
func (r inProcessRemote) SuspendDNSReload() error {
	if s, ok := r.Core.(core.DNSReloadSuspender); ok {
		return s.SuspendDNSReload()
	}
	return r.Core.Stop()
}

func (r inProcessRemote) ForceStop() error {
	if s, ok := r.Core.(core.ForceStopper); ok {
		return s.ForceStop()
	}
	return r.Core.Stop()
}

// Logs are the core's lines after since, at level and above, which is also
// the least the core and the ring keep from now on.
func (r inProcessRemote) Logs(_ context.Context, since int64, level string) ([]core.NumberedLine, int64, string, error) {
	l := r.logs
	if l == nil {
		return nil, 0, "", errors.New("this core has no log")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if level != l.level && slices.Contains(core.LogLevels, level) {
		l.level = level
		l.ring.SetLevel(level)
		if lv, ok := r.Core.(core.LogLeveler); ok {
			lv.SetLogLevel(level)
		}
	}
	lines, next := l.ring.Since(since, level)
	return lines, next, l.ring.Boot, nil
}

func (r inProcessRemote) TailnetStatus(ctx context.Context) (core.TailnetStatus, error) {
	if t, ok := r.Core.(core.Tailnet); ok {
		return t.TailnetStatus(ctx)
	}
	return core.TailnetStatus{}, core.ErrTailnetUnsupported
}

func (r inProcessRemote) TailnetSetExitNode(ctx context.Context, peer string) error {
	if t, ok := r.Core.(core.Tailnet); ok {
		return t.TailnetSetExitNode(ctx, peer)
	}
	return core.ErrTailnetUnsupported
}

func (r inProcessRemote) TailnetLogout(ctx context.Context) error {
	if t, ok := r.Core.(core.Tailnet); ok {
		return t.TailnetLogout(ctx)
	}
	return core.ErrTailnetUnsupported
}

func (r inProcessRemote) TaildropInbox(ctx context.Context) (core.TaildropInbox, error) {
	if t, ok := r.Core.(core.Taildrop); ok {
		return t.TaildropInbox(ctx)
	}
	return core.TaildropInbox{}, core.ErrTailnetUnsupported
}

func (r inProcessRemote) TaildropOpen(ctx context.Context, name string) (io.ReadCloser, int64, error) {
	if t, ok := r.Core.(core.Taildrop); ok {
		return t.TaildropOpen(ctx, name)
	}
	return nil, 0, core.ErrTailnetUnsupported
}

func (r inProcessRemote) TaildropDelete(name string) error {
	if t, ok := r.Core.(core.Taildrop); ok {
		return t.TaildropDelete(name)
	}
	return core.ErrTailnetUnsupported
}

func (r inProcessRemote) TaildropCancel(sender, name string) error {
	if t, ok := r.Core.(core.Taildrop); ok {
		return t.TaildropCancel(sender, name)
	}
	return core.ErrTailnetUnsupported
}

func (r inProcessRemote) TaildropSend(ctx context.Context, peer, name string, size int64, body io.Reader, progress func(int64)) error {
	if t, ok := r.Core.(core.Taildrop); ok {
		return t.TaildropSend(ctx, peer, name, size, body, progress)
	}
	return core.ErrTailnetUnsupported
}

// platformRemoteFor is separated from the token check so tests can cover
// both sides of it.
func platformRemoteFor(elevated bool) dual.Remote {
	if !elevated || NewCore == nil {
		return nil
	}
	return newInProcessRemote(NewCore())
}

// platformRemote: only an elevated process can create the TUN interface; an
// ordinary launch reports the helper as missing, which makes the app ask for
// a restart as administrator instead of prompting at login.
func platformRemote(_ core.Core, _ string) dual.Remote {
	return platformRemoteFor(elevation.IsElevated())
}

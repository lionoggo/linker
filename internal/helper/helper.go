// Package helper is the Linker Helper: a small service that runs the proxy
// core with administrator rights, which enhanced mode needs to create its
// virtual network interface. The user's Linker drives it over a local transport
// (see internal/core/remote).
//
// The helper runs as root, so it trusts nothing it is sent:
//   - only the user who installed it (and root) may connect: the socket is
//     theirs alone, and each connection's peer is checked by the kernel;
//   - every config is filtered before the core sees it: no log files, the
//     cache file in the helper's own directory, the controller on loopback
//     only, and any file the config names (rule sets, certificates, keys)
//     must lie inside the owner's home folder, so the helper cannot be used
//     to read or write other files as root.
//   - new contents for a running rule set come as bytes, never as a path: they
//     replace the helper's own copy of that file, within the same size limits.
package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/lanforward"
	"github.com/chenhg5/linker/internal/power"
)

var errNotUnix = errors.New("not a Unix socket connection")

// Label names the helper's service; the preview app uses its own.
const (
	Label        = "dev.linker.helper"
	PreviewLabel = "dev.linker.helper.preview"
)

// Options configure Serve.
type Options struct {
	// Socket is the local endpoint: a Unix socket or Windows named pipe.
	Socket string
	// OwnerUID is the only Unix user (besides root) allowed to connect.
	OwnerUID int
	// OwnerSID is required by the Windows pipe transport. UID is never an
	// identity on Windows; an empty SID must not permit a connection.
	OwnerSID string
	// OwnerHome is the owner's home folder: files a config names must be in it.
	OwnerHome string
	// Dir is the helper's own folder (cache file).
	Dir string
	// Core runs the configs.
	Core core.Core
	// Resolver is this process's own name resolver, pinned while a config
	// with the built-in tailnet and a TUN interface runs (see selfdns.go).
	// Production passes net.DefaultResolver; nil leaves it alone.
	Resolver *net.Resolver
	// Managed: the Helper the app registered with SMAppService (macOS):
	// the owner may restart it (POST /restart, at most once a minute), and
	// launchd starts the build now in the app bundle.
	Managed bool
	// flush is overridden by isolated tests so they never flush the host DNS cache.
	flush func()
	// beforeConfig can disable privileged config handling during a staged
	// platform rollout. It runs before Sanitize touches any referenced path.
	beforeConfig func([]byte) error
	// requireConfigAuth is set for production Windows even while its total
	// activation gate remains closed. No missing state/identity fallback.
	requireConfigAuth bool
	authorizeConfig   func(context.Context, []byte) error
	ready             func()
}

// Serve runs the helper until ctx ends; it stops the core on the way out.
func Serve(ctx context.Context, o Options) error {
	if o.Socket == "" || o.Dir == "" || o.OwnerHome == "" || o.Core == nil {
		return errors.New("helper: socket, dir, owner home and core are required")
	}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}
	ln, cleanup, err := listenOwned(o)
	if err != nil {
		return err
	}
	defer cleanup()
	defer ln.Close()
	// Private copies of a config's files, left by a helper that was killed.
	if err := removeLeftInputs(o.Dir); err != nil {
		log.Printf("linker helper: removing leftover inputs: %v", err)
	}
	// Routing rules left by a helper that was killed (Linux; the interface
	// and its routes went with it, its policy rules did not).
	if err := cleanupRoutes(o.Dir); err != nil {
		log.Printf("linker helper: removing leftover routing rules: %v", err)
	}
	// DNS settings left pointing at the interface by a helper that did not
	// stop cleanly (a crash, a power cut) go back to what they were.
	if err := restoreDNS(o.Dir); err != nil {
		log.Printf("linker helper: pending DNS recovery: %v", err)
	}
	if err := finishNetwork(o.Dir); err != nil {
		log.Printf("linker helper: network recovery audit: %v", err)
	}
	// IP forwarding left on for the desktop gateway by a helper that did
	// not stop cleanly goes back off.
	if err := restoreForwarding(o.Dir); err != nil {
		log.Printf("linker helper: pending forwarding recovery: %v", err)
	}
	sleep := power.NewLidManager(o.Dir, power.SystemSleep{})
	if err := sleep.Restore(); err != nil {
		logSleepRecovery(err)
	}
	if warning := sleep.State().Detail; warning != "" {
		log.Printf("linker helper: %s", warning)
	}
	own := newOwnDNS()
	// Only this process's own lookups: sing-box never uses
	// net.DefaultResolver, and the pin is cleared when the config stops.
	pinResolver(o.Resolver, own)
	fc := &filtered{sleep: sleep, own: own, Core: o.Core, home: o.OwnerHome, dir: o.Dir, ownerUID: o.OwnerUID, flush: o.flush, beforeConfig: o.beforeConfig, requireConfigAuth: o.requireConfigAuth, authorizeConfig: o.authorizeConfig}
	serveCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	mux := http.NewServeMux()
	// The ends of the Helper's own logs, root's on the disk (linker helper
	// log, diagnostics reports).
	mux.Handle("POST /helper-logs", helperLogsHandler(o.Dir))
	if o.Managed {
		mux.Handle("POST /restart", restartHandler(&restartGate{dir: o.Dir, now: time.Now}, func() {
			log.Printf("linker helper: restarting, as the owner asked (a new build)")
			cancel()
		}))
	}
	mux.HandleFunc("POST /gateway-sleep", fc.gatewaySleep)
	mux.Handle("/", remote.Handler(fc))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second, ConnContext: func(ctx context.Context, c net.Conn) context.Context {
		return sleepOwnerContext(configConnContext(ctx, c), c, o.OwnerUID)
	}}
	go func() {
		<-serveCtx.Done()
		_ = srv.Close()
	}()
	log.Printf("linker helper: serving local endpoint %s", o.Socket)
	if o.ready != nil {
		o.ready()
	}
	err = srv.Serve(ln)
	if stopErr := fc.Stop(); stopErr != nil {
		log.Printf("linker helper: shutdown recovery: %v", stopErr)
		if fc.Running() {
			// Stop kept the core for the system's DNS, but it ends with
			// this process: finish the rest (forwarding, keep-awake). The
			// DNS record stays for the next Helper to retry.
			if stopErr := fc.ForceStop(); stopErr != nil {
				log.Printf("linker helper: forced shutdown: %v", stopErr)
			}
		}
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// filtered checks every config before the core sees it.
type filtered struct {
	core.Core
	home, dir         string
	ownerUID          int
	inputs            []func() error
	sleep             *power.LidManager
	gatewayActive     bool
	mu                sync.Mutex
	flush             func()
	beforeConfig      func([]byte) error
	requireConfigAuth bool
	authorizeConfig   func(context.Context, []byte) error
	// prepare is a request-aware seam for future platform input authorization.
	// The current default keeps platform preparation, including Windows denial.
	prepare func(context.Context, []byte) (preparedConfig, error)
	// Track an installed enhanced-mode DNS takeover, including one held
	// with no running core after a failed named DNS reload.
	tunDNSActive, namedTUNDNSHeld bool
	// tailnet is the folder name of the tailnet the running core runs
	// ("" for none): its identity is in use, not replaced.
	tailnet string
	// own pins this process's own name lookups while a config with the
	// tailnet and a TUN interface runs (selfdns.go); nil in tests.
	own *ownDNS
	// dnsRestore is an isolated test seam; production uses the DNS journal.
	dnsRestore func() error
	// sets are the running core's rule-set copies by tag, which
	// UpdateRuleSet replaces, and inputBytes the size of all its copies.
	sets       map[string]*ruleSetCopy
	inputBytes int64
	// receiving bounds the updates that hold a file not yet in place.
	receiving chan struct{}
	// flushTimer flushes the DNS cache after a batch of updates.
	flushTimer *time.Timer
}

func (f *filtered) SupportsNamedDNS() bool {
	c, ok := f.Core.(core.NamedDNSCapability)
	return ok && c.SupportsNamedDNS()
}

// SupportsIPv6ULA passes the core's public-IPv6 DNS filter capability on to
// the daemon (remote.Handler serves it at /info).
func (f *filtered) SupportsIPv6ULA() bool {
	c, ok := f.Core.(core.IPv6ULACapability)
	return ok && c.SupportsIPv6ULA()
}

var _ core.IPv6ULACapability = (*filtered)(nil)

// SetLogSink passes the core's log lines on at /logs, when it has any.
func (f *filtered) SetLogSink(fn func(core.LogLine)) {
	if ls, ok := f.Core.(core.LogSource); ok {
		ls.SetLogSink(fn)
	}
}

// SetLogLevel passes the least wanted level on, when the core can skip
// the lines below it.
func (f *filtered) SetLogLevel(level string) {
	if lv, ok := f.Core.(core.LogLeveler); ok {
		lv.SetLogLevel(level)
	}
}

func (f *filtered) flushCache() {
	if f.flush != nil {
		f.flush()
	} else {
		flushDNS()
	}
}

// restoreTUNDNS clears ownership as soon as DNS recovery succeeds, even
// if an unrelated input or route-journal cleanup fails.
func (f *filtered) restoreTUNDNS() error {
	var err error
	if f.dnsRestore != nil {
		err = f.dnsRestore()
	} else {
		err = restoreDNS(f.dir)
	}
	if err == nil {
		f.tunDNSActive, f.namedTUNDNSHeld = false, false
	}
	return err
}

func (f *filtered) Check(config []byte) error { return f.CheckContext(context.Background(), config) }
func (f *filtered) CheckContext(ctx context.Context, config []byte) error {
	ctx, release, err := leaseConfigContext(ctx, f.requireConfigAuth)
	if err != nil {
		return err
	}
	defer release()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.beforeConfig != nil {
		if err := f.beforeConfig(config); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.authorizeConfig != nil {
		if err := f.authorizeConfig(ctx, config); err != nil {
			return err
		}
	}
	p, err := f.prepareRequest(ctx, config)
	if err != nil {
		return err
	}
	defer p.close()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.Core.Check(p.data); err != nil {
		return err
	}
	return ctx.Err()
}

func (f *filtered) Start(config []byte) error { return f.StartContext(context.Background(), config) }
func (f *filtered) StartContext(ctx context.Context, config []byte) error {
	_, err := f.StartForwardingContext(ctx, config, false)
	return err
}

// StartForwarding implements core.ForwardingStarter.
func (f *filtered) StartForwarding(config []byte, forward bool) (string, error) {
	return f.StartForwardingContext(context.Background(), config, forward)
}

// StartForwardingContext starts config like StartContext and then, for the
// desktop gateway, turns IP forwarding on (forward, and the config has a
// TUN) or puts it back. Forwarding is the only network change this makes
// beyond DNS: one system switch, from a fixed list (lanforward.Keys),
// journaled and put back on Stop, on a failed start and when the Helper
// starts. A failure to turn it on leaves the core running and says why.
func (f *filtered) StartForwardingContext(ctx context.Context, config []byte, forward bool) (string, error) {
	return f.startForwarding(ctx, config, nil, forward)
}

// StartWithTailnetState is StartForwardingContext with the tailnet's
// identity handed over (tailnet.go): written once config passed every check.
func (f *filtered) StartWithTailnetState(ctx context.Context, config []byte, st core.TailnetState, forward bool) (string, error) {
	return f.startForwarding(ctx, config, &st, forward)
}

func (f *filtered) startForwarding(ctx context.Context, config []byte, st *core.TailnetState, forward bool) (string, error) {
	var forwarding string
	err := f.start(ctx, config, st, func(b []byte) {
		switch {
		case !forward:
			if err := restoreForwarding(f.dir); err != nil {
				log.Printf("linker helper: forwarding recovery: %v", err)
			}
		case !hasTUN(b):
			_ = restoreForwarding(f.dir)
			forwarding = "the configuration has no TUN interface"
		default:
			if err := enableForwarding(f.dir); err != nil {
				forwarding = err.Error()
			} else {
				forwarding = core.ForwardingOn
				f.gatewayActive = true
			}
		}
	})
	return forwarding, err
}

func (f *filtered) start(ctx context.Context, config []byte, st *core.TailnetState, after func([]byte)) error {
	ctx, release, err := leaseConfigContext(ctx, f.requireConfigAuth)
	if err != nil {
		return err
	}
	defer release()
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.beforeConfig != nil {
		if err := f.beforeConfig(config); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.authorizeConfig != nil {
		if err := f.authorizeConfig(ctx, config); err != nil {
			return err
		}
	}
	p, err := f.prepareRequest(ctx, config)
	if err != nil {
		return err
	}
	defer p.close()
	b := p.data
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.Core.Check(b); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if st != nil {
		if err := f.importTailnetLocked(*st); err != nil {
			return err
		}
	}
	f.sleepError(f.releaseGatewaySleep())
	addr := tunDNS(b)
	if f.tunDNSActive && hasNamedDNSTransport(b) {
		f.namedTUNDNSHeld = true
	}
	if addr != "" {
		if err := beginNetwork(f.dir); err != nil {
			return err
		}
		if err := prepareDNSAt(f.dir, addr); err != nil {
			if !f.Core.Running() && !f.namedTUNDNSHeld {
				_ = finishNetwork(f.dir)
			}
			return err
		}
	}
	// Before the core starts: the tailnet endpoint dials its relay as
	// soon as it has a netmap, and that dial resolves the relay's name
	// through this process's resolver.
	prevOwn := f.pinOwn(b)
	if err := f.Core.Start(b); err != nil {
		if f.Core.Running() {
			f.unpinOwn(prevOwn)
			return err
		} // a failed validation may leave the previous core intact
		f.unpinOwn("")
		inputsErr := f.releaseInputs()
		if f.namedTUNDNSHeld {
			f.flushCache()
			return errors.Join(err, inputsErr, restoreForwarding(f.dir), errors.New("the previous DNS takeover is kept until Linker restarts or is explicitly stopped"))
		}
		recoveryErr := f.restoreTUNDNS()
		journalErr := finishNetwork(f.dir)
		f.flushCache()
		return errors.Join(err, inputsErr, recoveryErr, journalErr, restoreForwarding(f.dir))
	}
	f.tailnet = tailnetOf(b)
	// Start replaced the previous core: retain only its successor's inputs.
	if err := f.releaseInputs(); err != nil {
		log.Printf("linker helper: input cleanup: %v", err)
	}
	f.sets, f.inputBytes = p.sets, p.total
	if p.release != nil {
		f.inputs = append(f.inputs, p.release)
		p.release = nil
	}
	if addr != "" {
		if err := pointDNSAt(f.dir, addr); err != nil {
			stopErr := f.Core.Stop()
			var inputsErr error
			if !f.Core.Running() {
				inputsErr = f.releaseInputs()
			}
			if f.namedTUNDNSHeld {
				f.flushCache()
				return errors.Join(err, stopErr, inputsErr, restoreForwarding(f.dir), errors.New("the previous DNS takeover is kept until Linker restarts or is explicitly stopped"))
			}
			restoreErr := f.restoreTUNDNS()
			f.flushCache()
			return errors.Join(err, stopErr, inputsErr, restoreErr, finishNetwork(f.dir), restoreForwarding(f.dir))
		}
		f.tunDNSActive, f.namedTUNDNSHeld = true, hasNamedDNSTransport(b)
	} else {
		if err := errors.Join(f.restoreTUNDNS(), finishNetwork(f.dir)); err != nil {
			f.flushCache()
			return err
		} // normal mode
	}
	if addr != "" {
		if err := activeNetwork(f.dir); err != nil {
			log.Printf("linker helper: active network audit: %v", err)
		}
	}
	// Answers the system cached before (on a censored network, poisoned
	// ones) would keep apps from asking the interface: start afresh.
	f.flushCache()
	after(b)
	return nil
}

func (f *filtered) Stop() error { return f.stop(false) }

// ForceStop stops the core even when DNS recovery fails: the person chose
// to quit anyway, or the session ends. The DNS journal is kept, so the next
// start or stop retries the recovery.
func (f *filtered) ForceStop() error { return f.stop(true) }

func (f *filtered) stop(force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Keep the DNS provider alive if restoring system settings fails.
	// Successful recovery removes dependence on this core before it closes.
	// The gateway's forwarding and keep-awake stay with a core that stays.
	restoreErr := f.restoreTUNDNS()
	if restoreErr != nil && !force {
		return restoreErr
	}
	f.sleepError(f.releaseGatewaySleep())
	err := errors.Join(restoreErr, f.Core.Stop())
	if !f.Core.Running() {
		f.tailnet = ""
		f.unpinOwn("")
		err = errors.Join(err, f.releaseInputs())
	}
	err = errors.Join(err, finishNetwork(f.dir), restoreForwarding(f.dir))
	f.flushCache()
	return err
}

// SuspendDNSReload drains a rejected predecessor without repointing the
// OS resolver. A later successful start or explicit Stop owns recovery.
func (f *filtered) SuspendDNSReload() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.namedTUNDNSHeld = f.namedTUNDNSHeld || f.tunDNSActive
	f.sleepError(f.releaseGatewaySleep())
	err := errors.Join(f.Core.Stop(), restoreForwarding(f.dir))
	if !f.Core.Running() {
		f.tailnet = ""
		f.unpinOwn("")
		err = errors.Join(err, f.releaseInputs())
	}
	if f.namedTUNDNSHeld {
		f.flushCache()
	}
	return err
}

func hasNamedDNSTransport(config []byte) bool {
	var cfg struct {
		DNS struct {
			Servers []struct {
				Tag string `json:"tag"`
			} `json:"servers"`
		} `json:"dns"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return false
	}
	for _, server := range cfg.DNS.Servers {
		if strings.HasPrefix(server.Tag, core.TagDNSResolver) {
			return true
		}
	}
	return false
}

// releaseInputs removes the private copies of a core that is gone; nothing
// updates them, or flushes DNS for them, any more. Failed removals remain
// queued for a later Stop/reload rather than orphaned.
func (f *filtered) releaseInputs() error {
	f.sets, f.inputBytes = nil, 0
	f.cancelFlushLocked()
	var pending []func() error
	var result error
	for _, release := range f.inputs {
		if err := release(); err != nil {
			pending = append(pending, release)
			result = errors.Join(result, err)
		}
	}
	f.inputs = pending
	return result
}

func (f *filtered) prepareRequest(ctx context.Context, config []byte) (preparedConfig, error) {
	if err := ctx.Err(); err != nil {
		return preparedConfig{}, err
	}
	if f.prepare != nil {
		return f.prepare(ctx, config)
	}
	return prepareConfig(config, f.home, f.dir, f.ownerUID)
}

// forwardingSystem is the forwarding switch the Helper changes (tests
// replace it).
var forwardingSystem lanforward.Backend = lanforward.System{}

// enableForwarding turns IP forwarding on for the desktop gateway, on the
// fixed switches of this system (no name comes from the request).
func enableForwarding(dir string) error {
	keys, err := lanforward.Keys("", "")
	if err != nil {
		return err
	}
	return lanforward.Enable(dir, forwardingSystem, keys)
}

// restoreForwarding puts back what enableForwarding turned on.
func restoreForwarding(dir string) error { return lanforward.Restore(dir, forwardingSystem) }

// hasTUN reports whether config has a TUN inbound (enhanced mode).
func hasTUN(config []byte) bool {
	var cfg struct {
		Inbounds []struct {
			Type string `json:"type"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return false
	}
	for _, in := range cfg.Inbounds {
		if in.Type == "tun" {
			return true
		}
	}
	return false
}

// tunDNS is where the system's DNS should point while config runs: the
// loopback DNS listener of an enhanced-mode config (core.TagDNSIn), or ""
// when the config has none.
func tunDNS(config []byte) string {
	var cfg struct {
		Inbounds []struct {
			Type   string `json:"type"`
			Tag    string `json:"tag"`
			Listen string `json:"listen"`
			Port   int    `json:"listen_port"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return ""
	}
	hasTUN := false
	for _, in := range cfg.Inbounds {
		hasTUN = hasTUN || in.Type == "tun"
	}
	for _, in := range cfg.Inbounds {
		if !hasTUN || in.Tag != "dns-in" || in.Port != 53 {
			continue
		}
		if a, err := netip.ParseAddr(in.Listen); err == nil && a.IsLoopback() && a.Is4() {
			return a.String()
		}
	}
	return ""
}

// The wrapped core's optional interfaces, passed through.
func (f *filtered) Totals() (int64, int64, error) {
	if s, ok := f.Core.(core.Stats); ok {
		return s.Totals()
	}
	return 0, 0, errors.New("core has no stats")
}

func (f *filtered) Connections() ([]core.Connection, error) {
	if s, ok := f.Core.(core.Stats); ok {
		return s.Connections()
	}
	return nil, errors.New("core has no stats")
}

func (f *filtered) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	if h, ok := f.Core.(core.History); ok {
		return h.ClosedConnections(since)
	}
	return nil, since, errors.New("core keeps no connection history")
}

func (f *filtered) CloseConnection(id string) error {
	if s, ok := f.Core.(core.Stats); ok {
		return s.CloseConnection(id)
	}
	return errors.New("core has no stats")
}

func (f *filtered) Fetch(ctx context.Context, outbound, url string) ([]byte, error) {
	if x, ok := f.Core.(core.Fetcher); ok {
		return x.Fetch(ctx, outbound, url)
	}
	return nil, errors.New("core cannot fetch")
}

func (f *filtered) Download(ctx context.Context, outbound, url string, max int64) (int64, time.Duration, error) {
	if x, ok := f.Core.(core.Downloader); ok {
		return x.Download(ctx, outbound, url, max)
	}
	return 0, 0, errors.New("core cannot measure downloads")
}

// Probe passes a service check on (#315: without it, every check made
// while the core ran in the Helper failed at once).
func (f *filtered) Probe(ctx context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	if p, ok := f.Core.(core.Prober); ok {
		return p.Probe(ctx, outbound, req)
	}
	return core.ProbeResponse{}, errors.New("core cannot check services")
}

func (f *filtered) ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	if p, ok := f.Core.(core.GroupProber); ok {
		return p.ProbeGroup(ctx, group, dest, dryRun)
	}
	return core.GroupProbe{}, errors.New("core cannot probe groups")
}

func (f *filtered) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	if d, ok := f.Core.(core.DNSResolver); ok {
		return d.QueryDNS(ctx, name, qtype)
	}
	return nil, errors.New("core cannot answer DNS queries")
}

func (f *filtered) DNSHealth() (core.DNSHealth, error) {
	if d, ok := f.Core.(core.DNSHealthReporter); ok {
		return d.DNSHealth()
	}
	return core.DNSHealth{}, nil
}

// What remote.Handler serves when its core has it: the Helper's wrapper
// passes each on (TestFilteredPassesOptionalInterfaces).
var (
	_ core.Prober            = (*filtered)(nil)
	_ core.GroupProber       = (*filtered)(nil)
	_ core.Fetcher           = (*filtered)(nil)
	_ core.Downloader        = (*filtered)(nil)
	_ core.Stats             = (*filtered)(nil)
	_ core.History           = (*filtered)(nil)
	_ core.DNSResolver       = (*filtered)(nil)
	_ core.DNSHealthReporter = (*filtered)(nil)
	_ core.RuleSetUpdater    = (*filtered)(nil)
	_ core.LogSource         = (*filtered)(nil)
	_ core.LogLeveler        = (*filtered)(nil)
)

// Sanitize filters config fields and validates referenced inputs. The running
// helper additionally snapshots those inputs with prepareConfig so the core
// never reopens a caller-controlled source path after validation.
func Sanitize(config []byte, home, dir string) ([]byte, error) {
	return sanitizeConfig(config, dir, -1, func(p string) (string, error) {
		return validateInputPath(p, home)
	})
}

func sanitizeConfig(config []byte, dir string, owner int, input func(string) (string, error)) ([]byte, error) {
	return sanitizeConfigSets(config, dir, owner, input, func(_, _, path string) (string, error) { return input(path) })
}

// sanitizeConfigSets is sanitizeConfig with a callback of its own for the
// file of a local rule set with one tag.
func sanitizeConfigSets(config []byte, dir string, owner int, input func(string) (string, error), ruleSet func(tag, format, path string) (string, error)) ([]byte, error) {
	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := validateHelperConfig(cfg); err != nil {
		return nil, err
	}
	paths := func(value any) (any, error) {
		switch v := value.(type) {
		case string:
			return input(v)
		case []any:
			out := make([]any, len(v))
			for i, item := range v {
				path, ok := item.(string)
				if !ok {
					return nil, errors.New("file path array must contain only strings")
				}
				p, err := input(path)
				if err != nil {
					return nil, err
				}
				out[i] = p
			}
			return out, nil
		default:
			return nil, errors.New("file path must be a string or an array of strings")
		}
	}

	// Logs go to the helper's standard output, never to a file.
	if l, ok := cfg["log"].(map[string]any); ok {
		delete(l, "output")
	}
	exp, _ := cfg["experimental"].(map[string]any)
	if exp == nil {
		exp = map[string]any{}
		cfg["experimental"] = exp
	}
	cf := map[string]any{"enabled": true, "path": filepath.Join(dir, "cache.db")}
	if old, ok := exp["cache_file"].(map[string]any); ok && old["store_fakeip"] == true {
		cf["store_fakeip"] = true // fake-IP mappings survive reloads
	}
	exp["cache_file"] = cf
	if api, ok := exp["clash_api"].(map[string]any); ok {
		for _, k := range []string{"external_ui", "external_ui_download_url", "external_ui_download_detour"} {
			delete(api, k)
		}
		if addr, _ := api["external_controller"].(string); addr != "" {
			host, _, err := net.SplitHostPort(addr)
			if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
				return nil, fmt.Errorf("controller %q: the Linker Helper only listens on loopback", addr)
			}
		}
	}
	for k := range exp {
		if k != "cache_file" && k != "clash_api" {
			delete(exp, k) // e.g. v2ray_api: nothing Linker uses
		}
	}
	// The embedded tailnet keeps its identity and received files in the
	// helper's own folder, per owner: never in a folder the client names.
	if err := forceTailnetDirs(cfg, dir, owner); err != nil {
		return nil, err
	}
	// Enhanced mode on Linux: this helper's own routing table and rule
	// priorities, so after a crash it can remove exactly what it added
	// (see cleanupRoutes) without touching other programs' rules.
	table, rule := routeRange(dir)
	ins, _ := cfg["inbounds"].([]any)
	for _, in := range ins {
		if m, ok := in.(map[string]any); ok && m["type"] == "tun" {
			m["iproute2_table_index"], m["iproute2_rule_index"] = table, rule
		}
		// A direct inbound (DNS for enhanced mode, and for LAN devices of
		// the desktop gateway) listens only on this computer or on a
		// private LAN address: never on every address or a public one.
		if m, ok := in.(map[string]any); ok && m["type"] == "direct" {
			listen, _ := m["listen"].(string)
			a, err := netip.ParseAddr(listen)
			if err != nil || a.IsUnspecified() || !lanforward.Private(a) {
				return nil, fmt.Errorf("direct inbound %q: the Linker Helper listens only on loopback or a private LAN address", listen)
			}
		}
	}
	if route, ok := cfg["route"].(map[string]any); ok {
		sets, _ := route["rule_set"].([]any)
		for _, s := range sets {
			if m, ok := s.(map[string]any); ok && m["type"] == "local" {
				if value, ok := m["path"]; ok {
					p, ok := value.(string)
					if !ok {
						return nil, errors.New("local rule-set path must be a string")
					}
					var path string
					var err error
					if tag := ruleSetTag(m["tag"]); tag != "" && p != "" {
						format, _ := m["format"].(string)
						path, err = ruleSet(tag, format, p)
					} else {
						path, err = input(p)
					}
					if err != nil {
						return nil, err
					}
					m["path"] = path
				}
			}
		}
	}
	// Any other file the config names (certificates, keys, ...): *_path keys.
	var walk func(v any) error
	walk = func(v any) error {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "headers" {
					continue
				} // HTTP data, not core options.
				// process_path and process_path_regex match an app's path in
				// route rules; nothing is read from them.
				if strings.HasSuffix(k, "_path") && k != "process_path" {
					p, err := paths(val)
					if err != nil {
						return err
					}
					x[k] = p
				}
				if err := walk(val); err != nil {
					return err
				}
			}
		case []any:
			for _, e := range x {
				if err := walk(e); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(cfg); err != nil {
		return nil, err
	}
	// This process's own name lookups (the tailnet endpoint's relay dials)
	// take the direct resolver, like the endpoint's control-plane lookups.
	injectOwnDNSRule(cfg, ownPaths())
	return json.Marshal(cfg)
}

// ruleSetTag is the tag of a rule set in a config, which may also list it;
// "" when it is not just one.
func ruleSetTag(v any) string {
	if list, ok := v.([]any); ok && len(list) == 1 {
		v = list[0]
	}
	tag, _ := v.(string)
	return tag
}

// routeRange is the routing table and first rule priority a helper keeping
// its state in dir gives enhanced mode on Linux. They differ per helper (the
// official and preview helpers can be installed together) and stay clear of
// sing-box's defaults (table 2022, rules from 9000) used by other programs.
func routeRange(dir string) (table, rule int) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(filepath.Clean(dir)))
	n := int(h.Sum32() % 200)
	return 24000 + n, 20000 + n*ruleSpan
}

// ruleSpan is how many rule priorities enhanced mode may use from its first.
const ruleSpan = 20

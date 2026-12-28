// Package remote runs a core in another process and drives it over a local
// socket. Enhanced mode needs the core to run with administrator rights
// (creating a virtual network interface does), so the Linker Helper runs it
// and the user's Linker talks to it through a Client, which implements
// every core interface the daemon uses.
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helperrev"
	"github.com/chenhg5/linker/internal/power"
	"github.com/chenhg5/linker/internal/procstat"
	"github.com/chenhg5/linker/internal/version"
)

// Wire types, shared by Client and Handler.
type (
	startReq struct {
		Config []byte
		// Tailnet is the tailnet's identity, handed to a Helper whose core
		// does not run it yet (core.TailnetState). Never logged.
		Tailnet *core.TailnetState `json:",omitempty"`
		// LANForwarding asks the Helper to turn IP forwarding on while the
		// core runs (desktop gateway); older Helpers ignore it.
		LANForwarding bool `json:"lan_forwarding,omitempty"`
	}
	// startResp answers /start: Forwarding is core.ForwardingOn, or why
	// forwarding is not on, when it was asked for.
	startResp struct {
		Forwarding string `json:"forwarding,omitempty"`
	}
	selectReq struct{ Group, Member string }
	// stopReq is the optional /stop body; a Helper that predates Force
	// ignores it and stops the usual way.
	stopReq struct{ Force bool }
	testReq struct {
		Names     []string
		URL       string
		TimeoutMS int64
		// User: a test the user asked for (core.UserTest). An older
		// helper ignores it and only records the results.
		User bool `json:",omitempty"`
	}
	groupProbeReq struct {
		Group, Dest string
		DryRun      bool
	}
	closeReq   struct{ ID string }
	dnsReq     struct{ Name, Type string }
	closedReq  struct{ Since uint64 }
	closedResp struct {
		Conns []core.Connection
		Next  uint64
	}
	fetchReq struct {
		Outbound, URL string
		Max           int64
	}
	probeReq struct {
		Outbound string
		Req      core.ProbeRequest
	}
	totalsResp   struct{ Up, Down int64 }
	countResp    struct{ Connections int }
	downloadResp struct {
		N      int64
		TookNS int64
	}
	// infoReq asks /info for more than the basics: Process, the helper's
	// own measurement, which costs a little and only the performance
	// figures want. Earlier helpers ignore it.
	infoReq  struct{ Process bool }
	infoResp struct {
		Name, Version string
		Boot          string         `json:",omitempty"`
		Sleep         power.LidState `json:"sleep,omitempty"`
		Running       bool
		// Protocol is independent of the application's release version.
		Protocol int `json:",omitempty"`
		// Linker is the helper's release version, for diagnostics only.
		Linker   string
		NamedDNS bool `json:",omitempty"`
		// Tailscale: the helper runs the embedded tailnet (state hand-over,
		// Taildrop over this socket).
		Tailscale bool `json:",omitempty"`
		// IPv6ULA: the helper's core filters public IPv6 DNS answers for the
		// compiled ipv6_allow_ula shape.
		IPv6ULA bool `json:",omitempty"`
		// Process is the helper process's memory and CPU time, when
		// asked for (infoReq); helpers before it leave it out.
		Process *procstat.Sample `json:",omitempty"`
		// Revision is the Helper's revision (internal/helperrev): an app
		// with another one reinstalls it. Helpers from before it say
		// nothing, and are reinstalled.
		Revision string `json:",omitempty"`
		// Features are what the Helper can do (core.HelperFeatures);
		// older ones say nothing.
		Features []string `json:",omitempty"`
	}
	errResp struct {
		Error string
		// Code keeps a known error across the socket (wireError).
		Code string `json:",omitempty"`
		Peer string `json:",omitempty"`
	}
	exitNodeReq struct{ Peer string }
	logsReq     struct {
		Since int64
		Level string // the least wanted; an earlier daemon sends none
	}
	logsResp struct {
		Lines []core.NumberedLine
		Next  int64
		Boot  string
	}
)

// The helper's log buffer bounds.
const (
	HelperLogLines = 2000
	HelperLogBytes = 1 << 20
	// NamedDNS and Tailscale establish the legacy generation, even if a
	// future incompatible contract increments HelperProtocolVersion.
	legacyHelperProtocolVersion = 1
)

// forwardingConfigCore also turns IP forwarding on or back (the Helper).
type forwardingConfigCore interface {
	StartForwardingContext(ctx context.Context, config []byte, forward bool) (string, error)
}

// requestConfigCore is optional. The ordinary Core interface and wire schema
// stay unchanged; privileged wrappers can consume connection-bound context.
type requestConfigCore interface {
	CheckContext(context.Context, []byte) error
	StartContext(context.Context, []byte) error
}

// Handler serves c. Config checks (what the core may be told to run) are
// the caller's: wrap Start and Check with a filter before passing c here.
func Handler(c core.Core) http.Handler {
	mux := http.NewServeMux()
	h := func(path string, fn func(r *http.Request) (any, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			v, err := fn(r)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(wireError(err))
				return
			}
			_ = json.NewEncoder(w).Encode(v)
		})
	}
	dec := func(r *http.Request, v any) error {
		return json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(v)
	}
	stats := func() (core.Stats, error) {
		s, ok := c.(core.Stats)
		if !ok {
			return nil, errors.New("core has no stats")
		}
		return s, nil
	}
	boot := fmt.Sprint(time.Now().UnixNano())
	h("/info", func(r *http.Request) (any, error) {
		var q infoReq
		_ = dec(r, &q) // an empty or {} body: the basics
		dns, ok := c.(core.NamedDNSCapability)
		tn, tok := c.(core.TailnetCapability)
		ula, uok := c.(core.IPv6ULACapability)
		out := infoResp{Name: c.Name(), Version: c.Version(), Running: c.Running(), Protocol: core.HelperProtocolVersion, Linker: version.Version, NamedDNS: ok && dns.SupportsNamedDNS(),
			Tailscale: tok && tn.SupportsTailnet(), IPv6ULA: uok && ula.SupportsIPv6ULA(),
			Revision: helperrev.Revision, Features: core.HelperFeatures, Boot: boot}
		if r, ok := c.(core.GatewaySleepReporter); ok {
			out.Sleep = r.GatewaySleepState()
		}
		if q.Process {
			self := procstat.Self()
			out.Process = &self
		}
		return out, nil
	})
	h("/network-state", func(*http.Request) (any, error) {
		if n, ok := c.(interface {
			NetworkState() (json.RawMessage, error)
		}); ok {
			return n.NetworkState()
		}
		return nil, errors.New("helper has no network change report")
	})
	h("/check", func(r *http.Request) (any, error) {
		var q startReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		if contextual, ok := c.(requestConfigCore); ok {
			return struct{}{}, contextual.CheckContext(r.Context(), q.Config)
		}
		return struct{}{}, c.Check(q.Config)
	})
	h("/start", func(r *http.Request) (any, error) {
		var q startReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		if q.Tailnet != nil {
			// The identity is written only once the config passed every
			// check, just before the core starts.
			im, ok := c.(tailnetStateStore)
			if !ok {
				return nil, core.ErrTailnetUnsupported
			}
			fw, err := im.StartWithTailnetState(r.Context(), q.Config, *q.Tailnet, q.LANForwarding)
			return startResp{Forwarding: fw}, err
		}
		if fc, ok := c.(forwardingConfigCore); ok {
			fw, err := fc.StartForwardingContext(r.Context(), q.Config, q.LANForwarding)
			return startResp{Forwarding: fw}, err
		}
		if contextual, ok := c.(requestConfigCore); ok {
			return struct{}{}, contextual.StartContext(r.Context(), q.Config)
		}
		return struct{}{}, c.Start(q.Config)
	})
	h("/stop", func(r *http.Request) (any, error) {
		var q stopReq
		if err := dec(r, &q); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		if fs, ok := c.(core.ForceStopper); ok && q.Force {
			return struct{}{}, fs.ForceStop()
		}
		return struct{}{}, c.Stop()
	})
	h("/suspend-dns-reload", func(*http.Request) (any, error) {
		if s, ok := c.(core.DNSReloadSuspender); ok {
			return struct{}{}, s.SuspendDNSReload()
		}
		return nil, errors.New("core cannot suspend DNS after a failed reload")
	})
	h("/groups", func(*http.Request) (any, error) { return c.Groups() })
	h("/select", func(r *http.Request) (any, error) {
		var q selectReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		return struct{}{}, c.Select(q.Group, q.Member)
	})
	h("/test", func(r *http.Request) (any, error) {
		var q testReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		ctx := r.Context()
		if q.User {
			ctx = core.UserTest(ctx)
		}
		return c.Test(ctx, q.Names, q.URL, time.Duration(q.TimeoutMS)*time.Millisecond)
	})
	h("/group-probe", func(r *http.Request) (any, error) {
		var q groupProbeReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		p, ok := c.(core.GroupProber)
		if !ok {
			return nil, errors.New("core cannot probe groups")
		}
		return p.ProbeGroup(r.Context(), q.Group, q.Dest, q.DryRun)
	})
	h("/totals", func(*http.Request) (any, error) {
		s, err := stats()
		if err != nil {
			return nil, err
		}
		up, down, err := s.Totals()
		return totalsResp{Up: up, Down: down}, err
	})
	h("/connections", func(*http.Request) (any, error) {
		s, err := stats()
		if err != nil {
			return nil, err
		}
		return s.Connections()
	})
	h("/connection-count", func(*http.Request) (any, error) {
		s, err := stats()
		if err != nil {
			return nil, err
		}
		if cc, ok := s.(core.ConnCounter); ok {
			n, err := cc.ConnectionCount()
			return countResp{Connections: n}, err
		}
		list, err := s.Connections()
		return countResp{Connections: len(list)}, err
	})
	// Read-only: the helper runs this as root, so it takes nothing but a cursor.
	h("/closed", func(r *http.Request) (any, error) {
		var q closedReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		hs, ok := c.(core.History)
		if !ok {
			return nil, errors.New("core keeps no connection history")
		}
		conns, next, err := hs.ClosedConnections(q.Since)
		return closedResp{Conns: conns, Next: next}, err
	})
	// Read-only, like /closed: the core's log lines after a cursor. The
	// helper's socket answers its owner (and root) only.
	// The ring keeps the level the daemon last asked for (info until it
	// asks), so trace lines under load do not push the rest out.
	logs := core.NewLogRing(HelperLogLines, HelperLogBytes)
	if ls, ok := c.(core.LogSource); ok {
		ls.SetLogSink(logs.Add)
	}
	if lv, ok := c.(core.LogLeveler); ok {
		lv.SetLogLevel("info")
	}
	var logLevel atomic.Value
	logLevel.Store("info")
	h("/logs", func(r *http.Request) (any, error) {
		var q logsReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		if q.Level != "" && slices.Contains(core.LogLevels, q.Level) && logLevel.Swap(q.Level) != q.Level {
			logs.SetLevel(q.Level)
			if lv, ok := c.(core.LogLeveler); ok {
				lv.SetLogLevel(q.Level)
			}
		}
		lines, next := logs.Since(q.Since, q.Level)
		return logsResp{Lines: lines, Next: next, Boot: logs.Boot}, nil
	})
	h("/close", func(r *http.Request) (any, error) {
		var q closeReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		s, err := stats()
		if err != nil {
			return nil, err
		}
		return struct{}{}, s.CloseConnection(q.ID)
	})
	h("/fetch", func(r *http.Request) (any, error) {
		var q fetchReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		f, ok := c.(core.Fetcher)
		if !ok {
			return nil, errors.New("core cannot fetch")
		}
		return f.Fetch(r.Context(), q.Outbound, q.URL)
	})
	// One request of a service check. What it may ask for is checked
	// here too (core.ValidateProbe), since the helper runs as root.
	h("/probe", func(r *http.Request) (any, error) {
		var q probeReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		p, ok := c.(core.Prober)
		if !ok {
			return nil, errors.New("core cannot check services")
		}
		if err := core.ValidateProbe(q.Req); err != nil {
			return nil, err
		}
		return p.Probe(r.Context(), q.Outbound, q.Req)
	})
	// Read-only: a DNS query through the core's own DNS settings.
	h("/dns", func(r *http.Request) (any, error) {
		var q dnsReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		d, ok := c.(core.DNSResolver)
		if !ok {
			return nil, errors.New("core cannot answer DNS queries")
		}
		return d.QueryDNS(r.Context(), q.Name, q.Type)
	})
	// The tailnet: its status, the exit node and logging out. Peer names
	// are looked up by the core, among the tailnet's own peers.
	tailnet := func() (core.Tailnet, error) {
		t, ok := c.(core.Tailnet)
		if !ok {
			return nil, core.ErrTailnetUnsupported
		}
		return t, nil
	}
	h("/tailnet/status", func(r *http.Request) (any, error) {
		t, err := tailnet()
		if err != nil {
			return nil, err
		}
		return t.TailnetStatus(r.Context())
	})
	h("/tailnet/exit-node", func(r *http.Request) (any, error) {
		var q exitNodeReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		t, err := tailnet()
		if err != nil {
			return nil, err
		}
		return struct{}{}, t.TailnetSetExitNode(r.Context(), q.Peer)
	})
	h("/tailnet/logout", func(r *http.Request) (any, error) {
		t, err := tailnet()
		if err != nil {
			return nil, err
		}
		return struct{}{}, t.TailnetLogout(r.Context())
	})
	tailnetHandlers(mux, h, dec, c)
	ruleSetHandler(mux, c)
	// Read-only: how the direct DNS server's first server answers.
	h("/dns-health", func(r *http.Request) (any, error) {
		d, ok := c.(core.DNSHealthReporter)
		if !ok {
			return core.DNSHealth{}, nil
		}
		return d.DNSHealth()
	})
	h("/download", func(r *http.Request) (any, error) {
		var q fetchReq
		if err := dec(r, &q); err != nil {
			return nil, err
		}
		d, ok := c.(core.Downloader)
		if !ok {
			return nil, errors.New("core cannot measure downloads")
		}
		n, took, err := d.Download(r.Context(), q.Outbound, q.URL, q.Max)
		return downloadResp{N: n, TookNS: int64(took)}, err
	})
	return mux
}

// Client drives a core served by Handler on a local socket or named pipe.
type Client struct {
	socket string
	hc     *http.Client

	mu sync.Mutex
	// pendingTailnet goes with the next Start (SetTailnetState).
	pendingTailnet *core.TailnetState
	// noCount: the helper is too old to count connections (cleared on Start,
	// which follows an update of the helper).
	noCount atomic.Bool
	sleep   atomic.Pointer[power.LidState]
}

// Dial returns a client for the socket; it does not connect until used.
func Dial(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialEndpoint(ctx, socket)
		},
		MaxIdleConns: 4,
		// Only for UpdateRuleSet, which asks before it sends the contents.
		ExpectContinueTimeout: 2 * time.Second,
	}
	return &Client{socket: socket, hc: &http.Client{Transport: tr}}
}

// Socket is where the client connects.
func (c *Client) Socket() string { return c.socket }

func (c *Client) call(ctx context.Context, path string, in, out any) error {
	if in == nil {
		in = struct{}{}
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://helper"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("Linker Helper: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNoPath
	}
	if resp.StatusCode != http.StatusOK {
		var e errResp
		if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error != "" {
			return e.err()
		}
		return fmt.Errorf("Linker Helper: HTTP %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// errNoPath means the helper does not serve a path: it is an older
// version than this client.
var errNoPath = errors.New("Linker Helper: not supported by this version")

func (c *Client) quick(path string, in, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return c.call(ctx, path, in, out)
}

// LinkerVersion is the helper's Linker version ("" when it does not answer).
func (c *Client) LinkerVersion() string { return c.info().Linker }

// Restart asks a managed Linker Helper (macOS SMAppService) to restart
// into the build now in the app bundle: it stops its core, putting the
// network back, and exits; launchd starts it again. Refused within a
// minute of the last restart. Helpers installed the old way do not have
// it (errNoPath).
func (c *Client) Restart(ctx context.Context) error { return c.call(ctx, "/restart", nil, nil) }

// HelperLogs returns the ends of the Linker Helper's own logs (crash.log
// and helper.log in its folder, root's on the disk). A Helper older than
// this request answers core.ErrHelperTooOld: updating Linker updates it.
func (c *Client) HelperLogs(ctx context.Context) (core.HelperLogs, error) {
	var l core.HelperLogs
	err := c.call(ctx, "/helper-logs", nil, &l)
	if errors.Is(err, errNoPath) {
		return core.HelperLogs{}, core.ErrHelperTooOld
	}
	return l, err
}

// HelperFeatures are what the helper can do (core.HelperFeatures); none
// when it does not answer or is older than features.
func (c *Client) HelperFeatures() []string { return c.info().Features }

// HelperRevision is the helper's revision (internal/helperrev; "" when it
// does not answer or is older than revisions).
func (c *Client) HelperRevision() string { return c.info().Revision }

// LinkerVersionContext bounds a lifecycle health check by its install/stop
// deadline rather than the normal RPC timeout.
func (c *Client) LinkerVersionContext(ctx context.Context) (string, error) {
	var i infoResp
	err := c.call(ctx, "/info", nil, &i)
	return i.Linker, err
}

// CompatibleContext checks the core and wire contract in a single bounded
// read. Legacy helpers predate Protocol, but advertise the named-DNS and
// tailnet RPCs that establish this contract's baseline. A release-number
// difference alone never requires replacing a running helper.
func (c *Client) CompatibleContext(ctx context.Context, name, version string) (bool, error) {
	ok, _, err := c.CompatibilityContext(ctx, name, version)
	return ok, err
}

// CompatibilityContext is CompatibleContext that also says which Linker
// release the Helper comes from ("" when it does not say), from the same
// single read: a compatible Helper of another release still works, and the
// app offers to update it.
func (c *Client) CompatibilityContext(ctx context.Context, name, version string) (bool, string, error) {
	var i infoResp
	if err := c.call(ctx, "/info", nil, &i); err != nil {
		return false, "", err
	}
	return compatibleInfo(i, name, version), i.Linker, nil
}

// StatusContext is what the Helper says about itself in one bounded read:
// whether it can be used, and whether an update is due (core.HelperStatus).
func (c *Client) StatusContext(ctx context.Context, name, version string) (core.HelperStatus, error) {
	var i infoResp
	if err := c.call(ctx, "/info", nil, &i); err != nil {
		return core.HelperStatus{}, err
	}
	compatible := compatibleInfo(i, name, version)
	return core.HelperStatus{Compatible: compatible, Outdated: !compatible || i.Revision != helperrev.Revision,
		Revision: i.Revision, Linker: i.Linker, Features: i.Features}, nil
}

func compatibleInfo(i infoResp, name, version string) bool {
	protocol := i.Protocol
	if protocol == 0 && i.NamedDNS && i.Tailscale {
		protocol = legacyHelperProtocolVersion
	}
	return protocol == core.HelperProtocolVersion && i.Name == name &&
		i.Version != "" && strings.TrimPrefix(i.Version, "v") == strings.TrimPrefix(version, "v")
}

// Logs returns the helper core's log lines after since at level and
// above (and makes level the least the helper keeps), the cursor for the
// next call, and the helper's log boot: a new boot numbers its lines from
// 1 again. A helper of an earlier version has none: an error.
func (c *Client) Logs(ctx context.Context, since int64, level string) ([]core.NumberedLine, int64, string, error) {
	var r logsResp
	err := c.call(ctx, "/logs", logsReq{Since: since, Level: level}, &r)
	return r.Lines, r.Next, r.Boot, err
}

// Ping reports whether the helper answers.
func (c *Client) Ping(ctx context.Context) error { return c.call(ctx, "/info", nil, nil) }

// SupportsNamedDNSContext is false for helpers released before this capability.
func (c *Client) SupportsNamedDNSContext(ctx context.Context) (bool, error) {
	var i infoResp
	err := c.call(ctx, "/info", nil, &i)
	return i.NamedDNS, err
}

// SupportsIPv6ULAContext is false for helpers whose core does not filter
// public IPv6 DNS answers in the ipv6_allow_ula shape.
func (c *Client) SupportsIPv6ULAContext(ctx context.Context) (bool, error) {
	var i infoResp
	err := c.call(ctx, "/info", nil, &i)
	return i.IPv6ULA, err
}

func (c *Client) info() infoResp {
	var i infoResp
	if err := c.quick("/info", nil, &i); err == nil {
		c.sleep.Store(&i.Sleep)
	}
	return i
}

// ProcessStats is the helper process's own measurement; nil from a
// helper released before it reported one.
func (c *Client) ProcessStats(ctx context.Context) (*procstat.Sample, error) {
	var i infoResp
	err := c.call(ctx, "/info", infoReq{Process: true}, &i)
	return i.Process, err
}

func (c *Client) Name() string {
	if n := c.info().Name; n != "" {
		return n
	}
	return "sing-box"
}

func (c *Client) Version() string { return c.info().Version }

func (c *Client) Running() bool { return c.info().Running }

func (c *Client) RunningContext(ctx context.Context) (bool, error) {
	var i struct{ Running *bool }
	if err := c.call(ctx, "/info", nil, &i); err != nil {
		return false, err
	}
	if i.Running == nil {
		return false, errors.New("Linker Helper: missing core status")
	}
	return *i.Running, nil
}

// StartTimeout bounds a start (and a config check) in the helper. The
// first start there can take a while: the helper keeps its own cache, so
// the rule sets download again, over a network that is just being
// rerouted through the new interface.
var StartTimeout = 3 * time.Minute

func (c *Client) slow(path string, in, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), StartTimeout)
	defer cancel()
	return c.call(ctx, path, in, out)
}

func (c *Client) Check(config []byte) error { return c.slow("/check", startReq{Config: config}, nil) }

// Start runs config in the helper.
func (c *Client) Start(config []byte) error {
	_, err := c.start(startReq{Config: config})
	return err
}

// StartForwarding implements core.ForwardingStarter.
func (c *Client) StartForwarding(config []byte, forward bool) (string, error) {
	return c.start(startReq{Config: config, LANForwarding: forward})
}

// start sends q and returns what became of IP forwarding. A tailnet
// identity handed over with SetTailnetState goes with every start, with
// forwarding or without, until one succeeds: a start that failed (a busy
// port, retried right after a switch) must not leave the retry without it,
// or the helper starts an older copy of the node.
func (c *Client) start(q startReq) (string, error) {
	c.noCount.Store(false)
	c.mu.Lock()
	st := c.pendingTailnet
	c.mu.Unlock()
	q.Tailnet = st
	var out startResp
	if err := c.slow("/start", q, &out); err != nil {
		return out.Forwarding, err
	}
	c.mu.Lock()
	if c.pendingTailnet == st {
		c.pendingTailnet = nil
	}
	c.mu.Unlock()
	return out.Forwarding, nil
}

func (c *Client) Stop() error { return c.quick("/stop", nil, nil) }

// ForceStop asks the Helper to stop even if it cannot restore DNS first.
func (c *Client) ForceStop() error { return c.quick("/stop", stopReq{Force: true}, nil) }

func (c *Client) SuspendDNSReload() error { return c.quick("/suspend-dns-reload", nil, nil) }

func (c *Client) Groups() ([]core.GroupState, error) {
	var g []core.GroupState
	return g, c.quick("/groups", nil, &g)
}

func (c *Client) Select(group, member string) error {
	return c.quick("/select", selectReq{Group: group, Member: member}, nil)
}

func (c *Client) Test(ctx context.Context, names []string, url string, timeout time.Duration) ([]core.Delay, error) {
	var d []core.Delay
	return d, c.call(ctx, "/test", testReq{Names: names, URL: url, TimeoutMS: timeout.Milliseconds(), User: core.IsUserTest(ctx)}, &d)
}

// ProbeGroup implements core.GroupProber. A helper too old to probe says
// so.
func (c *Client) ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	var p core.GroupProbe
	err := c.call(ctx, "/group-probe", groupProbeReq{Group: group, Dest: dest, DryRun: dryRun}, &p)
	if errors.Is(err, errNoPath) {
		return p, errors.New("the Linker Helper is too old to probe groups: update it (the app offers to)")
	}
	return p, err
}

func (c *Client) Totals() (int64, int64, error) {
	var t totalsResp
	err := c.quick("/totals", nil, &t)
	return t.Up, t.Down, err
}

func (c *Client) Connections() ([]core.Connection, error) {
	var cs []core.Connection
	return cs, c.quick("/connections", nil, &cs)
}

// ConnectionCount implements core.ConnCounter. A helper too old to count
// gets asked for the list instead, as before.
func (c *Client) ConnectionCount() (int, error) {
	if !c.noCount.Load() {
		var r countResp
		err := c.quick("/connection-count", nil, &r)
		if err == nil {
			return r.Connections, nil
		}
		if !errors.Is(err, errNoPath) {
			return 0, err
		}
		c.noCount.Store(true)
	}
	list, err := c.Connections()
	return len(list), err
}

// ClosedConnections implements core.History. A helper too old to keep
// history answers with nothing rather than an error.
func (c *Client) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	var r closedResp
	if err := c.quick("/closed", closedReq{Since: since}, &r); err != nil {
		if errors.Is(err, errNoPath) {
			return nil, since, nil
		}
		return nil, since, err
	}
	return r.Conns, r.Next, nil
}

func (c *Client) CloseConnection(id string) error { return c.quick("/close", closeReq{ID: id}, nil) }

func (c *Client) Fetch(ctx context.Context, outbound, url string) ([]byte, error) {
	var b []byte
	return b, c.call(ctx, "/fetch", fetchReq{Outbound: outbound, URL: url}, &b)
}

func (c *Client) Download(ctx context.Context, outbound, url string, max int64) (int64, time.Duration, error) {
	var d downloadResp
	err := c.call(ctx, "/download", fetchReq{Outbound: outbound, URL: url, Max: max}, &d)
	return d.N, time.Duration(d.TookNS), err
}

// Probe implements core.Prober. A helper from before probes says it is
// too old.
func (c *Client) Probe(ctx context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	var out core.ProbeResponse
	if err := c.call(ctx, "/probe", probeReq{Outbound: outbound, Req: req}, &out); err != nil {
		if errors.Is(err, errNoPath) {
			return core.ProbeResponse{}, errors.New("the Linker Helper is too old to check services; install it again")
		}
		return core.ProbeResponse{}, err
	}
	return out, nil
}

// QueryDNS implements core.DNSResolver.
func (c *Client) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	var d core.DNSResponse
	if err := c.call(ctx, "/dns", dnsReq{Name: name, Type: qtype}, &d); err != nil {
		if errors.Is(err, errNoPath) {
			return nil, errors.New("the Linker Helper is too old to answer DNS queries; install it again")
		}
		return nil, err
	}
	return &d, nil
}

// TailnetStatus implements core.Tailnet. A Helper from before the
// tailnet says it cannot drive one.
func (c *Client) TailnetStatus(ctx context.Context) (core.TailnetStatus, error) {
	var st core.TailnetStatus
	err := c.call(ctx, "/tailnet/status", nil, &st)
	return st, tailnetErr(err)
}

// TailnetSetExitNode implements core.Tailnet.
func (c *Client) TailnetSetExitNode(ctx context.Context, peer string) error {
	return tailnetErr(c.call(ctx, "/tailnet/exit-node", exitNodeReq{Peer: peer}, nil))
}

// TailnetLogout implements core.Tailnet.
func (c *Client) TailnetLogout(ctx context.Context) error {
	return tailnetErr(c.call(ctx, "/tailnet/logout", nil, nil))
}

func tailnetErr(err error) error {
	if errors.Is(err, errNoPath) {
		return core.ErrTailnetUnsupported
	}
	return err
}

// Codes of the errors wireError keeps.
const (
	codeNotRunning  = "not_running"
	codeNoTailnet   = "no_tailnet"
	codeUnsupported = "tailnet_unsupported"
)

// wireError is err for the socket: a known error keeps its kind, so the
// daemon can tell "no such peer" from a failure.
func wireError(err error) errResp {
	out := errResp{Error: err.Error()}
	var pe *core.PeerError
	var re *core.RuleSetError
	switch {
	case errors.As(err, &pe):
		out.Code, out.Peer = pe.Code, pe.Peer
	case errors.As(err, &re):
		out.Code = re.Code
	case errors.Is(err, core.ErrNoTailnet):
		out.Code = codeNoTailnet
	case errors.Is(err, core.ErrTailnetUnsupported):
		out.Code = codeUnsupported
	case errors.Is(err, core.ErrNotRunning):
		out.Code = codeNotRunning
	}
	return out
}

func (e errResp) err() error {
	switch e.Code {
	case "peer_unknown", "peer_ambiguous", "not_exit_node":
		return &core.PeerError{Peer: e.Peer, Code: e.Code}
	case codeNoTailnet:
		return core.ErrNoTailnet
	case codeUnsupported:
		return core.ErrTailnetUnsupported
	case codeNotRunning:
		return core.ErrNotRunning
	}
	if core.RuleSetErrorCode(e.Code) {
		return &core.RuleSetError{Code: e.Code, Detail: e.Error}
	}
	return errors.New(e.Error)
}

// DNSHealth implements core.DNSHealthReporter. A Helper from before it
// reports nothing (no fallback known).
func (c *Client) DNSHealth() (core.DNSHealth, error) {
	var h core.DNSHealth
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.call(ctx, "/dns-health", struct{}{}, &h); err != nil {
		if errors.Is(err, errNoPath) {
			return core.DNSHealth{}, nil
		}
		return core.DNSHealth{}, err
	}
	return h, nil
}

var (
	_ core.Tailnet           = (*Client)(nil)
	_ core.ForwardingStarter = (*Client)(nil)
	_ core.DNSHealthReporter = (*Client)(nil)
	_ core.DNSResolver       = (*Client)(nil)
	_ core.Core              = (*Client)(nil)
	_ core.Stats             = (*Client)(nil)
	_ core.History           = (*Client)(nil)
	_ core.Fetcher           = (*Client)(nil)
	_ core.Downloader        = (*Client)(nil)
	_ core.Prober            = (*Client)(nil)
)

// NetworkState retrieves only the helper's own network-change journal.
func (c *Client) NetworkState() (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out json.RawMessage
	err := c.call(ctx, "/network-state", nil, &out)
	return out, err
}

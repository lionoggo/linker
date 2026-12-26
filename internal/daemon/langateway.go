package daemon

import (
	"net"
	"net/netip"
	"runtime"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/lanforward"
	"github.com/chenhg5/linker/internal/profile"
)

// The desktop gateway: LAN devices whose gateway and DNS are this computer
// go through enhanced mode. The build adds a DNS listener on each LAN
// address and a gate that refuses non-private sources (compile
// LANGateway); starting the core turns IP forwarding on, through the
// Linker Helper (macOS, Linux) or in this process when it runs the TUN
// itself (the elevated Windows app, Linux as root).

// lanGatewayTUNName names the TUN interface on Windows, where forwarding
// is turned on per interface, found by name.
const lanGatewayTUNName = "Linker"

// lanGatewayRun is the gateway as the last build planned it and the last
// start left it.
type lanGatewayRun struct {
	plan lanGatewayPlan
	// started: the last start served the gateway (forwarding asked for).
	started bool
	// forwarding is core.ForwardingOn, or why forwarding is not on.
	forwarding string
	// dnsErr: the LAN DNS listeners could not start (port 53 taken).
	dnsErr string
}

// lanGatewayPlan is what the gateway needs for profile p now.
type lanGatewayPlan struct {
	want   bool
	active bool
	reason string
	detail string
	iface  string
	addrs  []netip.Prefix
}

func lanGatewaySupported() bool {
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
		return true
	}
	return false
}

// lanGatewayPlanFor decides whether p's build serves the gateway. Callers
// hold s.mu.
func (s *Service) lanGatewayPlanFor(p *profile.Profile) lanGatewayPlan {
	pl := lanGatewayPlan{want: s.st.LANGateway}
	switch {
	case !pl.want:
		pl.reason = api.LANGatewayOff
	case s.mobile() || !lanGatewaySupported():
		pl.reason = api.LANGatewayUnsupported
	case p.GatewayOn():
		pl.reason = api.LANGatewayRouterMode
	case !p.TUN:
		pl.reason = api.LANGatewayNeedsTUN
	}
	if pl.reason != "" {
		return pl
	}
	n := s.buildNetwork()
	if n == nil || !n.Online() {
		pl.reason = api.LANGatewayOffline
		return pl
	}
	pl.iface = n.Interface
	for _, a := range n.Addrs {
		if ip := a.Addr().Unmap(); ip.Is4() && !lanforward.Private(ip) {
			// Forwarding is system wide: on a public address this computer
			// would forward for the internet.
			pl.reason, pl.detail = api.LANGatewayPublic, ip.String()
			return pl
		}
	}
	pl.addrs = lanforward.LANAddrs(n.Addrs)
	if len(pl.addrs) == 0 {
		pl.reason = api.LANGatewayNoAddress
		return pl
	}
	pl.active = true
	return pl
}

// lanGatewayOptions is the compile option for plan pl.
func lanGatewayOptions(pl lanGatewayPlan) *compile.LANGateway {
	if !pl.active {
		return nil
	}
	g := &compile.LANGateway{}
	for _, a := range pl.addrs {
		g.DNS = append(g.DNS, a.Addr())
	}
	if runtime.GOOS == "windows" {
		g.TUNName = lanGatewayTUNName
	}
	return g
}

func (s *Service) forwarding() lanforward.Backend {
	if s.forwardSys != nil {
		return s.forwardSys
	}
	return lanforward.System{}
}

// startWithGateway starts cfg, turning forwarding on when cfg serves the
// gateway (and back otherwise). LAN DNS listeners that cannot start (port
// 53 taken) are dropped rather than fail enhanced mode. Callers hold s.mu.
func (s *Service) startWithGateway(cfg []byte) error {
	s.releaseGatewayPowerLocked()
	defer s.syncGatewayPowerLocked()
	want := compile.HasLANGateway(cfg)
	s.lanGW.started, s.lanGW.forwarding, s.lanGW.dnsErr = want, "", ""
	s.lanGatewayOn.Store(want)
	err := s.startForwarding(cfg, want)
	if err != nil && want && strings.Contains(err.Error(), compile.TagLANDNSPrefix) {
		if bare, serr := compile.WithoutLANDNS(cfg); serr == nil {
			if err2 := s.startForwarding(bare, true); err2 == nil {
				s.lanGW.dnsErr = shortError(err)
				s.event("gateway", "LAN DNS for gateway devices did not start (%s): devices' DNS still works through this computer", s.lanGW.dnsErr)
				return nil
			}
		}
	}
	return err
}

func (s *Service) startForwarding(cfg []byte, want bool) error {
	// Without the gateway a plain Start: the Helper puts forwarding back
	// on any start without lan_forwarding.
	if fs, ok := s.core.(core.ForwardingStarter); ok && want {
		fw, err := fs.StartForwarding(cfg, want)
		if err != nil {
			return err
		}
		if fw != "local" {
			if want {
				s.lanGW.forwarding = fw
			}
			return nil
		}
	} else if err := s.core.Start(cfg); err != nil {
		return err
	}
	s.localForwarding(want)
	return nil
}

// localForwarding turns forwarding on or back in this process, which runs
// the TUN itself (elevated Windows app, Linux as root).
func (s *Service) localForwarding(want bool) {
	if !want {
		if err := lanforward.Restore(s.home, s.forwarding()); err != nil {
			s.event("gateway", "IP forwarding could not be put back: %v", err)
		}
		return
	}
	keys, err := lanforward.Keys(s.lanGW.plan.iface, lanGatewayTUNName)
	if err == nil {
		err = lanforward.Enable(s.home, s.forwarding(), keys)
	}
	if err != nil {
		s.lanGW.forwarding = err.Error()
		return
	}
	s.lanGW.forwarding = core.ForwardingOn
}

// stopLocalForwarding puts forwarding back when the core stops (the
// Helper does its own). Callers hold s.mu.
func (s *Service) stopLocalForwarding() {
	s.releaseGatewayPowerLocked()
	s.lanGW.started, s.lanGW.forwarding, s.lanGW.dnsErr = false, "", ""
	s.lanGatewayOn.Store(false)
	if err := lanforward.Restore(s.home, s.forwarding()); err != nil {
		s.event("gateway", "IP forwarding could not be put back: %v", err)
	}
}

// lanGatewayStatus is GET /v1/lan's desktop_gateway; running is whether the
// core runs, asked before taking s.mu. Callers hold s.mu.
func (s *Service) lanGatewayStatus(running bool) *api.DesktopGateway {
	if s.mobile() {
		return nil
	}
	pl := s.lanGatewayPlanFor(s.prof)
	idle, lid := s.gatewayPowerStatusLocked()
	out := &api.DesktopGateway{KeepAwake: &idle, KeepLidAwake: &lid, Supported: lanGatewaySupported(), Enabled: pl.want, Reason: pl.reason, Detail: pl.detail, Interface: pl.iface}
	for _, a := range pl.addrs {
		mask := net.CIDRMask(a.Bits(), 32)
		out.Addresses = append(out.Addresses, api.DesktopGatewayAddress{IP: a.Addr().String(), Netmask: net.IP(mask).String(), Prefix: a.Bits()})
	}
	if !pl.active {
		return out
	}
	switch run := s.lanGW; {
	case !running || !run.started:
		out.Reason = api.LANGatewayStopped
	case run.forwarding == "":
		out.Reason = api.LANGatewayHelperOld
	case run.forwarding != core.ForwardingOn:
		out.Reason, out.Detail = api.LANGatewayForwardFailed, run.forwarding
	default:
		out.Active, out.Reason = true, ""
		out.DNS, out.DNSError = run.dnsErr == "", run.dnsErr
	}
	return out
}

// SetLANGateway turns the desktop gateway on or off (POST /v1/lan/gateway)
// and reloads a running core.
func (s *Service) SetLANGateway(req api.DesktopGatewaySet) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mobile() || !lanGatewaySupported() {
		return api.Change{}, errorf(api.CodeUnsupported, "", "the desktop gateway is for computers (macOS, Windows, Linux)")
	}
	sm := sum(api.SumLANGatewayOff, "gateway mode off: LAN devices no longer go through this computer")
	if req.Enabled {
		sm = sum(api.SumLANGatewayOn, "gateway mode on: LAN devices that use this computer as gateway go through Linker")
	}
	ch := sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})
	if s.st.LANGateway == req.Enabled {
		return unchanged(ch), nil
	}
	if req.DryRun {
		return ch, nil
	}
	s.st.LANGateway = req.Enabled
	if !req.Enabled {
		s.releaseGatewayPowerLocked()
	}
	s.saveState()
	if s.core.Running() {
		if err := s.reloadLocked(sm.text, true); err != nil {
			return ch, err
		}
		ch.Reloaded = true
	}
	return ch, nil
}

// lanGatewayChanged reports whether network n changes the gateway's
// addresses (the build listens on them). Callers hold s.mu.
func (s *Service) lanGatewayChanged() bool {
	if !s.st.LANGateway || !s.core.Running() {
		return false
	}
	now := s.lanGatewayPlanFor(s.prof)
	was := s.lanGW.plan
	if now.active != was.active || len(now.addrs) != len(was.addrs) || now.iface != was.iface {
		return true
	}
	for i := range now.addrs {
		if now.addrs[i] != was.addrs[i] {
			return true
		}
	}
	return false
}

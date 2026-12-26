package daemon

import (
	"errors"
	"net/netip"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/netinfo"
)

var lanNet = netinfo.Snapshot{Interface: "en0", Type: netinfo.TypeWiFi, Addrs: []netip.Prefix{netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("fe80::1/64")}, Gateway: netip.MustParseAddr("192.168.1.1")}

// fwCore is the Linker Helper's core for the desktop gateway: it records
// what it was asked and answers forwarding as told.
type fwCore struct {
	fakeCore
	fw      string
	busy53  bool
	asked   []bool
	configs []string
}

func (c *fwCore) StartForwarding(cfg []byte, want bool) (string, error) {
	if c.busy53 && compile.HasLANGateway(cfg) {
		return "", errors.New("start inbound/direct[lan-dns-0]: listen udp 192.168.1.20:53: bind: address already in use")
	}
	c.asked = append(c.asked, want)
	c.configs = append(c.configs, string(cfg))
	*c.on = true
	if !want {
		return "", nil
	}
	return c.fw, nil
}

type fakeSwitch struct{ on map[string]bool }

func (f *fakeSwitch) Get(k string) (bool, error) {
	v, ok := f.on[k]
	if !ok {
		return false, errors.New("no switch " + k)
	}
	return v, nil
}
func (f *fakeSwitch) Set(k string, v bool) error { f.on[k] = v; return nil }

func gatewayService(t *testing.T, c core.Core) *Service {
	t.Helper()
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.forwardSys = &fakeSwitch{on: map[string]bool{}} // never the real system
	s.setNetwork(lanNet)
	return s
}

func startBuilt(t *testing.T, s *Service) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, cfg, err := s.build(s.prof)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.startCore(cfg); err != nil {
		t.Fatal(err)
	}
}

func gatewayStatus(s *Service) *api.DesktopGateway {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lanGatewayStatus(s.core.Running())
}

func TestLANGatewayPlan(t *testing.T) {
	on := false
	s := gatewayService(t, fakeCore{on: &on})
	if g := gatewayStatus(s); g.Enabled || g.Reason != api.LANGatewayOff {
		t.Fatalf("default: %+v", g)
	}
	s.st.LANGateway = true
	if g := gatewayStatus(s); g.Reason != api.LANGatewayNeedsTUN {
		t.Fatalf("without enhanced mode: %+v", g)
	}
	s.prof.TUN = true
	g := gatewayStatus(s)
	if g.Reason != api.LANGatewayStopped || len(g.Addresses) != 1 || g.Addresses[0] != (api.DesktopGatewayAddress{IP: "192.168.1.20", Netmask: "255.255.255.0", Prefix: 24}) || g.Interface != "en0" {
		t.Fatalf("planned: %+v", g)
	}
	pub := lanNet
	pub.Addrs = append([]netip.Prefix{netip.MustParsePrefix("203.0.113.9/24")}, pub.Addrs...)
	s.setNetwork(pub)
	if g := gatewayStatus(s); g.Reason != api.LANGatewayPublic || g.Detail != "203.0.113.9" {
		t.Fatalf("public address: %+v", g)
	}
	s.setNetwork(netinfo.Snapshot{})
	if g := gatewayStatus(s); g.Reason != api.LANGatewayOffline {
		t.Fatalf("offline: %+v", g)
	}
}

// Through the Helper: forwarding asked for only while the gateway is
// planned; an old Helper and a busy port 53 are said, and enhanced mode
// keeps running.
func TestLANGatewayThroughHelper(t *testing.T) {
	on := false
	c := &fwCore{fakeCore: fakeCore{on: &on}, fw: core.ForwardingOn}
	s := gatewayService(t, c)
	s.prof.TUN = true
	startBuilt(t, s)
	// Off: a plain start (the Helper puts forwarding back on those).
	if len(c.asked) != 0 || !on {
		t.Fatalf("gateway off: asked %v", c.asked)
	}
	s.st.LANGateway = true
	startBuilt(t, s)
	g := gatewayStatus(s)
	if !c.asked[0] || !strings.Contains(c.configs[0], `"lan-dns-0"`) || !g.Active || !g.DNS {
		t.Fatalf("gateway on: asked %v status %+v", c.asked, g)
	}
	// A Helper too old to know forwarding answers nothing.
	c.fw = ""
	startBuilt(t, s)
	if g := gatewayStatus(s); g.Active || g.Reason != api.LANGatewayHelperOld {
		t.Fatalf("old helper: %+v", g)
	}
	c.fw = "sysctl: permission denied"
	startBuilt(t, s)
	if g := gatewayStatus(s); g.Active || g.Reason != api.LANGatewayForwardFailed || !strings.Contains(g.Detail, "permission") {
		t.Fatalf("refused: %+v", g)
	}
	// Port 53 taken: started without the LAN DNS, gateway on.
	c.fw, c.busy53 = core.ForwardingOn, true
	startBuilt(t, s)
	g = gatewayStatus(s)
	last := c.configs[len(c.configs)-1]
	if !g.Active || g.DNS || !strings.Contains(g.DNSError, "address already in use") || strings.Contains(last, "lan-dns") || !c.asked[len(c.asked)-1] {
		t.Fatalf("port 53 busy: %+v", g)
	}
}

// In this process (elevated Windows app, Linux as root): forwarding goes
// on with the core and back off when it stops.
func TestLANGatewayInProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows forwards per interface, found by name on the real system")
	}
	on := false
	s := gatewayService(t, fakeCore{on: &on})
	sw := s.forwardSys.(*fakeSwitch)
	sw.on["ipv4"] = false
	s.prof.TUN, s.st.LANGateway = true, true
	startBuilt(t, s)
	if !sw.on["ipv4"] || !gatewayStatus(s).Active {
		t.Fatalf("on: %v %+v", sw.on, gatewayStatus(s))
	}
	s.mu.Lock()
	_, _, err := s.stopCoreLocked()
	s.mu.Unlock()
	if err != nil || sw.on["ipv4"] {
		t.Fatalf("stopped: %v %v", err, sw.on)
	}
	// Turned off: a reload puts it back too.
	startBuilt(t, s)
	s.st.LANGateway = false
	startBuilt(t, s)
	if sw.on["ipv4"] {
		t.Fatal("still on with the gateway off")
	}
}

func TestSetLANGateway(t *testing.T) {
	on := false
	c := &fwCore{fakeCore: fakeCore{on: &on}, fw: core.ForwardingOn}
	s := gatewayService(t, c)
	ch, err := s.SetLANGateway(api.DesktopGatewaySet{Enabled: true, DryRun: true})
	if err != nil || !ch.Changed || s.st.LANGateway {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	ch, err = s.SetLANGateway(api.DesktopGatewaySet{Enabled: true})
	if err != nil || ch.SummaryCode != api.SumLANGatewayOn || !s.st.LANGateway || ch.Reloaded {
		t.Fatalf("on (core stopped): %+v %v", ch, err)
	}
	if ch, _ := s.SetLANGateway(api.DesktopGatewaySet{Enabled: true}); ch.Changed {
		t.Fatal("unchanged reported as changed")
	}
	if _, err := s.SetLANGateway(api.DesktopGatewaySet{Enabled: false}); err != nil || s.st.LANGateway {
		t.Fatal("off")
	}
}

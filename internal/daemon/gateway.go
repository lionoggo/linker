package daemon

import (
	"bufio"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// gatewayAllowed reports whether this daemon may capture a LAN (profile
// gateway): only on Linux, as root, where the core creates the interface
// and the nftables rules itself. Tests replace it.
var gatewayAllowed = func() bool { return runtime.GOOS == "linux" && os.Geteuid() == 0 }

// dhcpLeases is where the router's DHCP server lists its clients
// (dnsmasq, OpenWrt). Tests replace it.
var dhcpLeases = "/tmp/dhcp.leases"

// lanDNSForwarded reports whether dnsmasq forwards the LAN's lookups to
// Linker: the drop-in /etc/init.d/linker writes with option lan_dns.
var lanDNSForwarded = func() bool {
	m, _ := filepath.Glob("/tmp/dnsmasq*.d/linker.conf")
	return len(m) > 0
}

// lease is one DHCP client.
type lease struct {
	mac, name string
}

// readLeases reads dnsmasq's lease file: "<expiry> <mac> <ip> <hostname
// or *> <client id or *>" per line. A missing file is no leases.
func readLeases(path string) map[netip.Addr]lease {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	out := map[netip.Addr]lease{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 4 {
			continue
		}
		mac, err := net.ParseMAC(fs[1])
		if err != nil {
			continue
		}
		ip, ok := clientIP(fs[2])
		if !ok {
			continue
		}
		l := lease{mac: mac.String()}
		if fs[3] != "*" {
			l.name = fs[3]
		}
		out[ip] = l
	}
	return out
}

// gatewayStatus is router mode for /v1/lan, or nil on a computer where it
// cannot run and is off.
func (s *Service) gatewayStatus(p *profile.Profile) *api.GatewayStatus {
	ok := gatewayAllowed()
	if !ok && !p.GatewayOn() {
		return nil
	}
	return &api.GatewayStatus{Supported: ok, Enabled: p.GatewayOn(), Interfaces: p.GatewayInterfaces(), DNSListen: p.GatewayDNS(), LANDNS: lanDNSForwarded()}
}

// SetGateway turns router mode on or off in the profile.
func (s *Service) SetGateway(req api.GatewaySet) (api.Change, error) {
	if req.Enabled && !gatewayAllowed() {
		return api.Change{}, errorf(api.CodeUnsupported, "router mode is for Linux routers (OpenWrt) running Linker as root; on a computer use enhanced mode", "gateway mode needs Linux and root")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if req.Enabled && p.TUN {
		return api.Change{}, errorf(api.CodeInvalid, "turn enhanced mode off first", "router mode and enhanced mode cannot both be on")
	}
	g := profile.Gateway{}
	if p.Gateway != nil {
		g = *p.Gateway
		g.Interfaces = slices.Clone(g.Interfaces)
		g.ExcludeMAC = slices.Clone(g.ExcludeMAC)
	}
	g.Enabled = req.Enabled
	if len(req.Interfaces) > 0 {
		g.Interfaces = slices.Clone(req.Interfaces)
	}
	p.Gateway = &g
	if !req.Enabled {
		return s.apply(p, req.DryRun, sum(api.SumGatewayOff, "router mode off: LAN devices are no longer captured"))
	}
	names := strings.Join(p.GatewayInterfaces(), ", ")
	return s.apply(p, req.DryRun, sum(api.SumGatewayOn, "router mode on: Linker captures every device on %s", "interfaces", names))
}

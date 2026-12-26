package singbox

import (
	"net/netip"
	"testing"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/compile"
)

// ruleAction is what the core's rules do with a connection that came in
// on inbound from src, once sniffed: the action of the first matching rule
// that decides (sniff and resolve go on to the next), as the router does;
// "final" when none does (the route's final outbound).
// The pre-match before the handshake cannot show this: it stops at the
// sniff rule, which comes before the gateway's.
func ruleAction(b *box.Box, inbound, inboundType, network, src, dst string) string {
	m := adapter.InboundContext{
		Inbound:     inbound,
		InboundType: inboundType,
		Network:     network,
		Source:      M.SocksaddrFromNetIP(netip.MustParseAddrPort(src)),
		Destination: M.SocksaddrFromNetIP(netip.MustParseAddrPort(dst)),
	}
	if m.Destination.Addr.Is4() {
		m.IPVersion = 4
	} else {
		m.IPVersion = 6
	}
	for _, r := range b.Router().Rules() {
		if r.Match(&m) && adapter.IsFinalAction(r.Action()) {
			return r.Action().Type()
		}
	}
	return "final"
}

// With the desktop gateway on, the core refuses connections from outside
// the private ranges on the TUN and the LAN DNS listeners only. The proxy
// port (Linker's own system proxy, a browser, a LAN device with allow_lan)
// is not affected (#367: every request on it was refused).
func TestLANGatewayRefusesOnlyPublicSourcesOnTheTUN(t *testing.T) {
	gw := &compile.LANGateway{DNS: []netip.Addr{netip.MustParseAddr("192.168.77.1")}, TUNName: "linker-test"}
	b, _ := unstartedBox(t, "tun: true\nallow_lan: true\n", compile.Options{TUNDNS: "127.0.0.1:53", LANGateway: gw})
	lanDNS := compile.TagLANDNSPrefix + "0"
	for _, k := range []struct {
		name, inbound, typ, network, src, dst string
		refused                               bool
	}{
		{"system proxy", compile.TagMixedIn, C.TypeMixed, N.NetworkTCP, "127.0.0.1:57340", "192.168.0.5:80", false},
		{"system proxy, public site", compile.TagMixedIn, C.TypeMixed, N.NetworkTCP, "127.0.0.1:57341", "1.1.1.1:443", false},
		{"LAN device on the proxy port", compile.TagMixedIn, C.TypeMixed, N.NetworkTCP, "192.168.0.20:50000", "1.1.1.1:443", false},
		{"proxy port over IPv6 loopback", compile.TagMixedIn, C.TypeMixed, N.NetworkTCP, "[::1]:50000", "1.1.1.1:443", false},
		{"LAN device through the TUN", compile.TagTUNIn, C.TypeTun, N.NetworkTCP, "192.168.0.20:50000", "1.1.1.1:443", false},
		{"this computer through the TUN", compile.TagTUNIn, C.TypeTun, N.NetworkUDP, "172.19.0.1:50000", "1.1.1.1:443", false},
		{"public source through the TUN", compile.TagTUNIn, C.TypeTun, N.NetworkTCP, "203.0.113.9:50000", "1.1.1.1:443", true},
		{"public source through the TUN, UDP", compile.TagTUNIn, C.TypeTun, N.NetworkUDP, "203.0.113.9:50000", "1.1.1.1:443", true},
		{"public source on the LAN DNS listener", lanDNS, C.TypeDirect, N.NetworkUDP, "203.0.113.9:50000", "192.168.77.1:53", true},
	} {
		got := ruleAction(b, k.inbound, k.typ, k.network, k.src, k.dst)
		if (got == C.RuleActionTypeReject) != k.refused {
			t.Errorf("%s (%s from %s): %s, refused should be %v", k.name, k.inbound, k.src, got, k.refused)
		}
	}
}

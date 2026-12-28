//go:build linux && !android

package singbox

import (
	"net"
	"net/netip"
	"testing"

	"github.com/sagernet/netlink"
	"golang.org/x/sys/unix"
)

func TestBestRouteLongestPrefix(t *testing.T) {
	cidr := func(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }
	routes := []netlink.Route{
		{Type: unix.RTN_UNICAST, LinkIndex: 2, Priority: 100},                           // default via wan0
		{Type: unix.RTN_UNICAST, LinkIndex: 3, Dst: cidr("10.16.0.0/16")},               // the VPN
		{Type: unix.RTN_UNICAST, LinkIndex: 4, Dst: cidr("10.16.0.0/16"), Priority: 50}, // same prefix, worse metric
		{Type: unix.RTN_BLACKHOLE, Dst: cidr("10.16.9.0/24")},
		{Type: unix.RTN_UNICAST, Dst: cidr("10.99.0.0/16"), MultiPath: []*netlink.NexthopInfo{{LinkIndex: 5}}},
	}
	for addr, want := range map[string]int{"10.16.1.2": 3, "10.16.9.9": 3, "8.8.8.8": 2, "10.99.1.1": 5} {
		if got, err := bestRoute(routes, netip.MustParseAddr(addr)); err != nil || got != want {
			t.Errorf("%s: %d (%v), want %d", addr, got, err, want)
		}
	}
	if _, err := bestRoute(routes[1:2], netip.MustParseAddr("8.8.8.8")); err == nil {
		t.Error("no route, but an answer")
	}
}

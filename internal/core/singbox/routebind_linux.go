//go:build linux && !android

package singbox

import (
	"errors"
	"net/netip"

	"github.com/sagernet/netlink"
	"golang.org/x/sys/unix"
)

// osRouteIndex finds the interface of the main table's longest route to a.
// Not the kernel's full lookup (RTM_GETROUTE): with enhanced mode on, the
// policy rules send an unmarked lookup to the TUN interface's table, so
// it would always answer Linker's own interface. The main table holds the
// routes the system has without Linker: a VPN's, the default one.
var osRouteIndex = func(a netip.Addr) (int, error) {
	family := netlink.FAMILY_V4
	if a.Is6() {
		family = netlink.FAMILY_V6
	}
	routes, err := netlink.RouteListFiltered(family, &netlink.Route{Table: unix.RT_TABLE_MAIN}, netlink.RT_FILTER_TABLE)
	if err != nil {
		return 0, err
	}
	return bestRoute(routes, a)
}

// bestRoute is the interface of the longest unicast route in routes that
// holds a; between equal prefixes the one with the lowest metric.
func bestRoute(routes []netlink.Route, a netip.Addr) (int, error) {
	index, bits, metric := 0, -1, 0
	for _, r := range routes {
		if r.Type != unix.RTN_UNICAST {
			continue
		}
		link := r.LinkIndex
		if link <= 0 && len(r.MultiPath) > 0 && r.MultiPath[0] != nil {
			link = r.MultiPath[0].LinkIndex
		}
		if link <= 0 {
			continue
		}
		n := 0 // a default route has no destination
		if r.Dst != nil {
			p, ok := netip.AddrFromSlice(r.Dst.IP)
			ones, _ := r.Dst.Mask.Size()
			if !ok || !netip.PrefixFrom(p.Unmap(), ones).Contains(a) {
				continue
			}
			n = ones
		}
		if n > bits || n == bits && r.Priority < metric {
			index, bits, metric = link, n, r.Priority
		}
	}
	if index == 0 {
		return 0, errors.New("no route")
	}
	return index, nil
}

//go:build darwin && !ios

package neighbor

import (
	"golang.org/x/net/route"
	"golang.org/x/sys/unix"
	"net"
	"net/netip"
)

func Read() ([]Entry, error) {
	var out []Entry
	for _, family := range []int{unix.AF_INET, unix.AF_INET6} {
		rib, err := route.FetchRIB(family, route.RIBType(unix.NET_RT_FLAGS), unix.RTF_LLINFO)
		if err != nil {
			return nil, err
		}
		messages, err := route.ParseRIB(route.RIBType(unix.NET_RT_FLAGS), rib)
		if err != nil {
			return nil, err
		}
		for _, message := range messages {
			m, ok := message.(*route.RouteMessage)
			if !ok || m.Flags&unix.RTF_REJECT != 0 || len(m.Addrs) <= unix.RTAX_GATEWAY {
				continue
			}
			link, ok := m.Addrs[unix.RTAX_GATEWAY].(*route.LinkAddr)
			if !ok {
				continue
			}
			var ip netip.Addr
			switch addr := m.Addrs[unix.RTAX_DST].(type) {
			case *route.Inet4Addr:
				ip = netip.AddrFrom4(addr.IP)
			case *route.Inet6Addr:
				ip = netip.AddrFrom16(addr.IP)
			default:
				continue
			}
			out = append(out, Entry{IP: ip, MAC: net.HardwareAddr(link.Addr).String(), Interface: m.Index})
		}
	}
	return out, nil
}

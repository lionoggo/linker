package singbox

import (
	"net/netip"

	"golang.org/x/sys/windows"
)

// osRouteIndex asks Windows for the interface with the best route to a
// (GetBestInterfaceEx).
var osRouteIndex = func(a netip.Addr) (int, error) {
	var sa windows.Sockaddr
	if a.Is4() {
		sa = &windows.SockaddrInet4{Addr: a.As4()}
	} else {
		sa = &windows.SockaddrInet6{Addr: a.As16()}
	}
	var index uint32
	if err := windows.GetBestInterfaceEx(sa, &index); err != nil {
		return 0, err
	}
	return int(index), nil
}

//go:build !darwin && !windows && (!linux || android)

package singbox

import "net/netip"

// osRouteIndex is nil where Linker does not read the routing table: the
// binder stays sing-box's own.
var osRouteIndex func(netip.Addr) (int, error)

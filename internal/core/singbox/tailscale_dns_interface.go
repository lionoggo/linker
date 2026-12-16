package singbox

import (
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/netaudit"
)

// This is conservative topology validation, not authenticated process ownership.
func validateTailscaleDNSInterface(route string, iface net.Interface, addresses []netip.Prefix, resolvers []netaudit.Resolver) error {
	if route != iface.Name || !strings.HasPrefix(iface.Name, "utun") || iface.Index <= 0 ||
		iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return errors.New("Tailscale DNS route is not an active tunnel interface")
	}
	tailnetAddress := false
	for _, p := range addresses {
		a := p.Addr()
		if netip.MustParsePrefix("100.64.0.0/10").Contains(a) ||
			netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(a) {
			tailnetAddress = true
		}
		if a == netip.MustParseAddr(compile.TUNIPv4Address) || a == netip.MustParseAddr(compile.TUNIPv6Address) {
			return errors.New("Tailscale DNS route points to Linker's interface")
		}
	}
	if !tailnetAddress {
		return errors.New("Tailscale DNS interface has no tailnet address")
	}
	for _, r := range resolvers {
		if slices.Contains(r.Servers, "100.100.100.100") && r.Interface != "" && r.Interface != iface.Name {
			return errors.New("Tailscale DNS route conflicts with scoped resolver")
		}
	}
	return nil
}

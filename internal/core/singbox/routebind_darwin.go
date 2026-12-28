package singbox

import (
	"context"
	"net/netip"
	"time"
)

// osRouteIndex asks the routing socket (RTM_GET) which interface the
// system sends traffic for a to.
var osRouteIndex = func(a netip.Addr) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	iface, err := tailscaleRouteInterface(ctx, a)
	if err != nil {
		return 0, err
	}
	return iface.Index, nil
}

package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
)

// This path receives only unresolved TCP/UDP domains that have already won a
// static DIRECT rule. DNS answers may change an IP predicate, but must not send
// the connection through the route matcher again.
type deferredTailscaleDirect struct {
	*tailscaleDirect
	resolve string
}

var _ dialer.ParallelNetworkDialer = (*deferredTailscaleDirect)(nil)

func (t *deferredTailscaleDirect) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) {
	return nil, errors.New("deferred Tailscale DIRECT requires a selected static route")
}

func (t *deferredTailscaleDirect) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errors.New("deferred Tailscale DIRECT requires a selected static route")
}

func (t *deferredTailscaleDirect) resolveRoute(ctx context.Context, network string, dest M.Socksaddr, previous []netip.Addr) (context.Context, []netip.Addr, dialer.ParallelNetworkDialer, error) {
	md := adapter.ContextFrom(ctx)
	manager := service.FromContext[adapter.OutboundManager](ctx)
	if md == nil || manager == nil || (network != N.NetworkTCP && network != N.NetworkUDP) ||
		!dest.IsDomain() || len(previous) != 0 ||
		md.Destination != dest || md.Network != network || len(md.DestinationAddresses) != 0 ||
		md.RouteOriginalDestination.IsValid() || md.RouteOutbound != t.Tag() ||
		len(md.OutboundChain) != 1 || md.OutboundChain[0] != t {
		return nil, nil, nil, errors.New("deferred Tailscale DIRECT requires an unresolved static route")
	}
	registered, ok := manager.Outbound(t.Tag())
	if !ok || registered != t {
		return nil, nil, nil, errors.New("deferred Tailscale DIRECT route is not registered")
	}
	ordinary, ok := manager.Outbound(profile.PolicyDirect)
	if !ok || ordinary.Type() != C.TypeDirect {
		return nil, nil, nil, errors.New("ordinary DIRECT outbound is unavailable")
	}
	direct, ok := ordinary.(dialer.ParallelNetworkDialer)
	if !ok {
		return nil, nil, nil, errors.New("ordinary DIRECT candidate dialing is unavailable")
	}
	router := service.FromContext[adapter.DNSRouter](ctx)
	if router == nil {
		return nil, nil, nil, errors.New("Tailscale DIRECT DNS router is unavailable")
	}
	options := adapter.DNSQueryOptions{}
	if t.resolve == compile.TailscaleResolveDirect {
		transports := service.FromContext[adapter.DNSTransportManager](ctx)
		if transports == nil {
			return nil, nil, nil, errors.New("Tailscale DIRECT DNS transport manager is unavailable")
		}
		options.Transport, ok = transports.Transport(compile.TagDNSDirect)
		if !ok {
			return nil, nil, nil, errors.New("Tailscale DIRECT default DNS transport is unavailable")
		}
		if options.Transport.Type() == compile.TypeTailscaleDNS {
			options.DisableCache = true
			options.DisableOptimisticCache = true
		}
	}
	addresses, err := router.Lookup(ctx, dest.Fqdn, options)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(addresses) == 0 || slices.ContainsFunc(addresses, func(ip netip.Addr) bool { return !ip.IsValid() }) {
		return nil, nil, nil, errors.New("Tailscale DIRECT DNS returned no usable address list")
	}
	ctx, chosen := adapter.ExtendContext(ctx)
	chosen.DestinationAddresses = addresses
	return ctx, addresses, direct, nil
}

func (t *deferredTailscaleDirect) DialParallelNetwork(ctx context.Context, network string, dest M.Socksaddr, previous []netip.Addr, strategy *C.NetworkStrategy, types, fallback []C.InterfaceType, delay time.Duration) (net.Conn, error) {
	ctx, addresses, direct, err := t.resolveRoute(ctx, network, dest, previous)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(addresses, isTailnetAddress) {
		return direct.DialParallelNetwork(ctx, network, dest, addresses, strategy, types, fallback, delay)
	}
	return N.DialSerial(ctx, t.tailscaleDirect, network, dest, addresses)
}

func (t *deferredTailscaleDirect) ListenSerialNetworkPacket(ctx context.Context, dest M.Socksaddr, previous []netip.Addr, strategy *C.NetworkStrategy, types, fallback []C.InterfaceType, delay time.Duration) (net.PacketConn, netip.Addr, error) {
	ctx, addresses, direct, err := t.resolveRoute(ctx, N.NetworkUDP, dest, previous)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	if slices.ContainsFunc(addresses, isTailnetAddress) {
		return N.ListenSerial(ctx, t.tailscaleDirect, dest, addresses)
	}
	conn, selected, err := direct.ListenSerialNetworkPacket(ctx, dest, addresses, strategy, types, fallback, delay)
	if err != nil {
		return nil, netip.Addr{}, err
	}
	if t.resolve == compile.TailscaleResolveDirect {
		return conn, selected, nil // ordinary default lookup had no pre-route hint
	}
	// The tracker runs before deferred resolution. Preserve the ordinary
	// DIRECT policy hint, not a claim that this unconnected socket dialed it.
	return &hintedPacketConn{PacketConn: conn, hint: addresses[0]}, selected, nil
}

type hintedPacketConn struct {
	net.PacketConn
	hint netip.Addr
}

func (c *hintedPacketConn) DestinationHint() netip.Addr { return c.hint }
func (c *hintedPacketConn) Upstream() any               { return c.PacketConn }

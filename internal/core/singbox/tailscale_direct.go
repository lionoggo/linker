package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
)

type tailscaleDirectOptions struct {
	Resolve string `json:"resolve,omitempty"`
}

type tailscaleDirect struct{ outbound.Adapter }

func newTailscaleDirect(_ context.Context, _ adapter.Router, _ log.ContextLogger, tag string, opt tailscaleDirectOptions) (adapter.Outbound, error) {
	bound := &tailscaleDirect{outbound.NewAdapter(compile.TypeTailscaleDirect, tag, []string{"tcp", "udp"}, []string{profile.PolicyDirect})}
	switch opt.Resolve {
	case "":
		return bound, nil
	case compile.TailscaleResolveDirect, compile.TailscaleResolvePolicy:
		return &deferredTailscaleDirect{tailscaleDirect: bound, resolve: opt.Resolve}, nil
	default:
		return nil, errors.New("unknown deferred Tailscale DIRECT resolver")
	}
}

func isTailnetAddress(a netip.Addr) bool {
	a = a.Unmap()
	return netip.MustParsePrefix("100.64.0.0/10").Contains(a) ||
		netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(a)
}

func (t *tailscaleDirect) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	return t.dialCandidate(ctx, network, dest, dialTailnet)
}

// The injected binder lets tests exercise the same candidate dispatch as the
// native socket path, without observing or connecting to an actual tailnet.
func (t *tailscaleDirect) dialCandidate(ctx context.Context, network string, dest M.Socksaddr, bind func(context.Context, string, netip.AddrPort) (net.Conn, error)) (net.Conn, error) {
	if !dest.IsIP() || (network != "tcp" && network != "udp") {
		return nil, errors.New("Tailscale direct requires a resolved tailnet TCP/UDP destination")
	}
	if isTailnetAddress(dest.Addr) {
		// Binding failure never retries this address through ordinary DIRECT.
		return bind(ctx, network, netip.AddrPortFrom(dest.Addr.Unmap(), dest.Port))
	}
	direct, md, err := t.mixedDirect(ctx, network, dest)
	if err != nil {
		return nil, err
	}
	if parallel, ok := direct.(dialer.ParallelNetworkDialer); ok {
		return parallel.DialParallelNetwork(ctx, network, dest, []netip.Addr{dest.Addr},
			md.NetworkStrategy, md.NetworkType, md.FallbackNetworkType, md.FallbackDelay)
	}
	return direct.DialContext(ctx, network, dest)
}

func (t *tailscaleDirect) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	return t.listenCandidate(ctx, dest, listenTailnet)
}

func (t *tailscaleDirect) listenCandidate(ctx context.Context, dest M.Socksaddr, bind func(context.Context, netip.Addr) (net.PacketConn, error)) (net.PacketConn, error) {
	if !dest.IsIP() {
		return nil, errors.New("Tailscale direct requires a resolved tailnet UDP destination")
	}
	if !isTailnetAddress(dest.Addr) {
		direct, md, err := t.mixedDirect(ctx, "udp", dest)
		if err != nil {
			return nil, err
		}
		var conn net.PacketConn
		selected := dest.Addr
		if parallel, ok := direct.(dialer.ParallelNetworkDialer); ok {
			conn, selected, err = parallel.ListenSerialNetworkPacket(ctx, dest, []netip.Addr{dest.Addr},
				md.NetworkStrategy, md.NetworkType, md.FallbackNetworkType, md.FallbackDelay)
		} else {
			conn, err = direct.ListenPacket(ctx, dest)
		}
		if err != nil {
			return nil, err
		}
		if !selected.IsValid() {
			selected = dest.Addr // literal destination, with no DNS lookup
		}
		if selected.Unmap() != dest.Addr.Unmap() {
			_ = conn.Close()
			return nil, errors.New("ordinary DIRECT selected an unrelated mixed-route address")
		}
		// The DIRECT dialer sees only this IP candidate, so it cannot resolve
		// the original domain again or choose a different tailnet address.
		return &selectedPacketConn{PacketConn: conn, destination: selected.Unmap()}, nil
	}
	conn, err := bind(ctx, dest.Addr.Unmap())
	if err != nil {
		return nil, err
	}
	return &tailnetPacketConn{PacketConn: conn, target: dest.Addr.Unmap()}, nil
}

// mixedDirect admits a non-tailnet address only while the compiler-generated
// static DIRECT route is dialing its resolved mixed candidate set. Router and
// ConnectionManager preserve this metadata through DialSerial/ListenSerial.
// Independent calls, group selections, aliases and unrelated IPs fail closed.
func (t *tailscaleDirect) mixedDirect(ctx context.Context, network string, dest M.Socksaddr) (adapter.Outbound, *adapter.InboundContext, error) {
	md := adapter.ContextFrom(ctx)
	if md == nil || t.Tag() == "" || md.Network != network || !md.Destination.IsDomain() ||
		md.Destination.Port != dest.Port || md.RouteOriginalDestination.IsValid() ||
		md.RouteOutbound != t.Tag() || len(md.OutboundChain) != 1 {
		return nil, nil, errors.New("non-tailnet destination requires a resolved static DIRECT mixed route")
	}
	selected := md.OutboundChain[0]
	if deferred, ok := selected.(*deferredTailscaleDirect); selected != t && (!ok || deferred.tailscaleDirect != t) {
		return nil, nil, errors.New("mixed route did not select the bound dialer")
	}
	var containsCandidate, containsTailnet bool
	for _, addr := range md.DestinationAddresses {
		if !addr.IsValid() {
			return nil, nil, errors.New("mixed DIRECT route contains an invalid address")
		}
		containsCandidate = containsCandidate || addr.Unmap() == dest.Addr.Unmap()
		containsTailnet = containsTailnet || isTailnetAddress(addr)
	}
	if !containsCandidate || !containsTailnet {
		return nil, nil, errors.New("non-tailnet destination is not a member of a mixed DIRECT candidate set")
	}
	manager := service.FromContext[adapter.OutboundManager](ctx)
	if manager == nil {
		return nil, nil, errors.New("ordinary DIRECT outbound is unavailable")
	}
	registered, ok := manager.Outbound(t.Tag())
	if !ok || registered != selected {
		return nil, nil, errors.New("mixed route did not select the registered tailnet outbound")
	}
	direct, ok := manager.Outbound(profile.PolicyDirect)
	if !ok || direct.Type() != C.TypeDirect {
		return nil, nil, errors.New("mixed DIRECT route requires the registered ordinary DIRECT outbound")
	}
	return direct, md, nil
}

// selectedPacketConn reports the successful non-tailnet candidate without
// imposing tailnet source or destination filtering on ordinary DIRECT traffic.
type selectedPacketConn struct {
	net.PacketConn
	destination netip.Addr
}

func (c *selectedPacketConn) DestinationAddr() netip.Addr { return c.destination.Unmap() }

type tailnetPacketConn struct {
	net.PacketConn
	target netip.Addr
}

func (c *tailnetPacketConn) DestinationAddr() netip.Addr { return c.target.Unmap() }

func (c *tailnetPacketConn) ReadFrom(b []byte) (int, net.Addr, error) {
	target := c.target.Unmap()
	for {
		n, addr, err := c.PacketConn.ReadFrom(b)
		if err != nil {
			return n, addr, err
		}
		udp, ok := addr.(*net.UDPAddr)
		if ok && udp != nil && udp.AddrPort().Addr().Unmap() == target {
			return n, addr, nil
		}
	}
}

func (c *tailnetPacketConn) WriteTo(b []byte, addr net.Addr) (int, error) {
	udp, ok := addr.(*net.UDPAddr)
	if !ok || udp == nil || udp.AddrPort().Addr().Unmap() != c.target {
		return 0, errors.New("Tailscale UDP packet destination changed")
	}
	return c.PacketConn.WriteTo(b, addr)
}

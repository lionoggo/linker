package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

type mixedDirectManager struct {
	adapter.OutboundManager
	direct adapter.Outbound
	tail   adapter.Outbound
}

func (m *mixedDirectManager) Outbound(tag string) (adapter.Outbound, bool) {
	if tag == "DIRECT" {
		return m.direct, m.direct != nil
	}
	if m.tail != nil && tag == m.tail.Tag() {
		return m.tail, true
	}
	return nil, false
}

type mixedPacketStub struct {
	net.PacketConn
	source net.Addr
	writes []net.Addr
	closed bool
}

func (c *mixedPacketStub) ReadFrom(b []byte) (int, net.Addr, error) {
	return copy(b, "packet"), c.source, nil
}

func (c *mixedPacketStub) WriteTo(b []byte, addr net.Addr) (int, error) {
	c.writes = append(c.writes, addr)
	return len(b), nil
}

func (c *mixedPacketStub) Close() error { c.closed = true; return nil }

type mixedDirectStub struct {
	outbound.Adapter
	calls  []M.Socksaddr
	fail   bool
	conn   net.Conn
	packet net.PacketConn
}

func (o *mixedDirectStub) DialContext(_ context.Context, _ string, dest M.Socksaddr) (net.Conn, error) {
	o.calls = append(o.calls, dest)
	if o.fail {
		return nil, errors.New("ordinary DIRECT candidate unavailable")
	}
	return o.conn, nil
}

func (o *mixedDirectStub) ListenPacket(_ context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	o.calls = append(o.calls, dest)
	if o.fail {
		return nil, errors.New("ordinary DIRECT candidate unavailable")
	}
	return o.packet, nil
}

// This stub implements the same network-policy interface as registered DIRECT.
// It rejects a lost strategy or a reintroduced full mixed candidate set.
type mixedPolicyDirect struct {
	mixedDirectStub
	t        *testing.T
	metadata *adapter.InboundContext
	selected *netip.Addr
}

func (o *mixedPolicyDirect) check(ctx context.Context, dest M.Socksaddr, addresses []netip.Addr, strategy *C.NetworkStrategy, types, fallbackTypes []C.InterfaceType, delay time.Duration) {
	o.t.Helper()
	md := adapter.ContextFrom(ctx)
	if md != o.metadata || strategy != md.NetworkStrategy ||
		!reflect.DeepEqual(types, md.NetworkType) || !reflect.DeepEqual(fallbackTypes, md.FallbackNetworkType) ||
		delay != md.FallbackDelay {
		o.t.Fatal("ordinary DIRECT lost its route context/network policy")
	}
	if !dest.IsIP() || isTailnetAddress(dest.Addr) || len(addresses) != 1 || addresses[0] != dest.Addr {
		o.t.Fatalf("ordinary DIRECT received unrelated candidates: %v / %v", dest, addresses)
	}
}

func (o *mixedPolicyDirect) DialParallelNetwork(ctx context.Context, network string, dest M.Socksaddr, addresses []netip.Addr, strategy *C.NetworkStrategy, types, fallbackTypes []C.InterfaceType, delay time.Duration) (net.Conn, error) {
	o.check(ctx, dest, addresses, strategy, types, fallbackTypes, delay)
	return o.mixedDirectStub.DialContext(ctx, network, dest)
}

func (o *mixedPolicyDirect) ListenSerialNetworkPacket(ctx context.Context, dest M.Socksaddr, addresses []netip.Addr, strategy *C.NetworkStrategy, types, fallbackTypes []C.InterfaceType, delay time.Duration) (net.PacketConn, netip.Addr, error) {
	o.check(ctx, dest, addresses, strategy, types, fallbackTypes, delay)
	conn, err := o.mixedDirectStub.ListenPacket(ctx, dest)
	selected := dest.Addr
	if o.selected != nil {
		selected = *o.selected
	}
	return conn, selected, err
}

// Only native binding is replaced. Candidate dispatch, admission checks and
// sing's DialSerial/ListenSerial all run their production implementations.
type mixedCandidateDialer struct {
	outbound *tailscaleDirect
	bound    []netip.Addr
	bindFail bool
	conn     net.Conn
	packet   net.PacketConn
}

func (d *mixedCandidateDialer) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	return d.outbound.dialCandidate(ctx, network, dest, func(_ context.Context, _ string, target netip.AddrPort) (net.Conn, error) {
		d.bound = append(d.bound, target.Addr())
		if d.bindFail {
			return nil, errors.New("verified tailnet binding unavailable")
		}
		return d.conn, nil
	})
}

func (d *mixedCandidateDialer) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	return d.outbound.listenCandidate(ctx, dest, func(_ context.Context, target netip.Addr) (net.PacketConn, error) {
		d.bound = append(d.bound, target)
		if d.bindFail {
			return nil, errors.New("verified tailnet binding unavailable")
		}
		return d.packet, nil
	})
}

func mixedRouteContext(t *testing.T, network string, addresses []netip.Addr) (context.Context, *adapter.InboundContext, *tailscaleDirect, *mixedPolicyDirect) {
	t.Helper()
	ob, err := newTailscaleDirect(context.Background(), nil, nil, "tailscale-direct-7", tailscaleDirectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	tail := ob.(*tailscaleDirect)
	strategy := C.NetworkStrategyHybrid
	md := &adapter.InboundContext{
		Network: network, Destination: M.ParseSocksaddrHostPort("peer.test", 443),
		RouteOutbound: tail.Tag(), OutboundChain: []adapter.Outbound{tail},
		DestinationAddresses: addresses, NetworkStrategy: &strategy,
		NetworkType:         []C.InterfaceType{C.InterfaceTypeWIFI},
		FallbackNetworkType: []C.InterfaceType{C.InterfaceTypeEthernet}, FallbackDelay: 123 * time.Millisecond,
	}
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	direct := &mixedPolicyDirect{
		mixedDirectStub: mixedDirectStub{
			Adapter: outbound.NewAdapter(C.TypeDirect, "DIRECT", []string{"tcp", "udp"}, nil),
			conn:    a, packet: &mixedPacketStub{source: &net.UDPAddr{IP: net.ParseIP("203.0.113.99"), Port: 5300}},
		},
		t: t, metadata: md,
	}
	ctx := service.ContextWith[adapter.OutboundManager](context.Background(), &mixedDirectManager{direct: direct, tail: tail})
	return adapter.WithContext(ctx, md), md, tail, direct
}

func TestTailnetMixedDialSerialDispatch(t *testing.T) {
	for _, network := range []string{"tcp", "udp"} {
		for _, tailFirst := range []bool{false, true} {
			public := netip.MustParseAddr("203.0.113.10")
			tailIP := netip.MustParseAddr("100.70.0.1")
			addresses := []netip.Addr{public, tailIP}
			if tailFirst {
				addresses = []netip.Addr{tailIP, public}
			}
			ctx, md, tail, direct := mixedRouteContext(t, network, addresses)
			d := &mixedCandidateDialer{outbound: tail, bindFail: true}
			conn, err := N.DialSerial(ctx, d, network, md.Destination, addresses)
			if err != nil || conn != direct.conn || len(direct.calls) != 1 || direct.calls[0].Addr != public {
				t.Fatalf("%s/tailFirst=%v: dispatch %v, %v, calls=%v", network, tailFirst, conn, err, direct.calls)
			}
			wantBound := 0
			if tailFirst {
				wantBound = 1
			}
			if len(d.bound) != wantBound {
				t.Fatalf("bound attempts=%v, want %d", d.bound, wantBound)
			}
		}
		addresses := []netip.Addr{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("100.70.0.1")}
		ctx, md, tail, direct := mixedRouteContext(t, network, addresses)
		direct.fail = true
		d := &mixedCandidateDialer{outbound: tail, conn: direct.conn}
		conn, err := N.DialSerial(ctx, d, network, md.Destination, addresses)
		if err != nil || conn != d.conn || len(direct.calls) != 1 || len(d.bound) != 1 {
			t.Fatalf("public failure did not advance to strict tailnet binding: %v, %v", conn, err)
		}
	}
}

func TestTailnetMixedListenSerialReportsSelectedAddress(t *testing.T) {
	public := netip.MustParseAddr("203.0.113.10")
	tailIP := netip.MustParseAddr("fd7a:115c:a1e0::1")
	for _, tailSuccess := range []bool{false, true} {
		addresses := []netip.Addr{tailIP, public}
		if tailSuccess {
			addresses = []netip.Addr{public, tailIP}
		}
		ctx, md, tail, direct := mixedRouteContext(t, "udp", addresses)
		direct.fail = tailSuccess
		d := &mixedCandidateDialer{outbound: tail, bindFail: !tailSuccess, packet: &mixedPacketStub{}}
		conn, selected, err := N.ListenSerial(ctx, d, md.Destination, addresses)
		if err != nil {
			t.Fatal(err)
		}
		want := public
		if tailSuccess {
			want = tailIP
		}
		reporter, ok := conn.(interface{ DestinationAddr() netip.Addr })
		if !ok || selected != want || reporter.DestinationAddr() != want {
			t.Fatalf("selected=%v, socket=%v, want %v", selected, conn, want)
		}
		if tailSuccess {
			if _, ok := conn.(*tailnetPacketConn); !ok {
				t.Fatal("tailnet socket lost source/destination filtering")
			}
		} else {
			if _, ok := conn.(*selectedPacketConn); !ok {
				t.Fatal("ordinary DIRECT socket lost its selected address")
			}
			// Ordinary DIRECT must not inherit the tailnet source filter.
			b := make([]byte, 16)
			if _, addr, err := conn.ReadFrom(b); err != nil || addr.(*net.UDPAddr).IP.String() != "203.0.113.99" {
				t.Fatalf("ordinary DIRECT source filtered: %v, %v", addr, err)
			}
			if _, err := conn.WriteTo(b, &net.UDPAddr{IP: net.ParseIP("203.0.113.99"), Port: 5300}); err != nil {
				t.Fatalf("ordinary DIRECT destination filtered: %v", err)
			}
		}
		if len(direct.calls) != 1 || direct.calls[0].Addr != public || len(d.bound) != 1 {
			t.Fatalf("wrong candidate dispatch: ordinary=%v bound=%v", direct.calls, d.bound)
		}
	}
}

func TestTailnetBindingFailureNeverDelegatesSameAddress(t *testing.T) {
	addresses := []netip.Addr{netip.MustParseAddr("100.70.0.1"), netip.MustParseAddr("fd7a:115c:a1e0::1")}
	for _, network := range []string{"tcp", "udp"} {
		ctx, md, tail, direct := mixedRouteContext(t, network, addresses)
		d := &mixedCandidateDialer{outbound: tail, bindFail: true}
		conn, err := N.DialSerial(ctx, d, network, md.Destination, addresses)
		if err == nil || conn != nil || len(d.bound) != 2 || len(direct.calls) != 0 {
			t.Fatalf("tailnet failure fell back: conn=%v err=%v bound=%v ordinary=%v", conn, err, d.bound, direct.calls)
		}
		if network == "udp" {
			d.bound = nil
			pc, _, err := N.ListenSerial(ctx, d, md.Destination, addresses)
			if err == nil || pc != nil || len(d.bound) != 2 || len(direct.calls) != 0 {
				t.Fatalf("tailnet packet failure fell back: %v, %v", pc, err)
			}
		}
	}
}

func TestTailnetMixedRejectsUnprovenPublicDestination(t *testing.T) {
	public := netip.MustParseAddr("203.0.113.10")
	addresses := []netip.Addr{public, netip.MustParseAddr("100.70.0.1")}
	for _, tc := range []struct {
		name   string
		change func(context.Context, *adapter.InboundContext, *tailscaleDirect) context.Context
	}{
		{"standalone", func(ctx context.Context, _ *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			return context.Background()
		}},
		{"public-only", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.DestinationAddresses = []netip.Addr{public}
			return ctx
		}},
		{"unresolved", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.DestinationAddresses = nil
			return ctx
		}},
		{"unrelated-candidate", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.DestinationAddresses = []netip.Addr{addresses[1], netip.MustParseAddr("203.0.113.11")}
			return ctx
		}},
		{"literal-origin", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.Destination = M.SocksaddrFrom(public, 443)
			return ctx
		}},
		{"different-port", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.Destination.Port++
			return ctx
		}},
		{"wrong-network", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.Network = "icmp"
			return ctx
		}},
		{"different-route", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.RouteOutbound = "Proxy"
			return ctx
		}},
		{"group-selection", func(ctx context.Context, md *adapter.InboundContext, tail *tailscaleDirect) context.Context {
			md.OutboundChain = append(md.OutboundChain, tail)
			return ctx
		}},
		{"same-tag-other-object", func(ctx context.Context, md *adapter.InboundContext, tail *tailscaleDirect) context.Context {
			other := *tail
			md.OutboundChain = []adapter.Outbound{&other}
			return ctx
		}},
		{"alias", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.RouteOriginalDestination = M.ParseSocksaddrHostPort("alias.test", 443)
			return ctx
		}},
		{"invalid-address", func(ctx context.Context, md *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			md.DestinationAddresses = append(md.DestinationAddresses, netip.Addr{})
			return ctx
		}},
		{"missing-DIRECT", func(ctx context.Context, _ *adapter.InboundContext, tail *tailscaleDirect) context.Context {
			return service.ContextWith[adapter.OutboundManager](ctx, &mixedDirectManager{tail: tail})
		}},
		{"wrong-DIRECT-type", func(ctx context.Context, _ *adapter.InboundContext, tail *tailscaleDirect) context.Context {
			return service.ContextWith[adapter.OutboundManager](ctx, &mixedDirectManager{tail: tail, direct: &mixedDirectStub{Adapter: outbound.NewAdapter(C.TypeTrojan, "DIRECT", nil, nil)}})
		}},
		{"unregistered-tailnet-outbound", func(ctx context.Context, _ *adapter.InboundContext, _ *tailscaleDirect) context.Context {
			manager := service.FromContext[adapter.OutboundManager](ctx).(*mixedDirectManager)
			return service.ContextWith[adapter.OutboundManager](ctx, &mixedDirectManager{direct: manager.direct})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, network := range []string{"tcp", "udp"} {
				ctx, md, tail, direct := mixedRouteContext(t, network, addresses)
				ctx = tc.change(ctx, md, tail)
				dest := M.SocksaddrFrom(public, 443)
				if conn, err := tail.DialContext(ctx, network, dest); err == nil || conn != nil {
					t.Fatalf("unproven %s destination accepted: %v, %v", network, conn, err)
				}
				if network == "udp" {
					if conn, err := tail.ListenPacket(ctx, dest); err == nil || conn != nil {
						t.Fatalf("unproven packet destination accepted: %v, %v", conn, err)
					}
				}
				if len(direct.calls) != 0 {
					t.Fatal("rejected destination reached ordinary DIRECT")
				}
			}
		})
	}
}

func TestTailnetPacketDestinationAddrUnmaps(t *testing.T) {
	mapped := netip.MustParseAddr("::ffff:100.70.0.1")
	for _, conn := range []interface{ DestinationAddr() netip.Addr }{
		&tailnetPacketConn{target: mapped},
		&selectedPacketConn{destination: mapped},
	} {
		if got := conn.DestinationAddr(); got != mapped.Unmap() {
			t.Fatalf("socket destination=%v, want %v", got, mapped.Unmap())
		}
	}
}

func TestTailnetMixedRejectsUnexpectedPacketSelection(t *testing.T) {
	public := netip.MustParseAddr("203.0.113.10")
	tailIP := netip.MustParseAddr("100.70.0.1")
	ctx, _, tail, direct := mixedRouteContext(t, "udp", []netip.Addr{public, tailIP})
	direct.selected = &tailIP
	conn, err := tail.ListenPacket(ctx, M.SocksaddrFrom(public, 443))
	if err == nil || conn != nil || !direct.packet.(*mixedPacketStub).closed {
		t.Fatalf("unexpected DIRECT selection accepted or leaked: %v, %v", conn, err)
	}
}

func TestTailnetMixedThroughBoxRouter(t *testing.T) {
	const host = "mixed-entry.test"
	const body = "mixed DIRECT reached loopback"
	var requests atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/mixed" {
			t.Errorf("unexpected backend path: %s", r.URL.Path)
		}
		w.Header().Set("Connection", "close")
		_, _ = io.WriteString(w, body)
	}))
	defer backend.Close()
	proxyPort := freePort(t)
	cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
tun: false
tun_preserve_tailscale: true
dns:
  direct: [udp://127.0.0.1:1]
  hosts:
    %s: [127.0.0.1, 100.70.0.1]
rules:
  - DOMAIN,%s,DIRECT
  - MATCH,REJECT
`, proxyPort, host, host), compile.Options{Platform: compile.PlatformDarwin})
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start real Box: %v", err)
	}
	defer c.Stop()

	// HostEntry.IPv4 and DNSResponseAddresses preserve record order. The DNS
	// client only concatenates the IPv4/IPv6 lists, so these two A records
	// retain loopback first. Verify both wire answers and the exact Lookup
	// path used by Router.actionResolve before any connection is attempted.
	wantAddresses := []string{"127.0.0.1", "100.70.0.1"}
	if got := answers(t, c, host, "A"); !reflect.DeepEqual(got, wantAddresses) {
		t.Fatalf("unsafe DNS candidate order: %v, want %v; no proxy request sent", got, wantAddresses)
	}
	dnsRouter := service.FromContext[adapter.DNSRouter](c.ctx)
	resolved, err := dnsRouter.Lookup(context.Background(), host, adapter.DNSQueryOptions{})
	if err != nil || len(resolved) != 2 || resolved[0].String() != wantAddresses[0] || resolved[1].String() != wantAddresses[1] {
		t.Fatalf("unsafe Router Lookup order: %v, %v; no proxy request sent", resolved, err)
	}
	ob, ok := c.box.Outbound().Outbound(compile.TagTailscaleDirect)
	if !ok || ob.Type() != compile.TypeTailscaleDirect {
		t.Fatal("compiler did not register the real tailnet outbound")
	}
	// The real Router must use ConnectionManager -> DialSerial, with the
	// successful loopback candidate first; no parallel tailnet dial is safe.
	if _, ok := ob.(adapter.ConnectionHandler); ok {
		t.Fatal("tailnet outbound bypasses the ConnectionManager path")
	}
	if _, ok := ob.(dialer.ParallelNetworkDialer); ok {
		t.Fatal("tailnet outbound would use parallel network dialing")
	}
	if _, ok := ob.(N.ParallelDialer); ok {
		t.Fatal("tailnet outbound would use parallel candidate dialing")
	}

	proxyURL, err := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxyPort))
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	response, err := client.Get(fmt.Sprintf("http://%s:%d/mixed", host, mustPort(t, backend.URL)))
	if err != nil {
		t.Fatalf("real mixed proxy request: %v", err)
	}
	payload, readErr := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if readErr != nil || response.StatusCode != http.StatusOK || string(payload) != body || requests.Load() != 1 {
		t.Fatalf("backend response: status=%d body=%q read=%v requests=%d",
			response.StatusCode, payload, readErr, requests.Load())
	}

	connection := waitConn(t, c, host, func(conn core.Connection) bool { return conn.DestIP != "" })
	if connection.DestIP != "127.0.0.1" || !reflect.DeepEqual(connection.Chain, []string{"DIRECT"}) ||
		connection.Error != "" || connection.ErrorCode != "" {
		t.Fatalf("real connection API lost selected DIRECT identity/address: %+v", connection)
	}
	// API normalization alone could hide an ordinary DIRECT route. Confirm
	// the same production tracker was created for the registered tailnet
	// outbound, proving Router-generated metadata passed mixedDirect's checks.
	for _, tracked := range append(c.totals.Connections(), c.totals.ClosedConnections()...) {
		if tracked.ID.String() != connection.ID {
			continue
		}
		if tracked.OutboundType != compile.TypeTailscaleDirect ||
			!reflect.DeepEqual(tracked.Chain, []string{compile.TagTailscaleDirect}) {
			t.Fatalf("request did not traverse the real tailnet outbound: type=%q chain=%v",
				tracked.OutboundType, tracked.Chain)
		}
		return
	}
	t.Fatal("real connection tracker was not found")
}

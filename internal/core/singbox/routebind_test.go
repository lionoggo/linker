package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/common/x/list"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

type fakeFinder struct{ ifaces []control.Interface }

func (f *fakeFinder) Update() error                   { return nil }
func (f *fakeFinder) Interfaces() []control.Interface { return f.ifaces }
func (f *fakeFinder) ByName(name string) (*control.Interface, error) {
	for i := range f.ifaces {
		if f.ifaces[i].Name == name {
			return &f.ifaces[i], nil
		}
	}
	return nil, errors.New("no such interface")
}
func (f *fakeFinder) ByIndex(index int) (*control.Interface, error) {
	for i := range f.ifaces {
		if f.ifaces[i].Index == index {
			return &f.ifaces[i], nil
		}
	}
	return nil, errors.New("no such interface")
}
func (f *fakeFinder) ByAddr(addr netip.Addr) (*control.Interface, error) {
	for i := range f.ifaces {
		for _, p := range f.ifaces[i].Addresses {
			if p.Contains(addr) {
				return &f.ifaces[i], nil
			}
		}
	}
	return nil, errors.New("no interface for the address")
}
func (f *fakeFinder) RegisterInterfaceUpdateCallback(control.InterfaceUpdateCallback) *list.Element[control.InterfaceUpdateCallback] {
	return nil
}
func (f *fakeFinder) UnregisterInterfaceUpdateCallback(*list.Element[control.InterfaceUpdateCallback]) {
}

type fakeMonitor struct {
	tun.DefaultInterfaceMonitor
	def  *control.Interface
	mine []string
}

func (m *fakeMonitor) DefaultInterface() *control.Interface { return m.def }
func (m *fakeMonitor) MyInterfaces() []string               { return m.mine }

type fakeNetwork struct {
	adapter.NetworkManager
	finder  *fakeFinder
	monitor *fakeMonitor
}

func (n *fakeNetwork) InterfaceFinder() control.InterfaceFinder      { return n.finder }
func (n *fakeNetwork) InterfaceMonitor() tun.DefaultInterfaceMonitor { return n.monitor }

func iface(index int, name string, prefixes ...string) control.Interface {
	i := control.Interface{Index: index, Name: name, Flags: net.FlagUp}
	for _, p := range prefixes {
		i.Addresses = append(i.Addresses, netip.MustParsePrefix(p))
	}
	return i
}

// A Mac on Wi-Fi (en0), with Tunnelblick's utun5 (its own address
// 10.8.0.2/24, routes pushed for 10.16.0.0/16) and Linker's TUN utun9.
func vpnLaptop() *fakeNetwork {
	finder := &fakeFinder{ifaces: []control.Interface{
		iface(4, "en0", "192.168.1.20/24"),
		iface(12, "utun5", "10.8.0.2/24"),
		iface(20, "utun9", core.TUNIPv4Address+"/30"),
		iface(21, "wintun", core.TUNIPv4Address+"/30"), // Linker's TUN known only by its address
		{Index: 22, Name: "utun7"},                     // down
		iface(1, "lo0", "127.0.0.1/8"),
	}}
	finder.ifaces[5].Flags |= net.FlagLoopback
	return &fakeNetwork{finder: finder, monitor: &fakeMonitor{def: &finder.ifaces[0], mine: []string{"utun9"}}}
}

// TestBindTargetFollowsRoutes (#445): sing-box's own binder pins a DIRECT
// socket to 10.16.1.2 to en0, because no interface's subnet holds it, so
// the connection times out while the system routes it through the VPN.
// The route-following binder asks the routing table and binds to the
// VPN's interface, and keeps every other case as before.
func TestBindTargetFollowsRoutes(t *testing.T) {
	routes := map[netip.Addr]int{
		netip.MustParseAddr("10.16.1.2"):     12, // the VPN
		netip.MustParseAddr("1.1.1.1"):       20, // into Linker's TUN (enhanced mode's routes)
		netip.MustParseAddr("8.8.8.8"):       4,  // the default route
		netip.MustParseAddr("9.9.9.9"):       21, // into Linker's TUN, by address
		netip.MustParseAddr("10.17.0.1"):     22, // an interface that is down
		netip.MustParseAddr("10.18.0.1"):     99, // an interface that is gone
		netip.MustParseAddr("100.101.102.3"): 12,
	}
	lookups := 0
	lookup := func(a netip.Addr) (int, error) {
		lookups++
		if i, ok := routes[a]; ok {
			return i, nil
		}
		return 0, errors.New("no route")
	}
	n := &routeNetwork{NetworkManager: vpnLaptop(), lookup: lookup}
	for _, tc := range []struct{ addr, want string }{
		{"10.16.1.2:443", "utun5"},
		{"[::ffff:10.16.1.2]:443", "utun5"},
		{"100.101.102.3:22", "utun5"},
		{"192.168.1.1:80", "en0"}, // on-link, as before
		{"10.8.0.1:53", "utun5"},  // the VPN's own subnet, as before
		{"1.1.1.1:443", "en0"},    // never back into the TUN
		{"9.9.9.9:443", "en0"},
		{"8.8.8.8:53", "en0"},
		{"10.17.0.1:80", "en0"},
		{"10.18.0.1:80", "en0"},
		{"203.0.113.9:80", "en0"}, // no answer: as before
		{"example.com:443", "en0"},
	} {
		name, index, err := n.bindTarget("tcp", tc.addr)
		if err != nil || name != tc.want {
			t.Errorf("%s: bound to %q (%d, %v), want %s", tc.addr, name, index, err, tc.want)
		}
	}
	before := lookups
	if name, _, _ := n.bindTarget("tcp", "10.16.1.2:22"); name != "utun5" || lookups != before {
		t.Errorf("the route answer is reused for %s: %q, %d lookups", routeTTL, name, lookups-before)
	}

	// Without a route answer the binder is sing-box's: this is what
	// enhanced mode did before.
	plain := &routeNetwork{NetworkManager: vpnLaptop(), lookup: func(netip.Addr) (int, error) { return 0, errors.New("unsupported") }}
	if name, _, _ := plain.bindTarget("tcp", "10.16.1.2:443"); name != "en0" {
		t.Errorf("no routing table: bound to %q, want en0", name)
	}
	noDefault := &routeNetwork{NetworkManager: &fakeNetwork{finder: &fakeFinder{}, monitor: &fakeMonitor{}}, lookup: lookup}
	if _, _, err := noDefault.bindTarget("tcp", "8.8.8.8:53"); !errors.Is(err, tun.ErrNoRoute) {
		t.Errorf("no default interface: %v, want ErrNoRoute", err)
	}
	if n.AutoDetectInterfaceFunc() == nil {
		t.Error("no binder")
	}
}

// TestFollowRoutesOverlaysOnlyTheNetworkManager: the outbound and DNS
// servers built with followRoutes see the wrapped NetworkManager and the
// box's other services, including ones registered later; the box's own
// registry is left alone.
func TestFollowRoutesOverlaysOnlyTheNetworkManager(t *testing.T) {
	if osRouteIndex == nil {
		t.Skip("no routing table on this system")
	}
	ctx := service.ContextWithDefaultRegistry(context.Background())
	if got := followRoutes(ctx); got != ctx {
		t.Error("wrapped a context without a NetworkManager")
	}
	nm := vpnLaptop()
	service.MustRegister[adapter.NetworkManager](ctx, nm)
	wrapped := followRoutes(ctx)
	rn, ok := service.FromContext[adapter.NetworkManager](wrapped).(*routeNetwork)
	if !ok || rn.NetworkManager != nm {
		t.Fatalf("wrapped context has %T", service.FromContext[adapter.NetworkManager](wrapped))
	}
	if service.FromContext[adapter.NetworkManager](ctx) != nm {
		t.Error("the box's own registry changed")
	}
	type later struct{ n int }
	service.MustRegister[*later](ctx, &later{7})
	if got := service.FromContext[*later](wrapped); got == nil || got.n != 7 {
		t.Error("a service registered later is not seen")
	}
	if _, ok := service.FromContext[adapter.NetworkManager](service.ExtendContext(wrapped)).(*routeNetwork); !ok {
		t.Error("a cloned registry lost the wrapper")
	}
}

// TestOSRouteIndexAnswers asks this system's routing table for real (no
// traffic is sent): the answer must name an existing interface, and the
// binder never picks Linker's own TUN interface. On a Mac with Linker's
// enhanced mode on, 8.8.8.8 is routed to its utun (sing-tun's split routes)
// and the binder keeps the default interface; on a machine without a
// default route there is nothing to check.
func TestOSRouteIndexAnswers(t *testing.T) {
	if osRouteIndex == nil {
		t.Skip("no routing table on this system")
	}
	for _, addr := range []string{"8.8.8.8", "192.168.1.1", "10.16.1.2"} {
		index, err := osRouteIndex(netip.MustParseAddr(addr))
		if err != nil {
			t.Logf("%s: no route (%v)", addr, err)
			continue
		}
		ni, err := net.InterfaceByIndex(index)
		if err != nil {
			t.Errorf("%s: route names interface %d, which does not exist: %v", addr, index, err)
			continue
		}
		ci := &control.Interface{Index: ni.Index, Name: ni.Name, Flags: ni.Flags}
		if as, err := ni.Addrs(); err == nil {
			for _, a := range as {
				if p, err := netip.ParsePrefix(a.String()); err == nil {
					ci.Addresses = append(ci.Addresses, p)
				}
			}
		}
		bound := routeTarget(ci, nil, nil)
		t.Logf("%s: routed to %s (index %d); bind to it: %v", addr, ni.Name, index, bound)
		for _, p := range ci.Addresses {
			if p.Addr() == netip.MustParseAddr(core.TUNIPv4Address) && bound {
				t.Errorf("%s: would bind to Linker's TUN interface %s", addr, ni.Name)
			}
		}
	}
}

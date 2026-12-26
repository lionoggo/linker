package singbox

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common"
	"github.com/sagernet/sing/common/control"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

// With route.auto_detect_interface (enhanced and gateway mode), sing-box
// binds every DIRECT socket to the interface whose own subnet holds the
// destination, or else to the default interface, so nothing loops back
// into the TUN interface. A destination the system routes through another
// interface is then unreachable: a corporate VPN's utun with routes pushed
// for 10.16.0.0/16 (#445), a tailnet, any route more specific than the
// default. followRoutes gives the DIRECT outbound and the DNS servers that
// dial directly a binder that asks the system's routing table first and
// binds to the interface it names, unless that is Linker's own TUN
// interface: then, as before, the default interface. Where the table
// cannot be read, nothing changes.

// routeTTL is how long a route answer is reused: a dial per connection
// would otherwise ask the kernel each time. A VPN connecting or dropping is
// seen within it.
const routeTTL = 2 * time.Second

// routeCacheSize bounds the cache; it is emptied when full.
const routeCacheSize = 4096

// followRoutes returns ctx with the box's NetworkManager wrapped in one
// whose interface binder follows the system's routes (routeNetwork). It
// leaves ctx alone where there is nothing to wrap: no network manager, a
// platform that binds sockets itself (the phones' VPN), or no way to read
// routes on this system.
func followRoutes(ctx context.Context) context.Context {
	nm := service.FromContext[adapter.NetworkManager](ctx)
	registry := service.RegistryFromContext(ctx)
	if nm == nil || registry == nil || osRouteIndex == nil ||
		service.FromContext[adapter.PlatformInterface](ctx) != nil {
		return ctx
	}
	network := &routeNetwork{NetworkManager: nm, lookup: osRouteIndex}
	return service.ContextWithRegistry(ctx, &overlayRegistry{Registry: registry, network: network})
}

// overlayRegistry answers the NetworkManager with its own and everything
// else from the box's registry, live: a service registered later is seen.
type overlayRegistry struct {
	service.Registry
	network adapter.NetworkManager
}

var networkManagerKey any = common.DefaultValue[*adapter.NetworkManager]()

func (r *overlayRegistry) Get(serviceType any) any {
	if serviceType == networkManagerKey {
		return r.network
	}
	return r.Registry.Get(serviceType)
}

func (r *overlayRegistry) Clone() service.Registry {
	return &overlayRegistry{Registry: r.Registry.Clone(), network: r.network}
}

// routeNetwork is the box's NetworkManager with a binder that follows the
// system's routes.
type routeNetwork struct {
	adapter.NetworkManager
	lookup func(netip.Addr) (int, error) // the interface index the system routes an address to

	mu    sync.Mutex
	cache map[netip.Addr]routeEntry
}

type routeEntry struct {
	index int // 0: no other interface to bind to
	until time.Time
}

func (n *routeNetwork) AutoDetectInterfaceFunc() control.Func {
	if n.InterfaceMonitor() == nil {
		return n.NetworkManager.AutoDetectInterfaceFunc()
	}
	return control.BindToInterfaceFunc(n.InterfaceFinder(), n.bindTarget)
}

// bindTarget is the interface a socket to address is bound to: the one
// whose subnet holds it, else the one the system routes it to (when that
// is not Linker's TUN interface), else the default interface.
func (n *routeNetwork) bindTarget(_ string, address string) (string, int, error) {
	finder := n.InterfaceFinder()
	remote := M.ParseSocksaddr(address).Addr.Unmap()
	if remote.IsValid() {
		if iif, err := finder.ByAddr(remote); err == nil {
			return iif.Name, iif.Index, nil
		}
		if iif := n.routed(remote); iif != nil {
			return iif.Name, iif.Index, nil
		}
	}
	def := n.InterfaceMonitor().DefaultInterface()
	if def == nil {
		return "", -1, tun.ErrNoRoute
	}
	return def.Name, def.Index, nil
}

// routed is the interface the system routes remote to, or nil when that is
// the default interface, Linker's own TUN interface, or not known.
func (n *routeNetwork) routed(remote netip.Addr) *control.Interface {
	if !remote.IsGlobalUnicast() && !remote.IsLinkLocalUnicast() {
		return nil
	}
	now := time.Now()
	n.mu.Lock()
	e, ok := n.cache[remote]
	n.mu.Unlock()
	if !ok || !now.Before(e.until) {
		e = routeEntry{until: now.Add(routeTTL)}
		if index, err := n.lookup(remote); err == nil {
			e.index = index
		}
		n.mu.Lock()
		if n.cache == nil || len(n.cache) >= routeCacheSize {
			n.cache = make(map[netip.Addr]routeEntry)
		}
		n.cache[remote] = e
		n.mu.Unlock()
	}
	if e.index <= 0 {
		return nil
	}
	monitor := n.InterfaceMonitor()
	iif, err := n.InterfaceFinder().ByIndex(e.index)
	if err != nil {
		// An interface that came up since the finder last looked (a VPN
		// connecting): read it again, once.
		_ = n.InterfaceFinder().Update()
		if iif, err = n.InterfaceFinder().ByIndex(e.index); err != nil {
			return nil
		}
	}
	if !routeTarget(iif, monitor.DefaultInterface(), monitor.MyInterfaces()) {
		return nil
	}
	return iif
}

// routeTarget reports whether a socket is bound to iif, the interface the
// system routes its destination to, rather than to def, the default one.
// Never to Linker's TUN interface (by the name the TUN registered, or by
// its address, which is what identifies it on Windows): a socket bound to
// it would loop back into this core.
func routeTarget(iif, def *control.Interface, mine []string) bool {
	if iif == nil || iif.Index <= 0 || iif.Flags&net.FlagUp == 0 || iif.Flags&net.FlagLoopback != 0 {
		return false
	}
	if def != nil && def.Index == iif.Index {
		return false // what sing-box binds to anyway
	}
	if slices.Contains(mine, iif.Name) {
		return false
	}
	tun4, tun6 := netip.MustParseAddr(core.TUNIPv4Address), netip.MustParseAddr(core.TUNIPv6Address)
	for _, p := range iif.Addresses {
		if a := p.Addr().Unmap(); a == tun4 || a == tun6 {
			return false
		}
	}
	return true
}

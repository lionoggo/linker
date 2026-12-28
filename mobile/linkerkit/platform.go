package linkerkit

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"sync"

	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	"github.com/sagernet/sing/common/x/list"
)

// Platform is what the system VPN does for the core: the iOS Packet
// Tunnel (Swift) or the Android VpnService (Kotlin). It is one interface
// for both, with methods a platform does not need answering "no", because
// gomobile cannot check a Swift or Kotlin object for a second interface.
// Structured values cross the boundary as JSON so the bound API stays
// small.
type Platform interface {
	// OpenTun creates the tunnel described by optionsJSON (a TunOptions)
	// and returns its file descriptor. iOS: setTunnelNetworkSettings, then
	// the utun fd (UtunFileDescriptor finds it when the packet flow does
	// not expose it). Android: VpnService.Builder ... establish(), then
	// detachFd().
	OpenTun(optionsJSON string) (int32, error)
	// ProtectsSockets reports whether the core's own sockets must be kept
	// out of the tunnel with Protect: true on Android, false on iOS (the
	// extension's sockets never enter its tunnel).
	ProtectsSockets() bool
	// Protect keeps the socket fd out of the tunnel
	// (VpnService.protect). Only called when ProtectsSockets is true.
	Protect(fd int32) error
	// StartDefaultInterfaceMonitor reports the default (physical) network
	// to l now and whenever it changes (NWPathMonitor; ConnectivityManager
	// callbacks), until CloseDefaultInterfaceMonitor.
	StartDefaultInterfaceMonitor(l InterfaceListener) error
	CloseDefaultInterfaceMonitor(l InterfaceListener) error
	// IncludeAllNetworks is NETunnelProviderProtocol.includeAllNetworks
	// (iOS); false on Android.
	IncludeAllNetworks() bool
	// WiFiJSON returns {"ssid": "...", "bssid": "..."} of the current
	// Wi-Fi network, or "" when not on Wi-Fi or not allowed to know.
	WiFiJSON() string
	// FindsConnectionOwners reports whether ConnectionOwnerJSON works:
	// true on Android 10+, false on iOS.
	FindsConnectionOwners() bool
	// ConnectionOwnerJSON names the app behind a connection (Android:
	// ConnectivityManager.getConnectionOwnerUid, then the package names
	// for that uid) as {"uid": 10123, "package_names": ["org.telegram.messenger"]}.
	// ipProtocol is 6 (TCP) or 17 (UDP).
	ConnectionOwnerJSON(ipProtocol int32, srcAddr string, srcPort int32, dstAddr string, dstPort int32) (string, error)
}

// InterfaceListener is told about the default network. The Swift or
// Kotlin side calls it; Go implements it.
type InterfaceListener interface {
	// UpdateDefaultInterface: name is the interface (en0, pdp_ip0, wlan0,
	// rmnet0), or "" when there is no network.
	UpdateDefaultInterface(name string, expensive, constrained bool)
	// UpdateDNSServers: the default network's DNS servers, as a JSON
	// array of addresses (["192.168.1.1", "fe80::1%wlan0"]). Android: from
	// LinkProperties.getDnsServers, as Go cannot read the system's
	// resolvers there; Linker's "local" DNS server asks these. iOS need not
	// call it (Go asks the system's resolver there).
	UpdateDNSServers(serversJSON string)
}

// TunOptions is OpenTun's JSON: what NEPacketTunnelNetworkSettings or
// VpnService.Builder needs. Empty route lists with AutoRoute mean the
// default route. The package lists are Android's per-app VPN
// (addAllowedApplication, addDisallowedApplication); iOS never gets them.
type TunOptions struct {
	MTU           uint32   `json:"mtu"`
	Inet4Address  []string `json:"inet4_address"`
	Inet6Address  []string `json:"inet6_address,omitempty"`
	AutoRoute     bool     `json:"auto_route"`
	Inet4Routes   []string `json:"inet4_routes,omitempty"`
	Inet6Routes   []string `json:"inet6_routes,omitempty"`
	Inet4Excludes []string `json:"inet4_route_excludes,omitempty"`
	Inet6Excludes []string `json:"inet6_route_excludes,omitempty"`
	DNSServers    []string `json:"dns_servers,omitempty"`
	// IncludePackages and ExcludePackages: Android only.
	IncludePackages []string `json:"include_packages,omitempty"`
	ExcludePackages []string `json:"exclude_packages,omitempty"`
}

func prefixStrings(ps []netip.Prefix) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.String())
	}
	return out
}

func tunOptionsFor(o *tun.Options) (TunOptions, error) {
	t := TunOptions{
		MTU:             o.MTU,
		Inet4Address:    prefixStrings(o.Inet4Address),
		Inet6Address:    prefixStrings(o.Inet6Address),
		AutoRoute:       o.AutoRoute,
		Inet4Routes:     prefixStrings(o.Inet4RouteAddress),
		Inet6Routes:     prefixStrings(o.Inet6RouteAddress),
		Inet4Excludes:   prefixStrings(o.Inet4RouteExcludeAddress),
		Inet6Excludes:   prefixStrings(o.Inet6RouteExcludeAddress),
		IncludePackages: o.IncludePackage,
		ExcludePackages: o.ExcludePackage,
	}
	dns, err := o.DNSServerAddress()
	if err != nil {
		return t, err
	}
	for _, a := range dns {
		t.DNSServers = append(t.DNSServers, a.String())
	}
	return t, nil
}

// platform adapts a Platform to sing-box. Its shape follows sing-box's
// own clients (experimental/libbox, GPL-3.0-or-later), cut down to what a
// phone VPN needs.
type platform struct {
	p              Platform
	networkManager adapter.NetworkManager
	tunName        string
	tunAddrs       []netip.Addr
	mu             sync.Mutex
	defIface       *control.Interface
	expensive      bool
	constrained    bool
	dnsServers     []netip.AddrPort
}

var (
	_ adapter.PlatformInterface = (*platform)(nil)
	_ singbox.LocalDNS          = (*platform)(nil)
)

// AnswersLocalDNS implements singbox.LocalDNS: on Android (the platform
// that protects sockets) the "local" DNS server asks the network's DNS
// servers the app reports; elsewhere Go's resolver works.
func (w *platform) AnswersLocalDNS() bool { return w.p.ProtectsSockets() }

// LocalDNSServers implements singbox.LocalDNS.
func (w *platform) LocalDNSServers() []netip.AddrPort {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]netip.AddrPort(nil), w.dnsServers...)
}

func newPlatform(p Platform) *platform { return &platform{p: p} }

func (w *platform) Initialize(nm adapter.NetworkManager) error {
	w.networkManager = nm
	return nil
}

// Android protects the core's sockets from its own VPN; iOS needs nothing.
func (w *platform) UsePlatformAutoDetectInterfaceControl() bool { return w.p.ProtectsSockets() }
func (w *platform) AutoDetectInterfaceControl(fd int) error     { return w.p.Protect(int32(fd)) }

func (w *platform) UsePlatformInterface() bool { return true }

func (w *platform) OpenInterface(o *tun.Options, _ option.TunPlatformOptions) (tun.Tun, error) {
	if len(o.IncludeUID) > 0 || len(o.ExcludeUID) > 0 || len(o.IncludeAndroidUser) > 0 {
		return nil, E.New("per-user tunnel options are not supported here")
	}
	to, err := tunOptionsFor(o)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(to)
	if err != nil {
		return nil, err
	}
	fd, err := w.p.OpenTun(string(b))
	if err != nil {
		return nil, err
	}
	if fd < 0 {
		return nil, E.New("no tunnel file descriptor")
	}
	if o.Name, err = tunName(fd); err != nil {
		return nil, E.Cause(err, "query tun name")
	}
	o.InterfaceMonitor.RegisterMyInterface(o.Name)
	dupFd, err := dupFD(int(fd))
	if err != nil {
		return nil, E.Cause(err, "dup tun file descriptor")
	}
	o.FileDescriptor = dupFd
	w.mu.Lock()
	w.tunName = o.Name
	w.tunAddrs = w.tunAddrs[:0]
	for _, p := range append(append([]netip.Prefix{}, o.Inet4Address...), o.Inet6Address...) {
		w.tunAddrs = append(w.tunAddrs, p.Addr())
	}
	w.mu.Unlock()
	return tun.New(*o)
}

func (w *platform) ProcessPlatformOptions(option.TunPlatformOptions) error { return nil }

func (w *platform) MyInterfaceAddress() []netip.Addr {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]netip.Addr(nil), w.tunAddrs...)
}

func (w *platform) UsePlatformDefaultInterfaceMonitor() bool { return true }

func (w *platform) CreateDefaultInterfaceMonitor(l logger.Logger) tun.DefaultInterfaceMonitor {
	return &monitor{platform: w, logger: l}
}

// Go's own interface list works in a Network Extension and in a
// VpnService (Android 11+ restricts netlink, but sing-box reads it with the
// app's permissions).
func (w *platform) UsePlatformNetworkInterfaces() bool { return false }
func (w *platform) NetworkInterfaces() ([]adapter.NetworkInterface, error) {
	return nil, errUnsupported
}

func (w *platform) UnderNetworkExtension() bool              { return true }
func (w *platform) NetworkExtensionIncludeAllNetworks() bool { return w.p.IncludeAllNetworks() }
func (w *platform) ClearDNSCache()                           {}
func (w *platform) RequestPermissionForWIFIState() error     { return nil }
func (w *platform) UsePlatformWIFIMonitor() bool             { return true }

func (w *platform) ReadWIFIState(context.Context) adapter.WIFIState {
	var s struct{ SSID, BSSID string }
	if j := w.p.WiFiJSON(); j != "" {
		_ = json.Unmarshal([]byte(j), &s)
	}
	return adapter.WIFIState{SSID: s.SSID, BSSID: s.BSSID}
}

func (w *platform) UsePlatformConnectionOwnerFinder() bool { return w.p.FindsConnectionOwners() }

func (w *platform) FindConnectionOwner(r *adapter.FindConnectionOwnerRequest) (*adapter.ConnectionOwner, error) {
	j, err := w.p.ConnectionOwnerJSON(r.IpProtocol, r.SourceAddress, r.SourcePort, r.DestinationAddress, r.DestinationPort)
	if err != nil {
		return nil, err
	}
	var o struct {
		UID          int32    `json:"uid"`
		PackageNames []string `json:"package_names"`
	}
	if err := json.Unmarshal([]byte(j), &o); err != nil {
		return nil, E.Cause(err, "connection owner")
	}
	owner := &adapter.ConnectionOwner{UserId: o.UID, AndroidPackageNames: o.PackageNames}
	if len(o.PackageNames) > 0 {
		// The app's package stands in for a program path, so connection
		// views (Requests, Apps) name the app; rules still match the
		// package with package_name.
		owner.ProcessPath = o.PackageNames[0]
	}
	return owner, nil
}
func (w *platform) UsePlatformNotification() bool                             { return false }
func (w *platform) SendNotification(*adapter.Notification) error              { return nil }
func (w *platform) CancelNotification(string, int32) error                    { return nil }
func (w *platform) UsePlatformNeighborResolver() bool                         { return false }
func (w *platform) StartNeighborMonitor(adapter.NeighborUpdateListener) error { return errUnsupported }
func (w *platform) CloseNeighborMonitor(adapter.NeighborUpdateListener) error { return nil }
func (w *platform) UsePlatformShell() bool                                    { return false }
func (w *platform) CheckPlatformShell() error                                 { return errUnsupported }
func (w *platform) OpenShellSession(*adapter.PlatformUser, string, []string, string, int32, int32) (adapter.ShellSession, error) {
	return nil, errUnsupported
}
func (w *platform) LookupUser(string) (*adapter.PlatformUser, error) { return nil, errUnsupported }
func (w *platform) LookupSFTPServer() (string, error)                { return "", errUnsupported }
func (w *platform) ReadSystemSSHHostKey() ([]byte, error)            { return nil, errUnsupported }
func (w *platform) TailscaleHostname() string                        { return "" }
func (w *platform) UsePlatformBridge() bool                          { return false }
func (w *platform) CreateBridge(adapter.BridgeOptions) (adapter.BridgeSession, error) {
	return nil, errUnsupported
}

var errUnsupported = errors.New("not supported on this platform")

// monitor is the default-interface monitor the Swift side feeds.
type monitor struct {
	*platform
	logger      logger.Logger
	callbacks   list.List[tun.DefaultInterfaceUpdateCallback]
	mine        []string
	initialized bool
}

var (
	_ tun.DefaultInterfaceMonitor = (*monitor)(nil)
	_ InterfaceListener           = (*monitor)(nil)
)

func (m *monitor) Start() error { return m.p.StartDefaultInterfaceMonitor(m) }
func (m *monitor) Close() error { return m.p.CloseDefaultInterfaceMonitor(m) }

func (m *monitor) DefaultInterface() *control.Interface {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.defIface
}

func (m *monitor) OverrideAndroidVPN() bool { return false }
func (m *monitor) AndroidVPNEnabled() bool  { return false }

func (m *monitor) RegisterCallback(cb tun.DefaultInterfaceUpdateCallback) *list.Element[tun.DefaultInterfaceUpdateCallback] {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callbacks.PushBack(cb)
}

func (m *monitor) UnregisterCallback(e *list.Element[tun.DefaultInterfaceUpdateCallback]) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.callbacks.Remove(e)
}

func (m *monitor) RegisterMyInterface(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mine = append(m.mine, name)
}

func (m *monitor) MyInterfaces() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.mine...)
}

// UpdateDNSServers implements InterfaceListener.
func (m *monitor) UpdateDNSServers(serversJSON string) {
	servers, err := parseDNSServers(serversJSON)
	if err != nil {
		m.logger.Error(E.Cause(err, "dns servers"))
		return
	}
	m.mu.Lock()
	m.dnsServers = servers
	m.mu.Unlock()
}

// parseDNSServers reads a JSON array of addresses, each on port 53.
// Zoned IPv6 addresses (fe80::1%wlan0) keep their zone.
func parseDNSServers(serversJSON string) ([]netip.AddrPort, error) {
	var list []string
	if serversJSON != "" {
		if err := json.Unmarshal([]byte(serversJSON), &list); err != nil {
			return nil, err
		}
	}
	var out []netip.AddrPort
	for _, a := range list {
		ip, err := netip.ParseAddr(a)
		if err != nil {
			continue
		}
		out = append(out, netip.AddrPortFrom(ip, 53))
	}
	return out, nil
}

// UpdateDefaultInterface implements InterfaceListener.
func (m *monitor) UpdateDefaultInterface(name string, expensive, constrained bool) {
	m.mu.Lock()
	m.expensive, m.constrained = expensive, constrained
	m.mu.Unlock()
	if m.networkManager != nil {
		if err := m.networkManager.UpdateInterfaces(); err != nil {
			m.logger.Error(E.Cause(err, "update interfaces"))
		}
	}
	var next *control.Interface
	if name != "" {
		var err error
		if m.networkManager != nil {
			next, err = m.networkManager.InterfaceFinder().ByName(name)
		} else {
			var ni *net.Interface
			if ni, err = net.InterfaceByName(name); err == nil {
				next = &control.Interface{Index: ni.Index, MTU: ni.MTU, Name: ni.Name, Flags: ni.Flags}
			}
		}
		if err != nil {
			m.logger.Error(E.Cause(err, "find default interface ", name))
			return
		}
	}
	m.mu.Lock()
	old := m.defIface
	m.defIface = next
	if m.initialized && sameIface(old, next) {
		m.mu.Unlock()
		return
	}
	m.initialized = true
	cbs := m.callbacks.Array()
	m.mu.Unlock()
	for _, cb := range cbs {
		cb(next, 0)
	}
}

func sameIface(a, b *control.Interface) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Name == b.Name && a.Index == b.Index
}

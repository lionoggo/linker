package daemon

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/neighbor"
	"github.com/chenhg5/linker/internal/profile"
)

// localAddresses includes tunnel addresses too: this computer is not a LAN client.
func localAddresses() map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if p, err := netip.ParsePrefix(addr.String()); err == nil {
			out[p.Addr().Unmap()] = true
		}
	}
	return out
}

func clientIP(raw string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(raw)
	ip = ip.Unmap()
	return ip, err == nil && ip.IsGlobalUnicast() && !ip.IsLoopback() && ip.Zone() == ""
}

// Proxy inbounds count as shared devices, and so does the tailnet inbound
// (a peer that uses this computer as exit node or subnet router). Local
// TUN traffic must not appear as a device, even when its source is not
// loopback (containers, VMs) -- except in router mode (profile gateway),
// where the TUN inbound is how every LAN device arrives.
func sourceDeviceIP(c core.Connection, locals map[netip.Addr]bool, gateway bool) string {
	kind, _, _ := strings.Cut(strings.ToLower(c.Inbound), "/")
	if kind != "mixed" && kind != "http" && kind != "socks" && kind != "tailscale" && !(gateway && kind == "tun") {
		return ""
	}
	ip, ok := clientIP(c.SourceIP)
	if !ok || locals[ip] {
		return ""
	}
	return ip.String()
}

// tailnetPeer is one peer of the built-in tailnet as the Devices list shows
// it: one row, keyed by its first IPv4 address (its first address without
// one), with every address it has.
type tailnetPeer struct {
	key       string
	name      string
	online    bool
	addresses []string
}

// tailnetPrefixes are the address ranges Tailscale gives nodes.
var tailnetPrefixes = func() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(compile.TailnetRanges))
	for _, r := range compile.TailnetRanges {
		if p, err := netip.ParsePrefix(r); err == nil {
			out = append(out, p)
		}
	}
	return out
}()

func isTailnetAddr(ip netip.Addr) bool {
	for _, p := range tailnetPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// tailnetDevicePeers reads the tailnet's peers for the Devices list: every
// peer the running tailnet reports, without the ones that share a node with
// this computer. configured is false without a tailscale block in the
// profile, running false while the tailnet does not run.
func (s *Service) tailnetDevicePeers(ctx context.Context) (peers []tailnetPeer, configured, running bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	st := s.Tailscale(ctx)
	if !st.Configured {
		return nil, false, false
	}
	if !st.Running || st.Self == nil {
		return nil, true, false
	}
	self := map[string]bool{}
	for _, ip := range st.Self.IPs {
		self[ip] = true
	}
	for _, p := range st.Peers {
		shares := false
		var addresses []string
		for _, raw := range p.IPs {
			if self[raw] {
				shares = true
			}
			if ip, ok := clientIP(raw); ok {
				addresses = append(addresses, ip.String())
			}
		}
		if shares || len(addresses) == 0 {
			continue
		}
		key := addresses[0]
		for _, a := range addresses {
			if ip, err := netip.ParseAddr(a); err == nil && ip.Is4() {
				key = a
				break
			}
		}
		peers = append(peers, tailnetPeer{key: key, name: p.Name(), online: p.Online, addresses: addresses})
	}
	return peers, true, true
}

// tailnetPeerAddresses is every address of the tailnet peer that has ip,
// when the running tailnet knows it.
func (s *Service) tailnetPeerAddresses(ctx context.Context, ip netip.Addr) ([]netip.Addr, bool) {
	running := s.core.Running()
	if !running {
		return nil, false
	}
	tc, ok := s.tailnetCore()
	if !ok {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	st, err := tc.TailnetStatus(ctx)
	if err != nil {
		return nil, false
	}
	for _, p := range st.Peers {
		var addrs []netip.Addr
		found := false
		for _, raw := range p.IPs {
			a, ok := clientIP(raw)
			if !ok {
				continue
			}
			if a == ip {
				found = true
			}
			addrs = append(addrs, a)
		}
		if found {
			return addrs, true
		}
	}
	return nil, false
}

// LAN only enumerates local interfaces. It does not probe other devices,
// alter DNS/routes, or expose the controller/browser proxy to the LAN.
// With a LAN password, only the addresses the proxy ports listen on with
// it are listed (IPv4: lanAuthAddrs), and auth carries the username and,
// with secrets, the password.
func (s *Service) LAN(secrets bool) (api.LAN, error) {
	running := s.core.Running() // can be a call to the Linker Helper: not under s.mu
	s.mu.Lock()
	p := statusView(s.prof)
	desktop := s.lanGatewayStatus(running)
	var auth *profile.ListenerUser
	if a := s.prof.LANAuth; a != nil {
		auth = &profile.ListenerUser{Username: a.Username, Password: a.Password}
	}
	s.mu.Unlock()
	out := api.LAN{AllowLAN: p.AllowLAN, Listen: p.Listen, Running: running, Addresses: []api.LANAddress{}, Gateway: s.gatewayStatus(p), DesktopGateway: desktop}
	_, port, _ := net.SplitHostPort(out.Listen)
	out.Port, _ = strconv.Atoi(port)
	if auth != nil {
		out.Auth = &api.LANAuth{Username: auth.Username, PasswordSet: auth.Password != ""}
		if secrets {
			out.Auth.Password = auth.Password
		} else if auth.Password != "" {
			out.Auth.Password = secretPlaceholder
		}
	}
	if out.AllowLAN {
		out.Listen = net.JoinHostPort("::", port)
		if auth != nil {
			out.Listen = net.JoinHostPort("127.0.0.1", port)
		}
	}
	addrs, err := s.lanAddresses()
	if err != nil {
		return out, err
	}
	for _, a := range addrs {
		if auth != nil && !netip.MustParseAddr(a.IP).Is4() {
			continue
		}
		out.Addresses = append(out.Addresses, a)
	}
	return out, nil
}

// lanAddresses are this computer's addresses that other devices on its
// networks can reach: of interfaces that are up, not loopback, point-to-
// point or virtual (tunnels, Linker's own enhanced-mode interface,
// containers), global unicast; IPv4 first.
func (s *Service) lanAddresses() ([]api.LANAddress, error) {
	if s.listLAN != nil {
		return s.listLAN()
	}
	return lanInterfaceAddrs()
}

// virtualInterface: name is a tunnel, a container bridge or Apple's
// peer-to-peer links, not a network other devices share.
func virtualInterface(name string) bool {
	for _, prefix := range []string{"utun", "tun", "tap", "awdl", "llw", "tailscale", "docker", "veth", "virbr"} {
		if strings.HasPrefix(strings.ToLower(name), prefix) {
			return true
		}
	}
	return false
}

func lanInterfaceAddrs() ([]api.LANAddress, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errorf(api.CodeUnavailable, "try again", "cannot enumerate network interfaces")
	}
	out := []api.LANAddress{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		if virtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			p, err := netip.ParsePrefix(addr.String())
			if err != nil {
				continue
			}
			ip, ok := clientIP(p.Addr().String())
			if !ok {
				continue
			}
			out = append(out, api.LANAddress{IP: ip.String(), Interface: iface.Name})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := netip.MustParseAddr(out[i].IP), netip.MustParseAddr(out[j].IP)
		if a.Is4() != b.Is4() {
			return a.Is4()
		}
		return a.Less(b)
	})
	return out, nil
}

// lanAuthAddrs are the addresses p's proxy ports listen on with the LAN
// password (compile.Options.LANAddrs): none without allow_lan and
// lan_auth, or on a phone. IPv4 only: IPv6 temporary addresses change
// every day or so, and each change would restart the core. Callers hold
// s.mu.
func (s *Service) lanAuthAddrs(p *profile.Profile) []netip.Addr {
	if !p.AllowLAN || p.LANAuth == nil || s.mobile() {
		return nil
	}
	addrs, err := s.lanAddresses()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, a := range addrs {
		if ip, err := netip.ParseAddr(a.IP); err == nil && ip.Is4() {
			out = append(out, ip)
		}
	}
	return out
}

// lanSourcePrefixes are the on-link prefixes whose devices may use the
// proxy ports p's allow_lan opens without a password
// (compile.Options.LANSources): none with a LAN password, without
// allow_lan, or on a phone. Callers hold s.mu.
func (s *Service) lanSourcePrefixes(p *profile.Profile) []netip.Prefix {
	if !p.AllowLAN || p.LANAuth != nil || s.mobile() {
		return nil
	}
	if s.listPrefixes != nil {
		return s.listPrefixes()
	}
	return lanInterfacePrefixes()
}

// lanSourcesChanged: this computer's networks are not the ones the
// running config lets use the LAN ports. Callers hold s.mu.
func (s *Service) lanSourcesChanged() bool {
	if !s.core.Running() || !s.prof.AllowLAN || s.prof.LANAuth != nil {
		return false
	}
	return !slices.Equal(s.lanSourcePrefixes(s.prof), s.lanSources)
}

// lanInterfacePrefixes are the on-link prefixes of this computer's
// networks, as in lanInterfaceAddrs, masked, sorted and without
// duplicates. Those the private ranges every network may use already hold
// (compile.LocalSourceRanges) are left out, so that only a change of
// public prefix (another network, a new IPv6 prefix from the provider)
// reloads; so are prefixes too wide to be one network (shorter than /16
// for IPv4 or /32 for IPv6).
func lanInterfacePrefixes() []netip.Prefix {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var all []netip.Prefix
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || virtualInterface(iface.Name) {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil {
				all = append(all, p)
			}
		}
	}
	return onLinkPrefixes(all)
}

// onLinkPrefixes keeps the public, unicast, narrow enough prefixes of
// addrs (interface addresses with their prefix length), masked, sorted
// and unique.
func onLinkPrefixes(addrs []netip.Prefix) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range addrs {
		ip := p.Addr().Unmap()
		p = netip.PrefixFrom(ip, p.Bits()-(p.Addr().BitLen()-ip.BitLen()))
		if !ip.IsGlobalUnicast() || ip.Zone() != "" || (ip.Is4() && p.Bits() < 16) || (ip.Is6() && p.Bits() < 32) {
			continue
		}
		p = p.Masked()
		local := false
		for _, r := range compile.LocalSourceRanges {
			if r.Bits() <= p.Bits() && r.Contains(p.Addr()) {
				local = true
				break
			}
		}
		if !local {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	return slices.Compact(out)
}

// lanAuthChanged: the running config's password-protected LAN inbounds
// are on other addresses than this computer has now. Callers hold s.mu.
func (s *Service) lanAuthChanged() bool {
	if !s.core.Running() || !s.prof.AllowLAN || s.prof.LANAuth == nil {
		return false
	}
	return !slices.Equal(s.lanAuthAddrs(s.prof), s.lanBound)
}

// Devices uses the existing request ring for recent activity and stats.json
// for retained traffic. It has no separate collector, cache or stats file.
func (s *Service) Devices() (api.DeviceList, error) {
	now := time.Now()
	s.sampleUsage(now)
	locals := s.usage.localAddrs()
	neighbors := s.deviceNeighbors()
	byID := map[string]*api.Device{}
	ensure := func(ip, mac string) *api.Device {
		key := deviceKey(ip, mac)
		if byID[key] == nil {
			byID[key] = &api.Device{ID: key, IP: ip, MAC: mac, Route: "follow", Addresses: []string{}, Recent: []api.Request{}, Source: "lan"}
		}
		return byID[key]
	}
	cutoff := now.AddDate(0, 0, -usageDays+1).Format(time.DateOnly)
	s.usage.mu.Lock()
	for date, day := range s.usage.days {
		if date < cutoff {
			continue
		}
		for raw, n := range day.Devices {
			var d *api.Device
			if mac, ok := neighbor.MAC(strings.TrimPrefix(raw, "mac:")); ok && strings.HasPrefix(raw, "mac:") {
				d = ensure("", mac)
			} else if ip, ok := clientIP(raw); ok && !locals[ip] {
				d = ensure(ip.String(), "")
				d.Legacy = true
			}
			if d != nil {
				d.Up += n[0]
				d.Down += n[1]
			}
		}
	}
	s.usage.mu.Unlock()
	requests := map[string]api.Request{}
	if s.core.Running() {
		if st, ok := s.core.(core.Stats); ok {
			cs, err := st.Connections()
			if err != nil {
				return api.DeviceList{}, errorf(api.CodeUnavailable, "try again", "cannot read device connections")
			}
			for _, c := range cs {
				requests[c.ID] = toRequest(c, true)
			}
		}
	}
	for _, c := range s.reqs.closed() {
		requests[c.ID] = toRequest(c, false)
	}
	for _, r := range requests {
		ip := sourceDeviceIP(r.Connection, locals, s.gatewayOn.Load() || s.lanGatewayOn.Load())
		if ip == "" {
			continue
		}
		mac, _ := neighbor.MAC(r.SourceMAC)
		d := ensure(ip, mac)
		if !slices.Contains(d.Addresses, ip) {
			d.Addresses = append(d.Addresses, ip)
		}
		seen := r.End
		if r.Active {
			d.Active++
			seen = now
		}
		if seen.IsZero() {
			seen = r.Start
		}
		if seen.After(d.LastSeen) {
			d.LastSeen = seen
			if r.SourceName != "" {
				d.Name = r.SourceName
			}
		}
		d.Recent = append(d.Recent, r)
	}
	leases := readLeases(dhcpLeases)
	if s.gatewayOn.Load() {
		for ip, lease := range leases {
			if locals[ip] {
				continue
			}
			mac, _ := neighbor.MAC(lease.mac)
			d := ensure(ip.String(), mac)
			if d.Name == "" {
				d.Name = lease.name
			}
		}
	}
	// Read before the profile lock below: the status takes it too.
	peers, tailnetConfigured, tailnetRunning := s.tailnetDevicePeers(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	// Configured device rules remain editable when the client is idle.
	ruled := map[string]bool{}
	var srcRules []profile.Rule
	for _, line := range s.prof.Rules {
		r, err := profile.ParseRule(line)
		if err != nil || !profile.IsDeviceRule(r) {
			continue
		}
		srcRules = append(srcRules, r)
		if r.Type == profile.RuleSrcMAC {
			ensure("", r.Value)
		} else {
			p, err := netip.ParsePrefix(r.Value)
			if err == nil && !locals[p.Addr().Unmap()] {
				ip := p.Addr().Unmap().String()
				ruled[ip] = true
				ensure(ip, "")
			}
		}
	}
	// Tailnet peers (D8): one row per peer, keyed by its first IPv4
	// address, with the traffic, connections and recent requests of all of
	// its addresses merged into it.
	if tailnetConfigured {
		if tailnetRunning {
			for _, p := range peers {
				if !p.online && !slices.ContainsFunc(p.addresses, func(a string) bool { return ruled[a] }) {
					continue
				}
				d := ensure(p.key, "")
				for _, a := range p.addresses {
					if a == p.key {
						continue
					}
					if other, ok := byID[deviceKey(a, "")]; ok {
						d.Up, d.Down, d.Active = d.Up+other.Up, d.Down+other.Down, d.Active+other.Active
						d.Recent = append(d.Recent, other.Recent...)
						if other.LastSeen.After(d.LastSeen) {
							d.LastSeen = other.LastSeen
						}
						delete(byID, other.ID)
					}
				}
				d.Source = "tailnet"
				if p.name != "" {
					d.Name = p.name
				}
				d.Tailnet = &api.DeviceTailnet{Online: p.online, Addresses: p.addresses}
			}
		} else {
			// The tailnet does not run: a device rule for a tailnet
			// address still marks its row as a tailnet device.
			for _, d := range byID {
				addr, err := netip.ParseAddr(d.IP)
				if d.MAC != "" || err != nil || !isTailnetAddr(addr) || !ruled[d.IP] {
					continue
				}
				d.Source = "tailnet"
				d.Tailnet = &api.DeviceTailnet{Addresses: []string{d.IP}}
			}
		}
	}
	for key := range s.prof.DeviceNames {
		if mac, ok := neighbor.MAC(strings.TrimPrefix(key, "mac:")); ok && strings.HasPrefix(key, "mac:") {
			ensure("", mac)
		} else if ip, ok := clientIP(strings.TrimPrefix(key, "ip:")); ok && strings.HasPrefix(key, "ip:") && !locals[ip] {
			tailnetAddr := slices.ContainsFunc(peers, func(p tailnetPeer) bool { return slices.Contains(p.addresses, ip.String()) })
			if byID[key] == nil && !tailnetAddr {
				ensure(ip.String(), "")
			}
		}
	}
	// Offer a current MAC target beside address-only history, without moving
	// any old bytes or IP rules to the present occupant of that address.
	var currentMACs []string
	for _, d := range byID {
		if d.MAC == "" {
			if mac := neighbors[parseDeviceIP(d.IP)]; mac != "" {
				currentMACs = append(currentMACs, mac)
			}
		}
	}
	for _, mac := range currentMACs {
		ensure("", mac)
	}
	out := api.DeviceList{Devices: []api.Device{}, Days: usageDays}
	gone := s.goneLines()
	isNode := withGone(s.nodeLookup(), gone)
	for _, d := range byID {
		// Only current OS evidence associates addresses with a MAC. Historical IP
		// buckets are never claimed by today's occupant of that address.
		if d.MAC != "" {
			d.Addresses = nil
			for ip, mac := range neighbors {
				if mac == d.MAC && !locals[ip] {
					d.Addresses = append(d.Addresses, ip.String())
				}
			}
			sort.Strings(d.Addresses)
			d.IP = ""
			if len(d.Addresses) > 0 {
				d.IP = d.Addresses[0]
			}
		} else if ip, ok := clientIP(d.IP); ok {
			d.BindMAC = neighbors[ip]
		}
		if d.Tailnet != nil {
			// Its tailnet address identifies it, so its history is its own.
			d.Addresses, d.Legacy = slices.Clone(d.Tailnet.Addresses), false
		}
		if d.Addresses == nil {
			d.Addresses = []string{}
		}
		if lease, ok := leases[parseDeviceIP(d.IP)]; ok && d.Name == "" {
			if mac, known := neighbor.MAC(lease.mac); d.MAC == "" || (known && d.MAC == mac) {
				d.Name = lease.name
			}
		}
		if name := s.prof.DeviceNames[d.ID]; name != "" {
			d.Name = name
			d.CustomName = true
		}

		addresses := d.Addresses
		if d.MAC == "" {
			addresses = []string{d.IP}
		} else if len(addresses) == 0 {
			addresses = []string{""}
		}
		policies := []string{}
		for _, address := range addresses {
			policy := ""
			for _, r := range srcRules {
				byMAC := d.MAC != "" && r.Type == profile.RuleSrcMAC && r.Value == d.MAC
				byIP := address != "" && exactSourceRule(r, address)
				if d.Tailnet != nil {
					// A tailnet peer is routed by a rule on any of its addresses.
					byIP = slices.ContainsFunc(d.Tailnet.Addresses, func(a string) bool { return exactSourceRule(r, a) })
				}
				if !byMAC && !byIP {
					continue
				}
				policy = r.Policy
				if info := goneInfo(gone, policy); info != nil && (byMAC || d.Gone == nil) {
					d.Gone = info
				}
				if d.MAC != "" && byIP {
					d.AddressRules = append(d.AddressRules, api.DeviceAddressRule{IP: address, Policy: policy, Route: routeName(s.prof, policy, isNode), Gone: goneInfo(gone, policy)})
					if d.AddressRule == "" {
						d.AddressRule, d.BindMAC = address, d.MAC
					}
				}
				break
			}
			policies = append(policies, policy)
		}
		if len(policies) > 0 && policies[0] != "" {
			d.Policy = policies[0]
			d.Route = routeName(s.prof, d.Policy, isNode)
		}
		for _, policy := range policies {
			if policy != policies[0] {
				d.Route = "custom"
				d.Policy = ""
				break
			}
		}
		if d.Tailnet != nil {
			d.Tailnet.UsesThisMachine = d.Up+d.Down > 0 || d.Active > 0 || len(d.Recent) > 0
		}
		sort.Slice(d.Recent, func(i, j int) bool { return d.Recent[i].Start.After(d.Recent[j].Start) })
		if len(d.Recent) > 5 {
			d.Recent = d.Recent[:5]
		}
		out.Devices = append(out.Devices, *d)
	}
	sort.Slice(out.Devices, func(i, j int) bool {
		a, b := out.Devices[i], out.Devices[j]
		if (a.Source == "tailnet") != (b.Source == "tailnet") {
			return a.Source != "tailnet" // LAN devices first
		}
		if (a.Active > 0) != (b.Active > 0) {
			return a.Active > 0
		}
		if !a.LastSeen.Equal(b.LastSeen) {
			return a.LastSeen.After(b.LastSeen)
		}
		return a.ID < b.ID
	})
	return out, nil
}

func exactSourceRule(r profile.Rule, ip string) bool {
	if r.Type != profile.RuleSrcIPCIDR {
		return false
	}
	p, err := netip.ParsePrefix(r.Value)
	return err == nil && p.Bits() == p.Addr().BitLen() && p.Addr().Unmap().String() == ip
}

// RouteDevice prepends an ordinary source-host rule, so a device choice
// takes precedence over existing site, app, category and subnet rules. A
// tailnet peer gets one rule for each of its addresses (an exit node
// advertises IPv4 and IPv6, so a rule for one family would leave the other
// on the old route); any other device gets one for the address given.
func (s *Service) RouteDevice(req api.DeviceRoute) (api.Change, error) {
	ip, mac, err := s.deviceTarget(req.IP, req.MAC)
	if err != nil {
		return api.Change{}, err
	}
	if req.Bind && (mac == "" || !ip.IsValid() || s.confirmedDeviceNeighbors()[ip] != mac) {
		return api.Change{}, errorf(api.CodeConflict, "refresh devices and confirm the current MAC", "device identity changed; cannot bind IP rule")
	}
	addrs := []netip.Addr{ip}
	var warnings []string
	if mac == "" && isTailnetAddr(ip) {
		if more, ok := s.tailnetPeerAddresses(context.Background(), ip); ok {
			addrs = more
		} else {
			warnings = append(warnings, "only this address was routed: the tailnet is not running, so the device's other tailnet addresses could not be looked up")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	via := strings.TrimSpace(req.Via)
	var policy string
	if req.Bind && via == "" {
		for _, line := range p.Rules {
			r, err := profile.ParseRule(line)
			if err == nil && exactSourceRule(r, ip.String()) {
				policy = r.Policy
				break
			}
		}
		if policy == "" {
			return api.Change{}, errorf(api.CodeNotFound, "refresh devices", "no exact IP rule to bind")
		}
		via = policy
	} else if !strings.EqualFold(via, "follow") {
		if via == "" {
			return api.Change{}, errorf(api.CodeBadRequest, "use follow, proxy, auto, direct, reject, a country or node:<name>", "no route given")
		}
		var err error
		policy, _, err = s.policyFor(p, via)
		if err != nil {
			return api.Change{}, err
		}
	}
	p.Rules = slices.DeleteFunc(p.Rules, func(line string) bool {
		r, err := profile.ParseRule(line)
		if err != nil {
			return false
		}
		if mac != "" && r.Type == profile.RuleSrcMAC && r.Value == mac {
			return true
		}
		return (mac == "" || req.Bind) && slices.ContainsFunc(addrs, func(a netip.Addr) bool { return exactSourceRule(r, a.String()) })
	})
	if policy != "" {
		lines := []string{fmt.Sprintf("%s,%s,%s", profile.RuleSrcMAC, mac, policy)}
		if mac == "" {
			lines = nil
			for _, a := range addrs {
				lines = append(lines, fmt.Sprintf("%s,%s,%s", profile.RuleSrcIPCIDR, netip.PrefixFrom(a, a.BitLen()).String(), policy))
			}
		}
		p.Rules = slices.Insert(p.Rules, 0, lines...)
	}
	sm := sum(api.SumDeviceFollow, "device %s follows remaining rules", "ip", deviceKey(ip.String(), mac))
	if policy != "" {
		sm = sum(api.SumDeviceRoute, "device %s route: %s (new connections; device rule placed first)", "ip", deviceKey(ip.String(), mac), "via", via)
	}
	sm = sm.warn(warnings...).warn(s.tailnetRouteWarning(p, policy))
	return s.apply(p, req.DryRun, sm)
}

// selfUID is the Android app's uid for compile.Options.SelfUID (the
// core runs in the app's process); 0 elsewhere.
func (s *Service) selfUID() int {
	if s.platform != PlatformAndroid {
		return 0
	}
	return os.Getuid()
}

package daemon

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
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
	s.mu.Lock()
	running := s.core.Running()
	s.mu.Unlock()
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
func (s *Service) LAN() (api.LAN, error) {
	s.mu.Lock()
	out := api.LAN{AllowLAN: s.prof.AllowLAN, Listen: s.prof.Listen, Running: s.core.Running(), Addresses: []api.LANAddress{}, Gateway: s.gatewayStatus(s.prof)}
	s.mu.Unlock()
	_, port, _ := net.SplitHostPort(out.Listen)
	out.Port, _ = strconv.Atoi(port)
	if out.AllowLAN {
		out.Listen = net.JoinHostPort("::", port)
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return out, errorf(api.CodeUnavailable, "try again", "cannot enumerate network interfaces")
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		virtual := false
		for _, prefix := range []string{"utun", "tun", "tap", "awdl", "llw", "tailscale", "docker", "veth", "virbr"} {
			if strings.HasPrefix(strings.ToLower(iface.Name), prefix) {
				virtual = true
				break
			}
		}
		if virtual {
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
			out.Addresses = append(out.Addresses, api.LANAddress{IP: ip.String(), Interface: iface.Name})
		}
	}
	sort.Slice(out.Addresses, func(i, j int) bool {
		a, b := netip.MustParseAddr(out.Addresses[i].IP), netip.MustParseAddr(out.Addresses[j].IP)
		if a.Is4() != b.Is4() {
			return a.Is4()
		}
		return a.Less(b)
	})
	return out, nil
}

// Devices uses the existing request ring for recent activity and stats.json
// for retained traffic. It has no separate collector, cache or stats file.
func (s *Service) Devices() (api.DeviceList, error) {
	now := time.Now()
	s.sampleUsage(now)
	locals := s.usage.localAddrs()
	byIP := map[string]*api.Device{}
	ensure := func(ip string) *api.Device {
		if byIP[ip] == nil {
			byIP[ip] = &api.Device{IP: ip, Route: "follow", Recent: []api.Request{}, Source: "lan"}
		}
		return byIP[ip]
	}
	cutoff := now.AddDate(0, 0, -usageDays+1).Format(time.DateOnly)
	s.usage.mu.Lock()
	for date, day := range s.usage.days {
		if date < cutoff {
			continue
		}
		for raw, n := range day.Devices {
			ip, ok := clientIP(raw)
			if !ok || locals[ip] {
				continue
			}
			d := ensure(ip.String())
			d.Up += n[0]
			d.Down += n[1]
		}
	}
	s.usage.mu.Unlock()
	// Merge open and closed snapshots by ID, preferring the final close record.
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
		ip := sourceDeviceIP(r.Connection, locals, s.gatewayOn.Load())
		if ip == "" {
			continue
		}
		d := ensure(ip)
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
	// The router's DHCP leases name devices and give their MAC; in router
	// mode every leased device is listed, idle or not.
	leases := readLeases(dhcpLeases)
	if s.gatewayOn.Load() {
		for ip := range leases {
			if !locals[ip] {
				ensure(ip.String())
			}
		}
	}
	// Read before the profile lock below: the status takes it too.
	peers, tailnetConfigured, tailnetRunning := s.tailnetDevicePeers(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	// Configured device rules remain editable when the client is idle.
	ruled := map[string]bool{}
	for _, line := range s.prof.Rules {
		r, err := profile.ParseRule(line)
		if err != nil || r.Type != profile.RuleSrcIPCIDR {
			continue
		}
		if p, err := netip.ParsePrefix(r.Value); err == nil && p.Bits() == p.Addr().BitLen() {
			ip, ok := clientIP(p.Addr().String())
			if ok && !locals[ip] {
				ruled[ip.String()] = true
				ensure(ip.String())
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
				d := ensure(p.key)
				for _, a := range p.addresses {
					if a == p.key {
						continue
					}
					if other, ok := byIP[a]; ok {
						d.Up, d.Down, d.Active = d.Up+other.Up, d.Down+other.Down, d.Active+other.Active
						d.Recent = append(d.Recent, other.Recent...)
						if other.LastSeen.After(d.LastSeen) {
							d.LastSeen = other.LastSeen
						}
						delete(byIP, a)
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
			for ip, d := range byIP {
				addr, err := netip.ParseAddr(ip)
				if err != nil || !isTailnetAddr(addr) || !ruled[ip] {
					continue
				}
				d.Source = "tailnet"
				d.Tailnet = &api.DeviceTailnet{Addresses: []string{ip}}
			}
		}
	}
	out := api.DeviceList{Devices: []api.Device{}, Days: usageDays}
	for _, d := range byIP {
		ip, err := netip.ParseAddr(d.IP)
		if l, ok := leases[ip]; err == nil && ok {
			d.MAC = l.mac
			if d.Name == "" {
				d.Name = l.name
			}
		}
		for _, line := range s.prof.Rules {
			r, err := profile.ParseRule(line)
			if err != nil {
				continue
			}
			// A tailnet peer is routed by a rule on any of its addresses.
			if exactSourceRule(r, d.IP) || (d.Tailnet != nil && slices.ContainsFunc(d.Tailnet.Addresses, func(a string) bool { return exactSourceRule(r, a) })) {
				d.Policy = r.Policy
				d.Route = s.routeName(s.prof, r.Policy)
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
		return a.IP < b.IP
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
	ip, ok := clientIP(req.IP)
	if !ok {
		return api.Change{}, errorf(api.CodeBadRequest, "pass a device IP, without a port or prefix", "invalid device IP")
	}
	addrs := []netip.Addr{ip}
	var warnings []string
	if isTailnetAddr(ip) {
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
	if !strings.EqualFold(via, "follow") {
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
		for _, a := range addrs {
			if exactSourceRule(r, a.String()) {
				return true
			}
		}
		return false
	})
	if policy != "" {
		var lines []string
		for _, a := range addrs {
			lines = append(lines, fmt.Sprintf("SRC-IP-CIDR,%s,%s", netip.PrefixFrom(a, a.BitLen()).String(), policy))
		}
		p.Rules = slices.Insert(p.Rules, 0, lines...)
	}
	sm := sum(api.SumDeviceFollow, "device %s follows remaining rules", "ip", ip)
	if policy != "" {
		sm = sum(api.SumDeviceRoute, "device %s route: %s (new connections; device rule placed first)", "ip", ip, "via", via)
	}
	sm = sm.warn(warnings...).warn(s.tailnetRouteWarning(p, policy))
	return s.apply(p, req.DryRun, sm)
}

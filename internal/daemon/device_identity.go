package daemon

import (
	"context"
	"log"
	"maps"
	"net/netip"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/neighbor"
	"github.com/chenhg5/linker/internal/profile"
)

func hasDeviceMACRules(r *profile.Resolved) bool {
	var has func([]profile.Rule) bool
	has = func(rules []profile.Rule) bool {
		for _, rule := range rules {
			if rule.Type == profile.RuleSrcMAC || has(rule.Conditions) {
				return true
			}
		}
		return false
	}
	if has(r.Rules) {
		return true
	}
	for _, rules := range r.SubRules {
		if has(rules) {
			return true
		}
	}
	return false
}

func deviceKey(ip, mac string) string {
	if mac != "" {
		return "mac:" + mac
	}
	return "ip:" + ip
}

func parseDeviceIP(raw string) netip.Addr { ip, _ := netip.ParseAddr(raw); return ip.Unmap() }

func (s *Service) deviceNeighbors() map[netip.Addr]string {
	read := s.readNeighbors
	if read == nil {
		read = neighbor.Snapshot
	}
	rows, err := read()
	if err != nil {
		return nil
	}
	return rows
}

func (s *Service) deviceTarget(rawIP, rawMAC string) (netip.Addr, string, error) {
	ip, ok := clientIP(rawIP)
	if rawIP != "" && !ok {
		return ip, "", errorf(api.CodeBadRequest, "use an IP address without a port or prefix", "invalid device IP")
	}
	if rawMAC != "" {
		mac, ok := neighbor.MAC(rawMAC)
		if !ok {
			return ip, "", errorf(api.CodeBadRequest, "use a unicast six-byte MAC address", "invalid device MAC")
		}
		return ip, mac, nil
	}
	if !ok {
		return ip, "", errorf(api.CodeBadRequest, "pass a device IP or MAC", "no device given")
	}
	return ip, s.deviceNeighbors()[ip], nil
}

func (s *Service) NameDevice(req api.DeviceName) (api.Change, error) {
	ip, mac, err := s.deviceTarget(req.IP, req.MAC)
	if err != nil {
		return api.Change{}, err
	}
	name := strings.TrimSpace(req.Name)
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl) {
		return api.Change{}, errorf(api.CodeBadRequest, "use at most 80 characters without control characters", "invalid device name")
	}
	key := deviceKey(ip.String(), mac)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if p.DeviceNames == nil {
		p.DeviceNames = map[string]string{}
	}
	if name == "" {
		delete(p.DeviceNames, key)
	} else {
		p.DeviceNames[key] = name
	}
	ch := sum(api.SumDeviceName, "device %s name: %s", "device", key, "name", name).change(api.Change{DryRun: req.DryRun, Revision: s.rev})
	ch.Changed = s.prof.DeviceNames[key] != p.DeviceNames[key]
	if req.DryRun {
		return ch, nil
	}
	if err := p.Save(s.profilePath()); err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "save profile: %v", err)
	}
	s.prof, s.rev = p, revision(p)
	ch.Revision, ch.Applied = s.rev, true
	return ch, nil
}

// deviceMACs includes nested conditions and sub-rule tables, so old Helpers
// never see a native MAC predicate whose identity they cannot verify.
func deviceMACs(r *profile.Resolved) map[string][]string {
	out := map[string][]string{}
	var walk func([]profile.Rule)
	walk = func(rs []profile.Rule) {
		for _, rule := range rs {
			if rule.Type == profile.RuleSrcMAC {
				out[rule.Value] = nil
			}
			walk(rule.Conditions)
		}
	}
	walk(r.Rules)
	for _, rs := range r.SubRules {
		walk(rs)
	}
	return out
}
func (s *Service) deviceNetworkKey() string {
	n, known := s.Network()
	if !known {
		return ""
	}
	return n.Fingerprint()
}

func (s *Service) deviceFallbackAddresses(wanted map[string][]string, network string) map[string][]string {
	out := map[string][]string{}
	var neighbors map[netip.Addr]string
	if s.runDeviceFallback != nil && network != s.runDeviceNetwork {
		// Do not carry a cached snapshot across a network transition.
		neighbors = s.confirmedDeviceNeighbors()
	} else {
		neighbors = s.deviceNeighbors()
	}
	locals := s.usage.localAddrs()
	for mac := range wanted {
		out[mac] = nil
		if network != s.runDeviceNetwork {
			continue
		}
		// An expired neighbor entry is not a change of device. Keep the
		// address until a different owner is observed or we leave the network.
		for _, prefix := range s.runDeviceFallback[mac] {
			p, err := netip.ParsePrefix(prefix)
			if err != nil || locals[p.Addr()] {
				continue
			}
			if owner, exists := neighbors[p.Addr()]; exists && owner != mac {
				continue
			}
			out[mac] = append(out[mac], prefix)
		}
	}
	for ip, mac := range neighbors {
		if _, wanted := out[mac]; wanted && !locals[ip] {
			prefix := netip.PrefixFrom(ip, ip.BitLen()).String()
			if !slices.Contains(out[mac], prefix) {
				out[mac] = append(out[mac], prefix)
			}
		}
	}
	for mac := range out {
		sort.Strings(out[mac])
	}
	return out
}

// WatchDeviceBindings updates an old Helper's address fallback. Expiration
// alone never reloads; additions are batched, but an observed takeover or
// network change removes the old binding immediately.
func (s *Service) WatchDeviceBindings(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.refreshDeviceBindings()
		}
	}
}
func (s *Service) refreshDeviceBindings() {
	s.refreshDeviceBindingsAt(time.Now())
}

const deviceFallbackInterval = 30 * time.Second

func (s *Service) refreshDeviceBindingsAt(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.runDeviceFallback == nil || !s.core.Running() {
		return
	}
	network := s.deviceNetworkKey()
	current := s.deviceFallbackAddresses(s.runDeviceFallback, network)
	changedNetwork := network != s.runDeviceNetwork
	if !changedNetwork && maps.EqualFunc(current, s.runDeviceFallback, slices.Equal[[]string]) {
		return
	}
	remove := changedNetwork
	for mac, prefixes := range s.runDeviceFallback {
		for _, p := range prefixes {
			remove = remove || !slices.Contains(current[mac], p)
		}
	}
	if !remove && now.Sub(s.deviceFallbackAt) < deviceFallbackInterval {
		return
	}
	err := s.reloadLocked("device neighbor addresses changed", true)
	if err != nil {
		log.Printf("linkerd: could not refresh device address fallback: %v", err)
	}
	s.deviceFallbackAt = now
}
func (s *Service) confirmedDeviceNeighbors() map[netip.Addr]string {
	if s.readNeighbors != nil {
		return s.deviceNeighbors()
	}
	rows, _ := neighbor.FreshSnapshot()
	return rows
}

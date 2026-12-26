package compile

import (
	"bytes"
	"encoding/json"
	"net/netip"
	"strings"
)

// TUNIPv6Refused reports whether a core start failed because the system
// would not give the enhanced-mode interface its IPv6 address. Windows
// answers "Element not found" (ERROR_NOT_FOUND) when IPv6 is switched off
// (the DisabledComponents registry value) or unbound from network adapters
// by policy (#372). The start can go on without it: see WithoutTUNIPv6.
func TUNIPv6Refused(err error) bool {
	return err != nil && strings.Contains(err.Error(), "set ipv6 address")
}

// WithoutTUNIPv6 is config as Options.TUNIPv4Only would have built it: the
// TUN inbound without its IPv6 address, and fake IPs without their IPv6
// range, and ipv6_allow_ula as plain IPv6 off. It reports false when config has no TUN IPv6 address to take out
// (nothing to retry with).
func WithoutTUNIPv6(config []byte) ([]byte, bool, error) {
	var cfg map[string]any
	d := json.NewDecoder(bytes.NewReader(config))
	d.UseNumber() // numbers stay as written
	if err := d.Decode(&cfg); err != nil {
		return nil, false, err
	}
	changed := false
	ins, _ := cfg["inbounds"].([]any)
	for _, in := range ins {
		m, ok := in.(map[string]any)
		if !ok || m["type"] != "tun" {
			continue
		}
		addrs, _ := m["address"].([]any)
		var keep []any
		for _, a := range addrs {
			s, _ := a.(string)
			if p, err := netip.ParsePrefix(s); err == nil && p.Addr().Is6() {
				changed = true
				continue
			}
			keep = append(keep, a)
		}
		m["address"] = keep
	}
	if !changed {
		return config, false, nil
	}
	if dns, ok := cfg["dns"].(map[string]any); ok {
		servers, _ := dns["servers"].([]any)
		for _, s := range servers {
			if m, ok := s.(map[string]any); ok && m["type"] == "fakeip" {
				delete(m, "inet6_range")
			}
		}
		// Without IPv6 on the interface there is no private IPv6 to allow
		// (allowULA): IPv6 off is then IPv4 only. With IPv6 on (no refusal
		// rule) the strategy stays.
		if refusesPublicIPv6(cfg) {
			dns["strategy"] = "ipv4_only"
			delete(dns, "reverse_mapping")
		}
	}
	out, err := json.Marshal(cfg)
	return out, err == nil, err
}

// refusesPublicIPv6 reports whether config has the compiler's refusal of
// public IPv6 (ipv6Reject), known by its first two conditions.
func refusesPublicIPv6(cfg map[string]any) bool {
	route, _ := cfg["route"].(map[string]any)
	rules, _ := route["rules"].([]any)
	for _, r := range rules {
		m, _ := r.(map[string]any)
		subs, _ := m["rules"].([]any)
		if m["action"] != "reject" || m["mode"] != "and" || len(subs) < 2 {
			continue
		}
		version, _ := subs[0].(map[string]any)
		private, _ := subs[1].(map[string]any)
		if n, _ := version["ip_version"].(json.Number); n == "6" && private["ip_is_private"] == true && private["invert"] == true {
			return true
		}
	}
	return false
}

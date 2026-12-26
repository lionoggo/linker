package netaudit

import (
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

var interfaceHeader = regexp.MustCompile(`^([^\s:]+): flags=`)
var resolverInterface = regexp.MustCompile(`\(([^)]+)\)`)

func ParseInterfaces(text string) []Interface {
	out := []Interface{}
	idx := -1
	for _, line := range strings.Split(text, "\n") {
		if m := interfaceHeader.FindStringSubmatch(line); m != nil {
			out = append(out, Interface{Name: m[1], Owner: "unknown", Confidence: "unknown"})
			idx = len(out) - 1
			continue
		}
		f := strings.Fields(line)
		if idx < 0 || len(f) < 2 {
			continue
		}
		if f[0] == "inet" || f[0] == "inet6" {
			out[idx].Addresses = append(out[idx].Addresses, f[1])
		}
	}
	for i := range out {
		in := &out[i]
		if !strings.HasPrefix(in.Name, "utun") {
			continue
		}
		for _, s := range in.Addresses {
			a, err := netip.ParseAddr(s)
			if err != nil {
				continue
			}
			a = a.WithZone("")
			if a.String() == "172.19.0.1" || a.String() == "fdfe:dcba:9876::1" {
				in.Owner = "Linker"
				in.Confidence = "inferred"
				in.Evidence = []string{"address matches Linker's configured TUN range; not process ownership"}
			}
			if netip.MustParsePrefix("100.64.0.0/10").Contains(a) || netip.MustParsePrefix("fd7a:115c:a1e0::/48").Contains(a) {
				in.Owner = "Tailscale"
				in.Confidence = "inferred"
				in.Evidence = []string{"address matches a Tailscale range; not process ownership"}
			}
		}
	}
	return out
}
func ParseRoutes(text string) []Route {
	out := []Route{}
	netif := -1
	family := ""
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "Internet:" {
			family = "ipv4"
			netif = -1
			continue
		}
		if f[0] == "Internet6:" {
			family = "ipv6"
			netif = -1
			continue
		}
		if f[0] == "Destination" {
			netif = -1
			for i, x := range f {
				if x == "Netif" || x == "Iface" {
					netif = i
				}
			}
			continue
		}
		if netif < 0 || len(f) <= netif || len(f) < 3 {
			continue
		}
		if f[0] == "Internet:" || f[0] == "Internet6:" {
			continue
		}
		out = append(out, Route{Family: family, Destination: f[0], Gateway: f[1], Flags: f[2], Interface: f[netif]})
	}
	return out
}
func ParseResolvers(text string) []Resolver {
	out := []Resolver{}
	idx := -1
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "resolver #") {
			out = append(out, Resolver{Scope: "global"})
			idx = len(out) - 1
			continue
		}
		if strings.HasPrefix(s, "DNS configuration") {
			idx = -1
			continue
		}
		if idx < 0 {
			continue
		}
		p := strings.SplitN(s, ":", 2)
		if len(p) != 2 {
			continue
		}
		k, v := strings.TrimSpace(p[0]), strings.TrimSpace(p[1])
		r := &out[idx]
		switch {
		case k == "domain":
			r.Domain = v
		case strings.HasPrefix(k, "nameserver["):
			r.Servers = append(r.Servers, v)
		case k == "port":
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 65536 && n != 53 {
				r.Port = n
			}
		case k == "if_index":
			if m := resolverInterface.FindStringSubmatch(v); m != nil {
				r.Interface = m[1]
			}
		case k == "flags":
			if strings.Contains(v, "Scoped") {
				r.Scope = "interface"
			} else if strings.Contains(v, "Supplemental") {
				r.Scope = "supplemental"
			}
		}
	}
	return out
}

// ParsePrefix accepts BSD route abbreviations such as 128.0/1.
func ParsePrefix(s string) (netip.Prefix, bool) {
	if s == "default" {
		return netip.Prefix{}, false
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a.WithZone(""), a.BitLen()), true
	}
	p := strings.Split(s, "/")
	if len(p) == 2 && !strings.Contains(p[0], ":") {
		parts := strings.Split(p[0], ".")
		if len(parts) <= 4 {
			for len(parts) < 4 {
				parts = append(parts, "0")
			}
			if v, err := netip.ParsePrefix(strings.Join(parts, ".") + "/" + p[1]); err == nil {
				return v.Masked(), true
			}
		}
	}
	return netip.Prefix{}, false
}
func Analyze(r *Report) {
	r.Findings = []Finding{}
	tunnels := 0
	defaults := map[string]map[string]bool{}
	for _, in := range r.Snapshot.Interfaces {
		if strings.HasPrefix(in.Name, "utun") {
			tunnels++
		}
	}
	if tunnels > 1 {
		r.Findings = append(r.Findings, Finding{ID: "multiple_tunnels", Severity: "info", Summary: "Several virtual interfaces exist. This alone does not indicate a conflict."})
	}
	for _, rt := range r.Snapshot.Routes {
		p, ok := ParsePrefix(rt.Destination)
		if strings.HasPrefix(rt.Interface, "utun") && (rt.Destination == "default" || ok && p.Bits() <= 1) {
			family := rt.Family
			if family == "" && ok {
				if p.Addr().Is4() {
					family = "ipv4"
				} else {
					family = "ipv6"
				}
			}
			if defaults[family] == nil {
				defaults[family] = map[string]bool{}
			}
			defaults[family][rt.Interface] = true
		}
	}
	multipleDefaults := false
	for _, interfaces := range defaults {
		if len(interfaces) > 1 {
			multipleDefaults = true
		}
	}
	if multipleDefaults {
		r.Findings = append(r.Findings, Finding{ID: "multiple_tunnel_defaults", Severity: "warning", Summary: "Multiple tunnels have default-like routes. Check sample lookups and VPN exit-node settings; coexistence may still be intentional."})
	}
	for _, res := range r.Snapshot.Resolvers {
		for _, ip := range res.Servers {
			if ip != "100.100.100.100" || res.Interface == "" {
				continue
			}
			for _, q := range r.Lookups {
				if q.Target == ip && q.Interface != "" && q.Interface != res.Interface {
					r.Findings = append(r.Findings, Finding{ID: "tailscale_dns_route", Severity: "warning", Summary: "The system route to Tailscale DNS differs from its resolver interface. Verify MagicDNS using the system resolver."})
				}
			}
		}
	}
	seen := map[string]string{}
	for _, rt := range r.Snapshot.Routes {
		p, ok := ParsePrefix(rt.Destination)
		if !ok || p.Bits() <= 1 || p.Bits() == p.Addr().BitLen() || p.Addr().IsLinkLocalUnicast() || p.Addr().IsMulticast() {
			continue
		}
		key := p.String()
		if prev := seen[key]; prev != "" && prev != rt.Interface {
			r.Findings = append(r.Findings, Finding{ID: "overlapping_prefix", Severity: "warning", Summary: "The same network prefix is present on different interfaces; scoped routing may be intentional.", Evidence: []string{prev, rt.Interface, key}})
		}
		seen[key] = rt.Interface
	}
	if len(r.Snapshot.Errors) > 0 {
		r.Findings = append(r.Findings, Finding{ID: "incomplete", Severity: "warning", Summary: "Some network observations could not be collected. No clean-state verdict is available."})
	}
}

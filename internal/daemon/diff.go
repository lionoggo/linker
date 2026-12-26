package daemon

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// profileChanges lists what applying b over a adds, removes and updates,
// item by item: nodes, subscriptions, groups, rule lists, rules, network
// policies, nicknames, chains, DNS hosts and policies, and settings by
// their profile key. Only names: no values, so no secret ever shows.
func profileChanges(a, b *profile.Profile) []api.ChangeItem {
	var out []api.ChangeItem
	nodeName := func(e profile.ProxyEntry) string {
		if n, err := e.Resolve(); err == nil {
			return n.Name
		}
		return e.Name
	}
	out = append(out, diffNamed("node", a.Proxies, b.Proxies, nodeName)...)
	out = append(out, diffNamed("subscription", a.Subscriptions, b.Subscriptions, func(s profile.Subscription) string { return s.Name })...)
	out = append(out, diffNamed("group", a.Groups, b.Groups, func(g profile.Group) string { return g.Name })...)
	out = append(out, diffNamed("rule_list", a.RuleSets, b.RuleSets, func(r profile.RuleSet) string { return r.Name })...)
	out = append(out, diffRules(a.Rules, b.Rules)...)
	out = append(out, diffNamed("override", a.Overrides, b.Overrides, func(o profile.Override) string { return o.Name })...)
	out = append(out, diffNamed("network_policy", a.NetworkPolicies, b.NetworkPolicies, func(n profile.NetworkPolicy) string { return n.Name })...)
	out = append(out, diffMap("nickname", a.Nicknames, b.Nicknames)...)
	out = append(out, diffMap("via", a.Via, b.Via)...)
	out = append(out, diffMap("dns_host", a.DNS.Hosts, b.DNS.Hosts)...)
	out = append(out, diffNamed("dns_server", a.DNS.Servers, b.DNS.Servers, func(s profile.DNSServer) string { return s.Name })...)
	out = append(out, diffNamed("dns_policy", a.DNS.Policy, b.DNS.Policy, func(p profile.DNSPolicy) string { return p.Match })...)
	// Everything else, by its key in profile.yaml.
	for _, s := range []struct {
		key  string
		a, b any
	}{
		{"mode", a.Mode, b.Mode}, {"global", a.Global, b.Global}, {"lines_from", a.LinesFrom, b.LinesFrom}, {"lines_off", a.LinesOff, b.LinesOff},
		{"listen", a.Listen, b.Listen}, {"allow_lan", a.AllowLAN, b.AllowLAN}, {"lan_auth", a.LANAuth, b.LANAuth}, {"tun", a.TUN, b.TUN},
		{"tun_preserve_tailscale", a.TUNPreserveTailscale, b.TUNPreserveTailscale}, {"fake_ip", a.FakeIP, b.FakeIP},
		{"test_url", a.TestURL, b.TestURL}, {"browser_listen", a.BrowserListen, b.BrowserListen},
		{"socks_listen", a.SOCKSListen, b.SOCKSListen}, {"http_listen", a.HTTPListen, b.HTTPListen},
		{"ipv6", a.IPv6, b.IPv6}, {"ipv6_allow_ula", a.IPv6AllowULA, b.IPv6AllowULA}, {"tun_stack", a.TUNStack, b.TUNStack}, {"tun_mtu", a.TUNMTU, b.TUNMTU}, {"tun_strict_route", a.TUNStrictRoute, b.TUNStrictRoute},
		{"fake_ip_filter", a.FakeIPFilter, b.FakeIPFilter},
		{"dns.remote", a.DNS.Remote, b.DNS.Remote}, {"dns.remote_detour", a.DNS.RemoteDetour, b.DNS.RemoteDetour}, {"dns.direct", a.DNS.Direct, b.DNS.Direct}, {"dns.proxy_server", a.DNS.ProxyServer, b.DNS.ProxyServer},
		{"android", a.Android, b.Android}, {"gateway", a.Gateway, b.Gateway}, {"tailscale", a.Tailscale, b.Tailscale},
	} {
		if !sameJSON(s.a, s.b) {
			out = append(out, api.ChangeItem{Action: "update", Kind: "setting", Name: s.key})
		}
	}
	// The DNS fields not listed above.
	da, db := a.DNS, b.DNS
	da.Hosts, db.Hosts, da.Policy, db.Policy, da.Remote, db.Remote, da.Direct, db.Direct = nil, nil, nil, nil, nil, nil, nil, nil
	da.Servers, db.Servers = nil, nil
	da.RemoteDetour, db.RemoteDetour = "", ""
	if !sameJSON(da, db) {
		out = append(out, api.ChangeItem{Action: "update", Kind: "setting", Name: "dns"})
	}
	return out
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// diffNamed compares two lists of named items: added, removed, and
// updated (same name, other content), in the order of the new list, then
// removals in the old one's.
func diffNamed[T any](kind string, a, b []T, name func(T) string) []api.ChangeItem {
	old := map[string]T{}
	for _, x := range a {
		old[name(x)] = x
	}
	var out []api.ChangeItem
	seen := map[string]bool{}
	for _, y := range b {
		n := name(y)
		seen[n] = true
		x, ok := old[n]
		switch {
		case !ok:
			out = append(out, api.ChangeItem{Action: "add", Kind: kind, Name: n})
		case !sameJSON(x, y):
			out = append(out, api.ChangeItem{Action: "update", Kind: kind, Name: n})
		}
	}
	for _, x := range a {
		if n := name(x); !seen[n] {
			seen[n] = true
			out = append(out, api.ChangeItem{Action: "remove", Kind: kind, Name: n})
		}
	}
	return out
}

func diffMap[V any](kind string, a, b map[string]V) []api.ChangeItem {
	var out []api.ChangeItem
	for _, k := range slices.Sorted(maps.Keys(b)) {
		x, ok := a[k]
		switch {
		case !ok:
			out = append(out, api.ChangeItem{Action: "add", Kind: kind, Name: k})
		case !sameJSON(x, b[k]):
			out = append(out, api.ChangeItem{Action: "update", Kind: kind, Name: k})
		}
	}
	for _, k := range slices.Sorted(maps.Keys(a)) {
		if _, ok := b[k]; !ok {
			out = append(out, api.ChangeItem{Action: "remove", Kind: kind, Name: k})
		}
	}
	return out
}

// diffRules lists rules added and removed by their text, and a move when
// the same rules come in another order.
func diffRules(a, b []string) []api.ChangeItem {
	var out []api.ChangeItem
	count := func(l []string) map[string]int {
		m := map[string]int{}
		for _, r := range l {
			m[r]++
		}
		return m
	}
	ca, cb := count(a), count(b)
	for _, r := range b {
		if ca[r] < cb[r] {
			out = append(out, api.ChangeItem{Action: "add", Kind: "rule", Name: r})
			ca[r]++
		}
	}
	ca = count(a)
	for _, r := range a {
		if cb[r] < ca[r] {
			out = append(out, api.ChangeItem{Action: "remove", Kind: "rule", Name: r})
			cb[r]++
		}
	}
	if len(out) == 0 && !slices.Equal(a, b) {
		out = append(out, api.ChangeItem{Action: "move", Kind: "rule", Name: "order"})
	}
	return out
}

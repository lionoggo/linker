package profile

import (
	"fmt"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/node"
	"gopkg.in/yaml.v3"
)

// ImportWarning describes a part of a foreign config that was not carried over.
type ImportWarning struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
	// Code: as node.SkippedItem's, for a line Linker cannot connect with.
	Code string `json:"code,omitempty"`
}

// FromClash converts a Clash / mihomo config into a Linker profile. Parts
// Linker cannot express are dropped and reported as warnings.
func FromClash(body []byte) (*Profile, []ImportWarning, error) {
	p, warns, err := ClashForImport(body)
	if err != nil {
		return nil, nil, err
	}
	d := Default()
	if p.Mode == "" {
		p.Mode = d.Mode
	}
	p.TestURL = d.TestURL
	p.DNS.Remote, p.DNS.Direct = d.DNS.Remote, d.DNS.Direct
	return p, warns, nil
}

// ClashForImport is FromClash for a whole-config import: settings of this
// computer the config does not set (mode, test URL, DNS servers) are left
// empty, for ImportLocal to fill from the current profile.
func ClashForImport(body []byte) (*Profile, []ImportWarning, error) {
	c, err := node.ParseClash(body)
	if err != nil {
		return nil, nil, err
	}
	if len(c.Proxies) == 0 && len(c.ProxyGroups) == 0 && len(c.ProxyProviders) == 0 {
		return nil, nil, fmt.Errorf("clash config has no proxies or proxy-groups")
	}
	p := Default()
	p.Groups = nil
	p.Rules = nil
	p.DNS = DNS{}  // only the hosts and nameserver-policy the config sets
	p.TestURL = "" // the config does not set one
	var warns []ImportWarning
	p.Mode = "" // only what the config sets
	switch strings.ToLower(c.Mode) {
	case "rule":
		p.Mode = ModeRule
	case "global":
		p.Mode = ModeGlobal
	case "direct":
		p.Mode = ModeDirect
	}
	known := map[string]bool{PolicyDirect: true, PolicyReject: true}
	subs, swarns := clashProviders(c.ProxyProviders, c.GlobalUA)
	warns = append(warns, swarns...)
	p.Subscriptions = subs
	isSub := map[string]bool{}
	for _, s := range subs {
		isSub[s.Name] = true
	}
	via := map[string]string{}
	for _, cp := range c.Proxies {
		n, err := node.FromClash(cp)
		if err != nil {
			reason, code := node.ClashReason(fmt.Sprint(cp["name"]), err)
			warns = append(warns, ImportWarning{Item: "proxy " + fmt.Sprint(cp["name"]), Reason: reason, Code: code})
			continue
		}
		if known[n.Name] {
			warns = append(warns, ImportWarning{Item: "proxy " + n.Name, Reason: "duplicate name"})
			continue
		}
		known[n.Name] = true
		p.Proxies = append(p.Proxies, ProxyEntry{Node: *n})
		if d, _ := cp["dialer-proxy"].(string); d != "" {
			via[n.Name] = d
		}
	}
	for _, g := range c.ProxyGroups {
		name, _ := g["name"].(string)
		if name != "" {
			known[name] = true
		}
	}
	var relays []clashRelay
	for _, g := range c.ProxyGroups {
		cg := node.ClashProxy(g)
		grp, gw := clashGroup(g)
		if fmt.Sprint(g["type"]) == "relay" {
			// Decided below, once every dialer-proxy is known.
			relays = append(relays, clashRelay{at: len(p.Groups), warns: gw})
			gw = nil
		}
		warns = append(warns, gw...)
		name := grp.Name
		for _, m := range stringList(cg["proxies"]) {
			m = normalizePolicy(m)
			if !known[m] {
				warns = append(warns, ImportWarning{Item: "group " + name, Reason: fmt.Sprintf("member %q dropped (not imported)", m)})
				continue
			}
			grp.Proxies = append(grp.Proxies, m)
		}
		for _, u := range stringList(cg["use"]) {
			if !isSub[u] {
				warns = append(warns, ImportWarning{Item: "group " + name, Reason: fmt.Sprintf("proxy-provider %q dropped (not imported)", u)})
				continue
			}
			grp.Use = append(grp.Use, u)
		}
		p.Groups = append(p.Groups, grp)
	}
	for _, n := range slices.Sorted(maps.Keys(via)) {
		d := normalizePolicy(via[n])
		if !known[d] || d == PolicyDirect || d == PolicyReject {
			warns = append(warns, ImportWarning{Item: "proxy " + n, Reason: fmt.Sprintf("dialer-proxy %q dropped (not imported)", via[n])})
			continue
		}
		if p.Via == nil {
			p.Via = map[string]string{}
		}
		p.Via[n] = d
	}
	nodes := map[string]bool{}
	for _, e := range p.Proxies {
		nodes[e.Node.Name] = true
	}
	for _, r := range relays {
		warns = append(warns, r.chain(p, nodes)...)
	}
	providers := make([]string, 0, len(c.RuleProviders))
	for name := range c.RuleProviders {
		providers = append(providers, name)
	}
	slices.Sort(providers)
	for _, name := range providers {
		rs, w := clashRuleSet(name, c.RuleProviders[name])
		if w != nil {
			warns = append(warns, *w)
			continue
		}
		p.RuleSets = append(p.RuleSets, rs)
	}
	listeners, lwarns := clashListeners(c.Listeners)
	warns = append(warns, lwarns...)
	listenerNames := map[string]bool{}
	for _, l := range listeners {
		listenerNames[l.Name] = true
	}
	// checkLine imports one rule line, of the rules or of a sub-rule table
	// (item names it in warnings), if Linker can carry it over.
	checkLine := func(item, line string) bool {
		r, err := ParseRule(line)
		if err != nil {
			warns = append(warns, ImportWarning{Item: item + line, Reason: err.Error()})
			return false
		}
		if r.Type == RuleSubRule {
			if _, ok := c.SubRules[r.Sub]; !ok {
				warns = append(warns, ImportWarning{Item: item + line, Reason: fmt.Sprintf("sub-rule %q not in the config", r.Sub)})
				return false
			}
		} else if !known[r.Policy] {
			warns = append(warns, ImportWarning{Item: item + line, Reason: fmt.Sprintf("policy %q not imported", r.Policy)})
			return false
		}
		missing, listener := "", ""
		r.Walk(func(c Rule) {
			if c.Type == RuleRuleSet && missing == "" && !slices.ContainsFunc(p.RuleSets, func(rs RuleSet) bool { return rs.Name == c.Value }) {
				missing = c.Value
			}
			if c.Type == RuleInboundName && !listenerNames[c.Value] {
				listener = c.Value
			}
		})
		switch {
		case missing != "":
			warns = append(warns, ImportWarning{Item: item + line, Reason: fmt.Sprintf("rule-provider %q not imported", missing)})
			return false
		case listener != "":
			warns = append(warns, ImportWarning{Item: item + line, Reason: fmt.Sprintf("listener %q not imported", listener)})
			return false
		}
		return true
	}
	for _, name := range slices.Sorted(maps.Keys(c.SubRules)) {
		if !listenerName.MatchString(name) || known[name] {
			warns = append(warns, ImportWarning{Item: "sub-rule " + name, Reason: "name must be letters, digits, - or _, and not a proxy or group's"})
			continue
		}
		lines := []string{}
		for _, line := range c.SubRules[name] {
			if checkLine("sub-rule "+name+": ", line) {
				r, _ := ParseRule(line)
				lines = append(lines, r.Line)
			}
		}
		if len(lines) == 0 && len(c.SubRules[name]) > 0 {
			continue // every line was dropped (and listed)
		}
		if p.SubRules == nil {
			p.SubRules = map[string][]string{}
		}
		p.SubRules[name] = lines
	}
	// A SUB-RULE whose table was not imported goes with it.
	dropMissingTables(p, &warns)
	for _, line := range c.Rules {
		if checkLine("rule ", line) {
			r, _ := ParseRule(line)
			if r.Type == RuleSubRule && p.SubRules[r.Sub] == nil {
				warns = append(warns, ImportWarning{Item: "rule " + line, Reason: fmt.Sprintf("sub-rule %q not imported", r.Sub)})
				continue
			}
			p.Rules = append(p.Rules, r.Line)
		}
	}
	for _, l := range listeners {
		switch {
		case l.Rules != "" && p.SubRules[l.Rules] == nil:
			warns = append(warns, ImportWarning{Item: "listener " + l.Name, Reason: fmt.Sprintf("sub-rule %q not imported: it uses the main rules", l.Rules)})
			l.Rules = ""
		case l.Policy != "" && !known[l.Policy]:
			warns = append(warns, ImportWarning{Item: "listener " + l.Name, Reason: fmt.Sprintf("proxy %q not imported: it uses the main rules", l.Policy)})
			l.Policy = ""
		}
		p.Listeners = append(p.Listeners, l)
	}
	warns = append(warns, importClashDNS(p, c, known)...)
	if len(p.Rules) == 0 {
		final := PolicyDirect
		if len(p.Groups) > 0 {
			final = p.Groups[0].Name
		}
		p.Rules = []string{"MATCH," + final}
	}
	return p, warns, nil
}

func yamlTarget(n *yaml.Node) *yaml.Node {
	for depth := 0; n != nil && n.Kind == yaml.AliasNode; depth++ {
		if depth >= 32 {
			return nil
		}
		n = n.Alias
	}
	return n
}

type yamlStringPair struct {
	key    string
	values []string
}

// yamlPairs preserves order and resolves aliases rather than mistaking an
// anchor's name (such as "direct") for a DNS setting.
func yamlPairs(n *yaml.Node) []yamlStringPair {
	if n = yamlTarget(n); n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var out []yamlStringPair
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := yamlTarget(n.Content[i]), yamlTarget(n.Content[i+1])
		if k == nil || k.Kind != yaml.ScalarNode {
			out = append(out, yamlStringPair{})
			continue
		}
		item := yamlStringPair{key: k.Value}
		if v == nil {
			out = append(out, item)
			continue
		}
		switch v.Kind {
		case yaml.ScalarNode:
			if v.Tag != "!!null" {
				item.values = []string{v.Value}
			}
		case yaml.SequenceNode:
			for _, entry := range v.Content {
				entry = yamlTarget(entry)
				if entry == nil || entry.Kind != yaml.ScalarNode || entry.Tag == "!!null" {
					item.values = nil
					break
				}
				item.values = append(item.values, entry.Value)
			}
		}
		out = append(out, item)
	}
	return out
}

// clashPolicyMatches splits a mihomo nameserver-policy key into Linker
// matches. A key may list several, separated by commas; a bare word after
// "geosite:" or "rule-set:" takes that prefix ("geosite:cn,private" is
// geosite:cn and geosite:private), while domains stay domains
// ("geosite:cn,+.example.com"). A "*" is one label in mihomo, so any key
// with one becomes a WILDCARD match ("*.example.com" matches
// a.example.com only), never a domain suffix.
// Each result is the match as written (with its inherited prefix) and
// Linker's spelling of it.
func clashPolicyMatches(key string) [][2]string {
	var out [][2]string
	prefix := ""
	for _, m := range strings.Split(key, ",") {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		switch k, _, ok := strings.Cut(m, ":"); {
		case ok:
			prefix = k + ":"
		case prefix != "" && !strings.ContainsAny(m, ".*"):
			m = prefix + m
		}
		if !strings.Contains(m, ":") && strings.Contains(strings.TrimPrefix(m, "+."), "*") {
			out = append(out, [2]string{m, "WILDCARD:" + strings.TrimSuffix(strings.ToLower(m), ".")})
			continue
		}
		out = append(out, [2]string{m, NormalizeDNSMatch(m)})
	}
	return out
}

// clashListeners converts Clash Meta's listeners: mixed, socks and http
// ones, on ports Linker does not use itself (Default); the other kinds
// are dropped with a warning.
func clashListeners(items []map[string]any) ([]Listener, []ImportWarning) {
	var out []Listener
	var warns []ImportWarning
	taken := Default().builtinPorts()
	names := map[string]bool{}
	for i, m := range items {
		name, _ := m["name"].(string)
		item := "listener " + name
		if name == "" {
			item = fmt.Sprintf("listeners[%d]", i)
		}
		typ, _ := m["type"].(string)
		typ = strings.ToLower(typ)
		if !slices.Contains(ListenerTypes, typ) {
			warns = append(warns, ImportWarning{Item: item, Reason: fmt.Sprintf("type %q is not supported: Linker's listeners are mixed, socks or http (enhanced mode replaces tun, redir and tproxy)", typ)})
			continue
		}
		if !listenerName.MatchString(name) || names[name] {
			warns = append(warns, ImportWarning{Item: item, Reason: "needs a unique name of letters, digits, - or _"})
			continue
		}
		port := 0
		switch v := m["port"].(type) {
		case int:
			port = v
		case string:
			port, _ = strconv.Atoi(v)
		}
		if port <= 0 || port > 65535 {
			warns = append(warns, ImportWarning{Item: item, Reason: "needs a port"})
			continue
		}
		if other, ok := taken[port]; ok {
			warns = append(warns, ImportWarning{Item: item, Reason: fmt.Sprintf("port %d is Linker's %s", port, other)})
			continue
		}
		host, _ := m["listen"].(string)
		if host == "" {
			host = "0.0.0.0" // Clash Meta's default
		}
		l := Listener{Name: name, Type: typ, Listen: net.JoinHostPort(host, strconv.Itoa(port))}
		l.Rules, _ = m["rule"].(string)
		l.Policy, _ = m["proxy"].(string)
		if l.Rules != "" && l.Policy != "" {
			l.Policy = "" // Clash Meta: proxy wins over rule; Linker takes one
			warns = append(warns, ImportWarning{Item: item, Reason: "has rule and proxy: kept the sub-rule"})
		}
		users, _ := m["users"].([]any)
		for _, u := range users {
			um, _ := u.(map[string]any)
			user, _ := um["username"].(string)
			pass := fmt.Sprint(um["password"])
			if user == "" || um["password"] == nil {
				continue
			}
			l.Users = append(l.Users, ListenerUser{Username: user, Password: pass})
		}
		names[name] = true
		taken[port] = item
		out = append(out, l)
	}
	return out, warns
}

// dropMissingTables removes, from p's sub-rule tables, SUB-RULE rules
// that enter a table p does not have, until none is left.
func dropMissingTables(p *Profile, warns *[]ImportWarning) {
	for again := true; again; {
		again = false
		for _, name := range slices.Sorted(maps.Keys(p.SubRules)) {
			kept := p.SubRules[name][:0]
			for _, line := range p.SubRules[name] {
				if r, err := ParseRule(line); err == nil && r.Type == RuleSubRule && p.SubRules[r.Sub] == nil {
					*warns = append(*warns, ImportWarning{Item: "sub-rule " + name + ": " + line, Reason: fmt.Sprintf("sub-rule %q not imported", r.Sub)})
					again = true
					continue
				}
				kept = append(kept, line)
			}
			p.SubRules[name] = kept
		}
	}
}

// importClashDNS carries over hosts, dns.nameserver-policy,
// dns.fake-ip-filter and dns.proxy-server-nameserver.
func importClashDNS(p *Profile, c *node.ClashConfig, policies map[string]bool) []ImportWarning {
	var warns []ImportWarning
	if c.DNS.RespectRules {
		warns = append(warns, ImportWarning{Item: "dns.respect-rules", Reason: "dynamic DNS egress is not imported; use a named resolver with an explicit via"})
	}
	if c.DNS.PreferH3 {
		warns = append(warns, ImportWarning{Item: "dns.prefer-h3", Reason: "HTTP/3 preference is not imported; configure an explicit h3 endpoint if needed"})
	}
	for _, field := range []string{"nameserver", "default-nameserver", "proxy-server-nameserver-policy", "direct-nameserver", "direct-nameserver-follow-policy", "fallback", "fallback-filter", "fake-ip-filter-mode"} {
		if _, ok := c.DNS.Other[field]; ok {
			warns = append(warns, ImportWarning{Item: "dns." + field, Reason: "not imported; check DNS settings before using this configuration"})
		}
	}
	for _, kv := range yamlPairs(&c.Hosts) {
		name, vals := kv.key, kv.values
		e, errs := hostEntries(map[string]HostValue{normalizeHostName(name): vals})
		if len(errs) > 0 || len(e) == 0 {
			reason := "not a name mapped to addresses or a domain"
			if len(errs) > 0 {
				reason = errs[0].Error()
			}
			warns = append(warns, ImportWarning{Item: "hosts " + name, Reason: reason})
			continue
		}
		if p.DNS.Hosts == nil {
			p.DNS.Hosts = map[string]HostValue{}
		}
		p.DNS.Hosts[normalizeHostName(name)] = vals
	}
	ruleSets := map[string]bool{}
	for _, rs := range p.RuleSets {
		ruleSets[rs.Name] = true
	}
	dnsPolicies := &c.DNS.NameserverPolicy
	if n := yamlTarget(dnsPolicies); dnsPolicies.Kind != 0 && (n == nil || n.Kind != yaml.MappingNode) {
		warns = append(warns, ImportWarning{Item: "nameserver-policy", Reason: "expected a mapping; DNS policies were not imported"})
	}
	for _, kv := range yamlPairs(dnsPolicies) {
		key, servers := kv.key, kv.values
		item := "nameserver-policy " + key
		if strings.Contains(key, "://") {
			item = "nameserver-policy" // a rule reference might contain a private URL
		}
		warn := func(reason string) { warns = append(warns, ImportWarning{Item: item, Reason: reason}) }
		if key == "" || key == "<<" {
			warn("unsupported mapping key or YAML merge; entry not imported")
			continue
		}
		if len(servers) == 0 {
			warn("expected a DNS server or a list of DNS servers; entry not imported")
			continue
		}
		if len(servers) > 1 {
			if c.DNS.RespectRules || slices.ContainsFunc(servers, func(s string) bool { return strings.Contains(s, "#") }) {
				warn("a list with DNS egress directives cannot be represented by a single resolver; entry not imported")
				continue
			}
			warn("only the first server is used")
		}
		var matches []string
		for _, pm := range clashPolicyMatches(key) {
			m := pm[0] // as the config writes it, for warnings
			pol := DNSPolicy{Match: pm[1]}
			kind, v := pol.SplitMatch()
			switch {
			case kind == DNSMatchRuleSet && !ruleSets[v]:
				if strings.Contains(m, "://") {
					warn("URL-based rule-provider reference is not imported")
				} else {
					warns = append(warns, ImportWarning{Item: "nameserver-policy " + m, Reason: fmt.Sprintf("rule-provider %q not imported", v)})
				}
				continue
			case kind == DNSMatchSuffix && !validDomain(v), kind == DNSMatchWildcard && !validWildcard(v):
				reason := "only domains (example.com, +.example.com), wildcards (*.example.com, www.*.example.com), geosite: and rule-set: are supported"
				if strings.Contains(m, "://") {
					warn(reason)
				} else {
					warns = append(warns, ImportWarning{Item: "nameserver-policy " + m, Reason: reason})
				}
				continue
			}
			matches = append(matches, pol.Match)
		}
		if len(matches) == 0 {
			continue
		}
		pol, err := importClashResolver(p, strings.TrimSpace(servers[0]), policies, c.DNS.RespectRules, c.DNS.PreferH3)
		if err != nil {
			warn(err.Error())
			continue
		}
		for _, match := range matches {
			pol.Match = match
			p.DNS.Policy = append(p.DNS.Policy, pol)
		}
	}
	for _, e := range c.DNS.FakeIPFilter {
		f, ok := ParseFakeIPFilter(e)
		switch {
		case !ok:
			warns = append(warns, ImportWarning{Item: "fake-ip-filter " + e, Reason: "only example.com, +.example.com, .example.com, *.example.com, geosite: and rule-set: are supported"})
		case f.Kind == FakeIPFilterRuleSet && !ruleSets[f.Value]:
			warns = append(warns, ImportWarning{Item: "fake-ip-filter " + e, Reason: fmt.Sprintf("rule-provider %q not imported", f.Value)})
		case len(p.FakeIPFilter) >= MaxFakeIPFilter:
			warns = append(warns, ImportWarning{Item: "fake-ip-filter " + e, Reason: fmt.Sprintf("only the first %d entries are kept", MaxFakeIPFilter)})
		default:
			p.FakeIPFilter = append(p.FakeIPFilter, strings.TrimSpace(e))
		}
	}
	for _, e := range c.DNS.ProxyServerNameserver {
		// mihomo's options after # (#PROXY, #h3=true, ...) do not carry over.
		addr, opts, _ := strings.Cut(strings.TrimSpace(e), "#")
		if err := CheckDNSServer(addr); err != nil || strings.HasPrefix(addr, "dhcp://") {
			warns = append(warns, ImportWarning{Item: "proxy-server-nameserver " + shownServers([]string{addr}), Reason: "not a DNS server Linker uses (udp, tcp, tls, https, quic, h3 or system)"})
			continue
		}
		if opts != "" {
			warns = append(warns, ImportWarning{Item: "proxy-server-nameserver " + shownServers([]string{addr}), Reason: "its options after # are not imported"})
		}
		p.DNS.ProxyServer = append(p.DNS.ProxyServer, addr)
	}
	return warns
}

func importClashResolver(p *Profile, addr string, policies map[string]bool, respectRules, preferH3 bool) (DNSPolicy, error) {
	raw, via, explicit := strings.Cut(addr, "#")
	if preferH3 && dnsURLScheme(raw) == "https" {
		return DNSPolicy{}, fmt.Errorf("HTTP/3 preference cannot be retained for this HTTPS resolver; entry not imported")
	}
	if !explicit {
		if respectRules {
			return DNSPolicy{}, fmt.Errorf("entry uses respect-rules; dynamic DNS egress is not imported")
		}
		if !importableDNSAddress(raw) {
			return DNSPolicy{}, fmt.Errorf("unsupported DNS endpoint or URL options; entry not imported")
		}
		return DNSPolicy{Server: raw}, nil
	}
	// A fragment can name a proxy, a NIC, #RULES, or transport settings
	// (such as #proxy&ecs=...). Never strip it and send the DNS directly.
	if via == "" || strings.EqualFold(via, "RULES") || strings.ContainsAny(via, "&=#") || !policies[via] {
		return DNSPolicy{}, fmt.Errorf("DNS fragment is not a supported explicit outbound; entry not imported")
	}
	if !strings.Contains(raw, "://") {
		if ip, err := netip.ParseAddr(raw); err == nil && ip.Is6() {
			raw = "[" + raw + "]"
		}
		raw = "udp://" + raw
	}
	if _, err := ParseDNSResolverURL(raw, via); err != nil {
		return DNSPolicy{}, fmt.Errorf("DNS detour not imported: %w", err)
	}
	for _, s := range p.DNS.Servers {
		if s.URL == raw && s.Via == via {
			return DNSPolicy{Resolver: s.Name}, nil
		}
	}
	s := DNSServer{Name: fmt.Sprintf("mihomo-dns-%d", len(p.DNS.Servers)+1), URL: raw, Via: via}
	// Use the ordinary resolve machinery to inspect the effective group
	// graph (including node chains). The imported rules may still lack a
	// final rule, so validate just the outbound graph here.
	trial := *p
	trial.Mode, trial.Rules, trial.DNS = ModeRule, nil, DNS{Servers: []DNSServer{s}}
	trial.SubRules, trial.Listeners = nil, nil
	if _, err := trial.Resolve(nil); err != nil {
		return DNSPolicy{}, fmt.Errorf("DNS detour cannot be preserved with the imported policies (check its members and DIRECT paths); entry not imported")
	}
	p.DNS.Servers = append(p.DNS.Servers, s)
	return DNSPolicy{Resolver: s.Name}, nil
}

// importableDNSAddress rejects URL options the legacy compiler would
// silently discard. An ordinary hostname is still valid in a DNS URL.
func importableDNSAddress(addr string) bool {
	if CheckDNSServer(addr) != nil {
		return false
	}
	if addr == "system" || addr == "local" {
		return true
	}
	if !strings.Contains(addr, "://") {
		addr = "udp://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.ForceQuery || u.RawQuery != "" || u.User != nil || strings.Contains(addr, "#") {
		return false
	}
	return u.Path == "" || u.Scheme == "https" || u.Scheme == "h3"
}

// clashGroup converts a Clash proxy group without its members: type,
// strategy, test URL, interval, tolerance, timeout and filter.
func clashGroup(g map[string]any) (Group, []ImportWarning) {
	var warns []ImportWarning
	name := fmt.Sprint(g["name"])
	grp := Group{Name: name}
	switch t := fmt.Sprint(g["type"]); t {
	case "select":
		grp.Type = GroupSelect
	case "url-test":
		grp.Type = GroupURLTest
	case "fallback":
		grp.Type = GroupFallback
	case "smart":
		// mihomo's Smart variant. Linker scores members its own way;
		// its tuning options do not carry over.
		grp.Type = GroupSmart
		for _, k := range []string{"uselightgbm", "collectdata", "strategy", "policy-priority", "sample-rate", "prefer-asn"} {
			if _, ok := g[k]; ok {
				warns = append(warns, ImportWarning{Item: "group " + name, Reason: fmt.Sprintf("smart option %s is not imported; Linker scores members by recent connections and health checks", k)})
			}
		}
	case "load-balance":
		grp.Type = GroupLoadBalance
		switch st, _ := g["strategy"].(string); st {
		case "round-robin":
			grp.Strategy = StrategyRoundRobin
		case "", "consistent-hashing": // Clash's default
			grp.Strategy = StrategyConsistentHashing
		case "sticky-sessions":
			grp.Strategy = StrategyConsistentHashing
			warns = append(warns, ImportWarning{Item: "group " + name, Reason: "sticky-sessions imported as consistent-hashing (by site, not by source and site)"})
		default:
			grp.Strategy = StrategyRoundRobin
			warns = append(warns, ImportWarning{Item: "group " + name, Reason: fmt.Sprintf("strategy %q imported as round-robin", st)})
		}
	default:
		warns = append(warns, ImportWarning{Item: "group " + name, Reason: fmt.Sprintf("type %q imported as select", t)})
		grp.Type = GroupSelect
	}
	if u, ok := g["url"].(string); ok {
		grp.URL = u
	}
	if iv := clashInt(g["interval"]); iv > 0 {
		grp.Interval = fmt.Sprintf("%ds", iv)
	}
	if grp.Type != GroupLoadBalance && grp.Type != GroupSmart {
		grp.Tolerance = clashInt(g["tolerance"])
	}
	if grp.Type == GroupFallback || grp.Type == GroupSmart {
		grp.Timeout = clashInt(g["timeout"]) // milliseconds, as Linker's
	}
	if f, ok := g["filter"].(string); ok && f != "" {
		grp.Filter = f
	}
	return grp, warns
}

// clashRelay is a relay group (mihomo: the connection goes through its
// proxies in order, the first one first), imported as a chain where it can
// be: relay [A, B, C] becomes C via B and B via A, and the group a select
// group of C alone, so rules naming it still work.
type clashRelay struct {
	at    int             // the group's index in Profile.Groups
	warns []ImportWarning // clashGroup's, for the select fallback
}

// chain makes r a chain in p, or leaves it the select group clashGroup
// made, with the reason, when its members are not all nodes (groups, a
// provider, DIRECT), are too few, appear twice or already connect through
// something (a dialer-proxy, or another relay).
func (r clashRelay) chain(p *Profile, nodes map[string]bool) []ImportWarning {
	g := &p.Groups[r.at]
	fallback := func(why string) []ImportWarning {
		for i := range r.warns {
			r.warns[i].Reason += "; it is not imported as a chain: " + why
		}
		return r.warns
	}
	m := g.Proxies
	switch {
	case len(g.Use) > 0:
		return fallback("it takes lines from a proxy-provider")
	case len(m) < 2:
		return fallback("it has fewer than two proxies")
	}
	seen := map[string]bool{}
	for _, n := range m {
		switch {
		case !nodes[n]:
			return fallback(fmt.Sprintf("%q is not a proxy", n))
		case seen[n]:
			return fallback(fmt.Sprintf("%q is in it twice", n))
		case p.Via[n] != "":
			return fallback(fmt.Sprintf("%q already connects through %q", n, p.Via[n]))
		}
		seen[n] = true
	}
	if p.Via == nil {
		p.Via = map[string]string{}
	}
	for i := 1; i < len(m); i++ {
		p.Via[m[i]] = m[i-1]
	}
	last := m[len(m)-1]
	g.Proxies, g.Type, g.Filter = []string{last}, GroupSelect, ""
	g.URL, g.Interval, g.Tolerance, g.Timeout = "", "", 0, 0
	hops := make([]string, len(m))
	for i, n := range m {
		hops[i] = fmt.Sprintf("%q", n)
	}
	return []ImportWarning{{Item: "group " + g.Name, Reason: fmt.Sprintf("relay imported as a chain: %s, then the site; %q connects this way wherever it is used", strings.Join(hops, " → "), last)}}
}

// clashRuleSet converts a Clash rule-provider; a warning says why it
// cannot be.
func clashRuleSet(name string, rp map[string]any) (RuleSet, *ImportWarning) {
	u, _ := rp["url"].(string)
	switch {
	case u == "" || fmt.Sprint(rp["type"]) != "http":
		return RuleSet{}, &ImportWarning{Item: "rule-provider " + name, Reason: "only http providers with a url are imported"}
	case fmt.Sprint(rp["format"]) == "mrs":
		return RuleSet{}, &ImportWarning{Item: "rule-provider " + name, Reason: "mrs lists are not supported; use its yaml or text version"}
	case strings.ContainsAny(name, ",/\\"):
		return RuleSet{}, &ImportWarning{Item: "rule-provider " + name, Reason: "a name cannot hold a comma or slash"}
	}
	rs := RuleSet{Name: name, URL: u, Format: RuleSetList}
	if iv := clashInt(rp["interval"]); iv > 0 {
		rs.Interval = fmt.Sprintf("%ds", iv)
	}
	return rs, nil
}

func clashInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return 0
}

func stringList(v any) []string {
	items, _ := v.([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, fmt.Sprint(it))
	}
	return out
}

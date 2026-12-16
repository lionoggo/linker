package profile

import (
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/node"
	"gopkg.in/yaml.v3"
)

// ImportWarning describes a part of a foreign config that was not carried over.
type ImportWarning struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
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
	if len(c.Proxies) == 0 && len(c.ProxyGroups) == 0 {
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
	via := map[string]string{}
	for _, cp := range c.Proxies {
		n, err := node.FromClash(cp)
		if err != nil {
			warns = append(warns, ImportWarning{Item: "proxy " + fmt.Sprint(cp["name"]), Reason: err.Error()})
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
	for _, g := range c.ProxyGroups {
		cg := node.ClashProxy(g)
		grp, gw := clashGroup(g)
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
	for _, line := range c.Rules {
		r, err := ParseRule(line)
		if err != nil {
			warns = append(warns, ImportWarning{Item: "rule " + line, Reason: err.Error()})
			continue
		}
		if !known[r.Policy] {
			warns = append(warns, ImportWarning{Item: "rule " + line, Reason: fmt.Sprintf("policy %q not imported", r.Policy)})
			continue
		}
		missing := ""
		r.Walk(func(c Rule) {
			if c.Type == RuleRuleSet && missing == "" && !slices.ContainsFunc(p.RuleSets, func(rs RuleSet) bool { return rs.Name == c.Value }) {
				missing = c.Value
			}
		})
		if missing != "" {
			warns = append(warns, ImportWarning{Item: "rule " + line, Reason: fmt.Sprintf("rule-provider %q not imported", missing)})
			continue
		}
		p.Rules = append(p.Rules, r.Line)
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

// importClashDNS carries over hosts, dns.nameserver-policy and
// dns.fake-ip-filter.
func importClashDNS(p *Profile, c *node.ClashConfig, policies map[string]bool) []ImportWarning {
	var warns []ImportWarning
	if c.DNS.RespectRules {
		warns = append(warns, ImportWarning{Item: "dns.respect-rules", Reason: "dynamic DNS egress is not imported; use a named resolver with an explicit via"})
	}
	if c.DNS.PreferH3 {
		warns = append(warns, ImportWarning{Item: "dns.prefer-h3", Reason: "HTTP/3 preference is not imported; configure an explicit h3 endpoint if needed"})
	}
	for _, field := range []string{"nameserver", "default-nameserver", "proxy-server-nameserver", "proxy-server-nameserver-policy", "direct-nameserver", "direct-nameserver-follow-policy", "fallback", "fallback-filter", "fake-ip-filter-mode"} {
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
		// mihomo allows several matches in one key, separated by commas;
		// "geosite:cn,private" means geosite:cn and geosite:private.
		prefix := ""
		var matches []string
		for _, m := range strings.Split(key, ",") {
			m = strings.TrimSpace(m)
			if k, _, ok := strings.Cut(m, ":"); ok {
				prefix = k + ":"
			} else {
				m = prefix + m
			}
			pol := DNSPolicy{Match: NormalizeDNSMatch(m)}
			kind, v := pol.SplitMatch()
			switch {
			case kind == DNSMatchRuleSet && !ruleSets[v]:
				if strings.Contains(m, "://") {
					warn("URL-based rule-provider reference is not imported")
				} else {
					warns = append(warns, ImportWarning{Item: "nameserver-policy " + m, Reason: fmt.Sprintf("rule-provider %q not imported", v)})
				}
				continue
			case kind == DNSMatchSuffix && !validDomain(v):
				warn("only domain suffixes, geosite: and rule-set: are supported")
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
	if _, ok := g["use"]; ok {
		warns = append(warns, ImportWarning{Item: "group " + name, Reason: "proxy-providers (use) are not imported; add them as subscriptions"})
	}
	return grp, warns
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

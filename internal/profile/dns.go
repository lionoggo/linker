package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// HostValue is what a hosts entry maps a name to: one or more IP
// addresses, or one other domain name (an alias). In YAML it is a single
// string or a list.
type HostValue []string

// UnmarshalYAML accepts a string or a list of strings.
func (h *HostValue) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*h = HostValue{n.Value}
		return nil
	}
	var list []string
	if err := n.Decode(&list); err != nil {
		return err
	}
	*h = list
	return nil
}

// MarshalYAML writes a single value as a plain string.
func (h HostValue) MarshalYAML() (any, error) {
	if len(h) == 1 {
		return h[0], nil
	}
	return []string(h), nil
}

// UnmarshalJSON accepts a string or a list of strings.
func (h *HostValue) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*h = HostValue{s}
		return nil
	}
	var list []string
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("hosts value: want a string or a list of strings")
	}
	*h = list
	return nil
}

// MarshalJSON writes a list, so clients see one shape.
func (h HostValue) MarshalJSON() ([]byte, error) {
	return json.Marshal([]string(h))
}

// DNSPolicy sends queries for some names to a chosen DNS server, like
// Clash's nameserver-policy or Surge's server: option.
type DNSPolicy struct {
	// Match is a domain suffix ("corp.example.com" matches it and its
	// subdomains), "RULE-SET:<name>" (a rule_sets entry) or
	// "GEOSITE:<category>".
	Match string `yaml:"match" json:"match"`
	// Server is a DNS address as in dns.direct (udp, tcp, tls, https, quic,
	// h3, or "system"), or "direct" / "remote" for those resolvers.
	Server string `yaml:"server,omitempty" json:"server,omitempty"`
	// Resolver names a dns.servers entry instead of a Server address.
	// Older Linker builds reject this policy's missing server rather
	// than accidentally treating the resolver name as a DNS hostname.
	Resolver string `yaml:"resolver,omitempty" json:"resolver,omitempty"`
}

func (p *DNSPolicy) UnmarshalYAML(n *yaml.Node) error {
	if err := dnsYAMLFields(n, "DNS policy", "match", "server", "resolver"); err != nil {
		return err
	}
	type fields DNSPolicy
	if err := n.Decode((*fields)(p)); err != nil {
		return fmt.Errorf("DNS policy fields must be strings")
	}
	return nil
}

func (p *DNSPolicy) UnmarshalJSON(b []byte) error {
	type fields DNSPolicy
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*fields)(p)); err != nil {
		return fmt.Errorf("DNS policy: expected match and either server or resolver")
	}
	return nil
}

// DNSServer is a named resolver with an explicit outbound, independent of
// the traffic final policy. URL is sensitive configuration, not a label.
type DNSServer struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
	Via  string `yaml:"via" json:"via"`
}

func (s *DNSServer) UnmarshalYAML(n *yaml.Node) error {
	if err := dnsYAMLFields(n, "DNS resolver", "name", "url", "via"); err != nil {
		return err
	}
	type fields DNSServer
	if err := n.Decode((*fields)(s)); err != nil {
		return fmt.Errorf("DNS resolver fields must be strings")
	}
	return nil
}

func (s *DNSServer) UnmarshalJSON(b []byte) error {
	type fields DNSServer
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode((*fields)(s)); err != nil {
		return fmt.Errorf("DNS resolver: expected name, url and via")
	}
	return nil
}

func (d *DNS) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("dns on line %d must be a mapping", n.Line)
	}
	type fields DNS
	if err := n.Decode((*fields)(d)); err != nil {
		if _, badType := err.(*yaml.TypeError); badType {
			// yaml.v3 quotes malformed scalar values, which may be private URLs.
			return fmt.Errorf("dns on line %d: expected lists for direct, remote, servers and policy, and a mapping for hosts", n.Line)
		}
		return err
	}
	return nil
}

func (d *DNS) UnmarshalJSON(b []byte) error {
	// Unknown dns keys are ignored, as in YAML; entries stay strict.
	type fields DNS
	if err := json.Unmarshal(b, (*fields)(d)); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return fmt.Errorf("dns: expected lists for direct, remote, servers and policy, and a mapping for hosts")
		}
		return err // an entry's own error, such as an unknown policy key
	}
	return nil
}

func dnsYAMLFields(n *yaml.Node, what string, fields ...string) error {
	seen := map[*yaml.Node]bool{}
	var check func(*yaml.Node) error
	check = func(n *yaml.Node) error {
		if seen[n] {
			return nil // yaml.v3 itself rejects circular aliases when decoding.
		}
		seen[n] = true
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("%s on line %d must be a mapping", what, n.Line)
		}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Tag == "!!merge" {
				items := []*yaml.Node{n.Content[i+1]}
				if items[0].Kind == yaml.SequenceNode {
					items = items[0].Content
				}
				for _, item := range items {
					if item.Kind == yaml.AliasNode {
						item = item.Alias
					}
					if err := check(item); err != nil {
						return err
					}
				}
			} else if !slices.Contains(fields, key.Value) {
				return fmt.Errorf("%s on line %d: expected only %s", what, key.Line, strings.Join(fields, ", "))
			}
		}
		return nil
	}
	return check(n)
}

func (d DNS) Resolver(name string) (DNSServer, bool) {
	for _, s := range d.Servers {
		if s.Name == name {
			return s, true
		}
	}
	return DNSServer{}, false
}

// DNS policy match kinds.
const (
	DNSMatchSuffix  = "suffix"
	DNSMatchRuleSet = "rule-set"
	DNSMatchGeoSite = "geosite"
)

// DNS policy servers that name the profile's own resolvers.
const (
	DNSServerDirect = "direct"
	DNSServerRemote = "remote"
)

// SplitMatch returns the kind and value of a normalized Match.
func (d DNSPolicy) SplitMatch() (kind, value string) {
	if k, v, ok := strings.Cut(d.Match, ":"); ok {
		switch strings.ToUpper(k) {
		case "RULE-SET":
			return DNSMatchRuleSet, v
		case "GEOSITE":
			return DNSMatchGeoSite, v
		}
	}
	return DNSMatchSuffix, d.Match
}

// NormalizeDNSMatch turns the Clash and Surge spellings of a DNS policy
// match into Linker's: "+.example.com", "*.example.com" and
// ".example.com" become "example.com", "geosite:cn" becomes "GEOSITE:cn"
// and "rule-set:x" becomes "RULE-SET:x".
func NormalizeDNSMatch(m string) string {
	m = strings.TrimSpace(m)
	if k, v, ok := strings.Cut(m, ":"); ok {
		switch strings.ToUpper(k) {
		case "RULE-SET", "RULESET":
			return "RULE-SET:" + strings.TrimSpace(v)
		case "GEOSITE":
			return "GEOSITE:" + strings.ToLower(strings.TrimSpace(v))
		}
		return m
	}
	m = strings.ToLower(m)
	for _, p := range []string{"+.", "*.", "."} {
		if strings.HasPrefix(m, p) {
			m = strings.TrimPrefix(m, p)
			break
		}
	}
	return strings.TrimSuffix(m, ".")
}

// normalizeHostName lower-cases a hosts key and drops a trailing dot.
func normalizeHostName(n string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
}

// Normalize lower-cases hosts names and rewrites DNS policy matches to
// Linker's spelling (see NormalizeDNSMatch).
func (d *DNS) Normalize() {
	if len(d.Hosts) > 0 {
		hosts := make(map[string]HostValue, len(d.Hosts))
		for k, v := range d.Hosts {
			vals := make(HostValue, 0, len(v))
			for _, s := range v {
				if s = strings.TrimSpace(s); s != "" {
					vals = append(vals, s)
				}
			}
			hosts[normalizeHostName(k)] = vals
		}
		d.Hosts = hosts
	}
	for i := range d.Policy {
		d.Policy[i].Match = NormalizeDNSMatch(d.Policy[i].Match)
		d.Policy[i].Server = strings.TrimSpace(d.Policy[i].Server)
		d.Policy[i].Resolver = strings.TrimSpace(d.Policy[i].Resolver)
	}
	for i := range d.Servers {
		s := &d.Servers[i]
		s.Name, s.URL, s.Via = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL), strings.TrimSpace(s.Via)
	}
}

// HostMatch is how a hosts name matches queries.
type HostMatch string

// Host match kinds.
const (
	// HostExact matches the name itself.
	HostExact HostMatch = "exact"
	// HostSubdomains ("*.example.com") matches subdomains, not the name.
	HostSubdomains HostMatch = "subdomains"
	// HostDomainAndSubdomains ("+.example.com") matches both.
	HostDomainAndSubdomains HostMatch = "domain+subdomains"
)

// HostEntry is one validated hosts mapping.
type HostEntry struct {
	// Key is the name as written, e.g. "*.dev.test".
	Key string
	// Domain is the name without its wildcard prefix.
	Domain string
	Match  HostMatch
	// IPs are the addresses the name resolves to; empty for an alias.
	IPs []netip.Addr
	// Alias is the domain connections go to instead, when the entry maps
	// to a name. Aliases that lead to another hosts entry with addresses
	// are flattened into IPs.
	Alias string
}

// Matches reports whether a query name matches the entry.
func (h HostEntry) Matches(name string) bool {
	name = normalizeHostName(name)
	switch h.Match {
	case HostExact:
		return name == h.Domain
	case HostSubdomains:
		return strings.HasSuffix(name, "."+h.Domain)
	default:
		return name == h.Domain || strings.HasSuffix(name, "."+h.Domain)
	}
}

// IPv4 returns the entry's IPv4 addresses.
func (h HostEntry) IPv4() []netip.Addr {
	var out []netip.Addr
	for _, ip := range h.IPs {
		if ip.Is4() {
			out = append(out, ip)
		}
	}
	return out
}

// IPv6 returns the entry's IPv6 addresses.
func (h HostEntry) IPv6() []netip.Addr {
	var out []netip.Addr
	for _, ip := range h.IPs {
		if !ip.Is4() {
			out = append(out, ip)
		}
	}
	return out
}

func validDomain(d string) bool {
	if d == "" || len(d) > 253 || strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") || strings.Contains(d, "..") {
		return false
	}
	for _, r := range d {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
		default:
			return false
		}
	}
	return true
}

// hostEntries validates dns.hosts and orders it by precedence: exact names
// first, then wildcards from the most specific (longest) domain.
func hostEntries(hosts map[string]HostValue) ([]HostEntry, []error) {
	var errs []error
	var out []HostEntry
	for key, vals := range hosts {
		e := HostEntry{Key: key, Domain: key, Match: HostExact}
		switch {
		case strings.HasPrefix(key, "*."):
			e.Domain, e.Match = key[2:], HostSubdomains
		case strings.HasPrefix(key, "+."):
			e.Domain, e.Match = key[2:], HostDomainAndSubdomains
		}
		if !validDomain(e.Domain) {
			errs = append(errs, fmt.Errorf("dns.hosts %q: want a domain, *.domain or +.domain", key))
			continue
		}
		if len(vals) == 0 {
			errs = append(errs, fmt.Errorf("dns.hosts %q: no address or domain", key))
			continue
		}
		bad := false
		for _, v := range vals {
			ip, err := netip.ParseAddr(v)
			if err == nil {
				e.IPs = append(e.IPs, ip.Unmap())
				continue
			}
			alias := normalizeHostName(v)
			if !validDomain(alias) {
				errs = append(errs, fmt.Errorf("dns.hosts %q: %q is not an IP address or a domain", key, v))
				bad = true
				break
			}
			if len(vals) > 1 {
				errs = append(errs, fmt.Errorf("dns.hosts %q: a name maps to IP addresses or to one domain, not both", key))
				bad = true
				break
			}
			if alias == e.Domain {
				errs = append(errs, fmt.Errorf("dns.hosts %q: maps to itself", key))
				bad = true
				break
			}
			e.Alias = alias
		}
		if !bad {
			out = append(out, e)
		}
	}
	slices.SortFunc(out, func(a, b HostEntry) int {
		if (a.Match == HostExact) != (b.Match == HostExact) {
			if a.Match == HostExact {
				return -1
			}
			return 1
		}
		if len(a.Domain) != len(b.Domain) {
			return len(b.Domain) - len(a.Domain)
		}
		return strings.Compare(a.Key, b.Key)
	})
	// An alias whose target is itself mapped to addresses resolves to those
	// addresses: the core asks the direct resolver for an alias target, not
	// the hosts list, so follow the chain here.
	for i := range out {
		seen := map[string]bool{out[i].Key: true}
		for out[i].Alias != "" {
			t, ok := LookupHost(out, out[i].Alias)
			if !ok || seen[t.Key] {
				if ok {
					errs = append(errs, fmt.Errorf("dns.hosts %q: aliases form a loop", out[i].Key))
				}
				break
			}
			seen[t.Key] = true
			if len(t.IPs) > 0 {
				out[i].IPs, out[i].Alias = t.IPs, ""
				break
			}
			out[i].Alias = t.Alias
		}
	}
	return out, errs
}

// LookupHost returns the hosts entry that answers name, by precedence.
func LookupHost(entries []HostEntry, name string) (HostEntry, bool) {
	for _, e := range entries {
		if e.Matches(name) {
			return e, true
		}
	}
	return HostEntry{}, false
}

// CheckDNSServer validates a DNS server address: "system" (or "local"), a
// bare IP, or udp/tcp/tls/https/quic/h3 URL.
func CheckDNSServer(addr string) error {
	if addr == "system" || addr == "local" {
		return nil
	}
	if addr == "" {
		return fmt.Errorf("empty DNS server")
	}
	if !strings.Contains(addr, "://") {
		addr = "udp://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() == "" {
		return fmt.Errorf("want a DNS address such as 1.1.1.1, tls://8.8.8.8 or https://1.1.1.1/dns-query")
	}
	switch u.Scheme {
	case "udp", "tcp", "tls", "https", "quic", "h3":
	default:
		return fmt.Errorf("unsupported DNS scheme %q; want udp, tcp, tls, https, quic or h3", u.Scheme)
	}
	return nil
}

func validDNSResolverName(s string) bool {
	if s == "" || len(s) > 64 || strings.EqualFold(s, DNSServerDirect) || strings.EqualFold(s, DNSServerRemote) {
		return false
	}
	for i, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || i > 0 && (ch == '-' || ch == '_')) {
			return false
		}
	}
	return true
}

func dnsURLScheme(raw string) string {
	scheme, _, ok := strings.Cut(raw, "://")
	if !ok {
		return ""
	}
	return strings.ToLower(scheme)
}

// ParseDNSResolverURL accepts the dialable transports with an IP literal.
// A hostname would need another resolver, independently of the DNS policy.
// Do not include the URL (even malformed) in errors: its path can be secret.
func ParseDNSResolverURL(raw, via string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("want a DNS URL without user info, query or fragment")
	}
	switch u.Scheme {
	case "udp", "tcp", "tls", "quic", "https", "h3":
	default:
		return nil, fmt.Errorf("want a udp, tcp, tls, quic, https or h3 DNS URL")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.Zone() != "" || ip.Is6() && !strings.HasPrefix(u.Host, "[") {
		return nil, fmt.Errorf("want a unicast IP literal in the DNS URL (no bootstrap resolver)")
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() || ip.String() == "255.255.255.255" {
		return nil, fmt.Errorf("want a unicast IP literal in the DNS URL (no bootstrap resolver)")
	}
	if ip == netip.MustParseAddr("100.100.100.100") || ip == netip.MustParseAddr("fd7a:115c:a1e0::53") {
		if via != PolicyDirect || (u.Scheme != "udp" && u.Scheme != "tcp") {
			return nil, fmt.Errorf("Tailscale MagicDNS requires UDP or TCP and via DIRECT")
		}
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, fmt.Errorf("DNS port must be between 1 and 65535")
		}
	}
	if u.Path != "" && u.Scheme != "https" && u.Scheme != "h3" {
		return nil, fmt.Errorf("only HTTPS and HTTP/3 DNS URLs may contain a path")
	}
	if u.Path == "/…" {
		return nil, fmt.Errorf("enter the full DNS URL, not its masked display value")
	}
	return u, nil
}

// DNSDetourPolicies returns the nodes and groups a named DNS detour can
// dial, including nested members and node chains. It also visits built-ins
// so validation can detect a path to DIRECT, not just a top-level member.
func (r *Resolved) DNSDetourPolicies() map[string]bool {
	next := make(map[string][]string, len(r.Groups)+len(r.Chains))
	for _, g := range r.Groups {
		next[g.Name] = g.Members
	}
	for node, via := range r.Chains {
		next[node] = []string{via}
	}
	seen := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, n := range next[name] {
			visit(n)
		}
	}
	for _, s := range r.DNS.Servers {
		if s.Via != "" && s.Via != PolicyDirect {
			visit(s.Via)
		}
	}
	return seen
}

func (r *Resolved) checkDNSDetours(policies map[string]string) []error {
	var errs []error
	for i, s := range r.DNS.Servers {
		if s.Via == "" {
			errs = append(errs, fmt.Errorf("dns.servers[%d]: via is required (a node, group, DIRECT or REJECT)", i))
		} else if _, ok := policies[s.Via]; !ok {
			errs = append(errs, fmt.Errorf("dns.servers[%d]: via does not name a known node or group", i))
		}
	}
	protected := r.DNSDetourPolicies()
	if protected[PolicyDirect] {
		errs = append(errs, fmt.Errorf("dns.servers: a proxy detour can reach DIRECT through a group or node chain; remove that member or set via: DIRECT explicitly"))
	}
	for _, g := range r.Groups {
		if protected[g.Name] && (g.Type == GroupLoadBalance || g.Type == GroupSmart) {
			errs = append(errs, fmt.Errorf("dns.servers: group %q chooses by destination; use a node or a select, fallback or url-test group for shared DNS and traffic egress", g.Name))
		}
		if protected[g.Name] && g.Pick == PickSpeed {
			errs = append(errs, fmt.Errorf("dns.servers: group %q uses background speed picking; remove pick: speed to keep an explicit REJECT selection", g.Name))
		}
	}
	return errs
}

// checkDNS validates hosts and DNS policies of p.
func (p *Profile) checkDNS(ruleSets map[string]bool) ([]HostEntry, []error) {
	hosts, errs := hostEntries(p.DNS.Hosts)
	if len(p.DNS.Extra) > 0 {
		// Loading keeps unknown keys so Linker still starts and the profile
		// can be fixed, but a typo such as "policys" would silently drop
		// every policy: the configuration does not validate until fixed.
		keys := make([]string, 0, len(p.DNS.Extra))
		for k := range p.DNS.Extra {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		errs = append(errs, fmt.Errorf("dns: unknown key %s; expected only direct, remote, hosts, servers, policy", strings.Join(keys, ", ")))
	}
	for _, s := range p.DNS.Remote {
		if err := CheckDNSServer(s); err != nil {
			errs = append(errs, fmt.Errorf("dns.remote: %w", err))
		}
	}
	for _, s := range p.DNS.Direct {
		if err := CheckDNSServer(s); err != nil {
			errs = append(errs, fmt.Errorf("dns.direct: %w", err))
		}
	}
	servers := map[string]bool{}
	for i, s := range p.DNS.Servers {
		switch {
		case !validDNSResolverName(s.Name):
			errs = append(errs, fmt.Errorf("dns.servers[%d]: name must be a unique short identifier (letters, digits, hyphen or underscore; not direct or remote)", i))
		case servers[s.Name]:
			errs = append(errs, fmt.Errorf("dns.servers[%d]: duplicate resolver name %q", i, s.Name))
		}
		servers[s.Name] = true
		if _, err := ParseDNSResolverURL(s.URL, s.Via); err != nil {
			errs = append(errs, fmt.Errorf("dns.servers[%d]: %w", i, err))
		}
	}
	for i, pol := range p.DNS.Policy {
		kind, v := pol.SplitMatch()
		switch {
		case v == "":
			errs = append(errs, fmt.Errorf("dns.policy[%d]: match is empty", i))
		case kind == DNSMatchSuffix && !validDomain(v):
			errs = append(errs, fmt.Errorf("dns.policy[%d]: match %q, want a domain suffix, RULE-SET:<name> or GEOSITE:<category>", i, pol.Match))
		case kind == DNSMatchRuleSet && !ruleSets[v]:
			errs = append(errs, fmt.Errorf("dns.policy[%d]: unknown rule set %q", i, v))
		}
		switch {
		case pol.Resolver != "" && pol.Server != "":
			errs = append(errs, fmt.Errorf("dns.policy[%d]: set only one of server or resolver", i))
		case pol.Resolver != "":
			if !servers[pol.Resolver] {
				errs = append(errs, fmt.Errorf("dns.policy[%d]: unknown resolver", i))
			}
		case pol.Server != DNSServerDirect && pol.Server != DNSServerRemote:
			if _, fragment, ok := strings.Cut(pol.Server, "#"); ok && fragment != "" {
				errs = append(errs, fmt.Errorf("dns.policy[%d]: URL fragments do not select an outbound; use a named resolver with via, or remove the fragment to keep the previous direct behavior", i))
				continue
			}
			if err := CheckDNSServer(pol.Server); err != nil {
				errs = append(errs, fmt.Errorf("dns.policy[%d]: %w", i, err))
			}
		}
	}
	return hosts, errs
}

// StripLegacyDNSFragments removes a "#..." fragment from dns.policy server
// URLs and reports the matches it changed. Older Linker builds imported
// mihomo values such as "https://1.1.1.1/dns-query#Proxy" unchanged, and
// ignored the fragment: those servers were always used directly. Without
// this, such a saved profile no longer validates. New edits are still
// rejected, so nobody mistakes a fragment for an outbound choice.
func (p *Profile) StripLegacyDNSFragments() []string {
	var changed []string
	for i := range p.DNS.Policy {
		pol := &p.DNS.Policy[i]
		if pol.Resolver != "" || pol.Server == DNSServerDirect || pol.Server == DNSServerRemote {
			continue
		}
		if base, fragment, ok := strings.Cut(pol.Server, "#"); ok && fragment != "" {
			pol.Server = base
			changed = append(changed, pol.Match)
		}
	}
	return changed
}

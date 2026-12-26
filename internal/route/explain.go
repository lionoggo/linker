// Package route explains which rule and policy a request would hit,
// without sending it. Agents use it to answer "why does this go there?".
package route

import (
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/rulematch"
)

// Request describes a hypothetical connection.
type Request struct {
	Host     string `json:"host"`              // domain or IP
	Port     int    `json:"port,omitempty"`    // destination port
	Network  string `json:"network,omitempty"` // tcp (default) or udp
	Process  string `json:"process,omitempty"` // process name or full path
	User     string `json:"user,omitempty"`    // local proxy username (browser profile)
	SrcMAC   string `json:"src_mac,omitempty"`
	SrcIP    string `json:"src_ip,omitempty"`
	SrcPort  int    `json:"src_port,omitempty"`
	Protocol string `json:"protocol,omitempty"` // sniffed HTTP, HTTPS/TLS or QUIC
	// ASNPrefixes holds locally cached IP ownership data, supplied by the daemon.
	ASNPrefixes     map[string][]netip.Prefix `json:"-"`
	NetworkSnapshot *netinfo.Snapshot         `json:"-"`
	// IPs are resolved addresses of Host; IP rules use them unless no-resolve.
	IPs []string `json:"ips,omitempty"`
	// TailnetSuffix is the embedded tailnet's MagicDNS suffix, once the
	// running tailnet reported it; supplied by the daemon.
	TailnetSuffix string `json:"-"`
	// Listener and InPort say which local port the connection came in on:
	// a listener by name, or any of Linker's ports by number. Neither:
	// the main port (listen).
	Listener string `json:"listener,omitempty"`
	InPort   int    `json:"in_port,omitempty"`

	// RuleSets gives Linker's local copy of a rule set, by its name among
	// the copies: a profile rule set's name, or profile.GeoRuleSetName of
	// a geo set (geosite-openai). ok is false when there is no copy; err
	// when the copy cannot be read. Supplied by the daemon; nil: none.
	RuleSets func(name string) (m *rulematch.Matcher, ok bool, err error) `json:"-"`

	inType   string // the inbound's type, for IN-TYPE
	resolved bool   // an earlier rule made the core resolve the domain
}

// Step is one rule the explainer looked at.
type Step struct {
	Index int `json:"index"`
	// Table is the sub-rule table the rule is in ("" for the main rules).
	Table  string `json:"table,omitempty"`
	Rule   string `json:"rule"`
	Result string `json:"result"` // match, no-match, unknown
	Note   string `json:"note,omitempty"`
}

// Explanation is the outcome.
type Explanation struct {
	Mode string `json:"mode"`
	Rule string `json:"rule,omitempty"` // the matching rule line, empty in global/direct mode
	// RuleIndex is the matching rule's index in the profile's rules.
	RuleIndex *int   `json:"rule_index,omitempty"`
	Policy    string `json:"policy"` // policy named by the rule
	// Layer is the temporary rule (layer id) that matched, when one did;
	// RuleIndex is then empty.
	Layer string `json:"layer,omitempty"`
	// Listener is the listener the connection came in on (Request.Listener
	// or the one listening on Request.InPort).
	Listener string `json:"listener,omitempty"`
	// SubRule is the sub-rule table whose rule matched, SubIndex that
	// rule's index in it; RuleIndex is then the SUB-RULE that led there
	// (none for a listener's table).
	SubRule  string `json:"sub_rule,omitempty"`
	SubIndex *int   `json:"sub_index,omitempty"`
	// FellBack: the listener's sub-rule table matched nothing and has no
	// MATCH, so the main rules decided.
	FellBack bool `json:"fell_back,omitempty"`
	// Note says in words how the listener decided (its policy, or the
	// fall back to the main rules).
	Note  string   `json:"note,omitempty"`
	Chain []string `json:"chain,omitempty"` // policy -> selected member -> ... -> node
	Node  string   `json:"node,omitempty"`  // final node or DIRECT/REJECT
	// Via lists the proxies the connection to Node goes through (profile
	// via), first hop first.
	Via []string `json:"via,omitempty"`
	// Uncertain lists earlier rules that might have matched but cannot be
	// evaluated offline (GEOIP, GEOSITE, RULE-SET need rule-set data).
	Uncertain []Step `json:"uncertain,omitempty"`
	Steps     []Step `json:"steps,omitempty"`
}

// Selection returns the member a group currently uses ("" if unknown).
type Selection func(group string) string

// Explain walks the rules of r for req.
func Explain(r *profile.Resolved, req Request, sel Selection, verbose bool) (*Explanation, error) {
	if req.Host == "" {
		return nil, fmt.Errorf("host is required")
	}
	req.Network = strings.ToLower(req.Network)
	req.Protocol = strings.ToLower(req.Protocol)
	if req.SrcPort < 0 || req.SrcPort > 65535 {
		return nil, fmt.Errorf("source port must be between 1 and 65535")
	}
	switch req.Protocol {
	case "", "http", "https", "tls", "quic":
	default:
		return nil, fmt.Errorf("protocol must be HTTP, HTTPS, TLS or QUIC")
	}
	if req.Network == "" {
		req.Network = "tcp"
		if req.Protocol == "quic" {
			req.Network = "udp"
		}
	}
	if req.Network != "tcp" && req.Network != "udp" {
		return nil, fmt.Errorf("network must be tcp or udp")
	}
	if err := inbound(r, &req); err != nil {
		return nil, err
	}
	ex := &Explanation{Mode: r.Mode, Listener: req.Listener}
	// The tailnet's own addresses and names go to it in every mode, before
	// the rules (internal/compile tailnetRouteRules).
	if tailnet := r.TailnetPolicy(); tailnet != "" {
		switch res, step := tailnetStep(req, r.Tailscale.AcceptSearchDomain); res {
		case "match":
			ex.Rule, ex.Policy = step.Rule, tailnet
			if verbose {
				ex.Steps = append(ex.Steps, step)
			}
			ex.Chain, ex.Node = []string{tailnet}, tailnet
			return ex, nil
		case "unknown":
			ex.Uncertain = append(ex.Uncertain, step)
			if verbose {
				ex.Steps = append(ex.Steps, step)
			}
		}
	}
	switch r.Mode {
	case profile.ModeDirect:
		ex.Policy = profile.PolicyDirect
		ex.Note = listenerModeNote(req.Listener, r.Mode)
	case profile.ModeGlobal:
		ex.Policy = r.GlobalPolicy()
		ex.Note = listenerModeNote(req.Listener, r.Mode)
	default:
		ex.Policy = profile.PolicyDirect
		w := &walker{r: r, req: req, ex: ex, verbose: verbose}
		if l, ok := r.Listener(req.Listener); ok && req.Listener != "" {
			switch {
			case l.Policy != "":
				ex.Policy = l.Policy
				ex.Note = fmt.Sprintf("listener %s sends every connection to %s", l.Name, l.Policy)
				if use, ok := r.ListenerPolicy[l.Name]; ok {
					ex.Policy = use
					ex.Note = fmt.Sprintf("listener %s sends every connection to %s, which is gone (not in any subscription now): %s until it is back", l.Name, l.Policy, use)
				}
			case l.Rules != "":
				if w.table(l.Rules, r.SubRules[l.Rules], -1, 0) {
					break
				}
				ex.FellBack = true
				ex.Note = fmt.Sprintf("no rule of listener %s's sub-rule table %s matched and it has no MATCH: fell back to the main rules", l.Name, l.Rules)
				w.table("", r.Rules, -1, 0)
			default:
				w.table("", r.Rules, -1, 0)
			}
		} else {
			w.table("", r.Rules, -1, 0)
		}
	}
	ex.Chain, ex.Node = follow(r, ex.Policy, sel)
	ex.Via = hops(r, ex.Node, sel)
	return ex, nil
}

// listenerModeNote says that a listener's own routing waits for rule mode.
func listenerModeNote(listener, mode string) string {
	if listener == "" {
		return ""
	}
	return fmt.Sprintf("in %s mode every connection follows the mode; listener %s's rules or policy apply in rule mode only", mode, listener)
}

// walker walks rule tables for Explain.
type walker struct {
	r       *profile.Resolved
	req     Request
	ex      *Explanation
	verbose bool
}

// table walks rules, the main rules (name "") or a sub-rule table, and
// reports whether one matched. main is the index of the main rule (a
// SUB-RULE) that led into a sub-rule table, -1 when none did.
func (w *walker) table(name string, rules []profile.Rule, main, depth int) bool {
	for i, rule := range rules {
		// The core resolves a domain before the first IP rule (unless
		// no-resolve or fake IP); rule sets after it see the addresses.
		// A rule skipped for missing IP-ASN data inserts nothing.
		if needsResolve(rule) && !w.r.UsesFakeIP() && w.haveASN(rule) {
			w.req.resolved = true
		}
		res, note := match(rule, w.req)
		// The compiler disables the whole containing rule until its ASN
		// data exists, even if another OR condition could match.
		rule.Walk(func(part profile.Rule) {
			if part.Type == profile.RuleIPASN {
				if _, ok := w.req.ASNPrefixes[part.Value]; !ok {
					res, note = "unknown", "containing rule skipped until IP-ASN data is cached; run linker rulelist update"
				}
			}
		})
		st := Step{Index: i, Table: name, Rule: rule.Line, Result: res, Note: note}
		if rule.Type == profile.RuleSubRule && res == "match" && depth < profile.MaxSubRuleDepth {
			from := main
			if name == "" {
				from = i
			}
			st.Note = "entering sub-rule table " + rule.Sub
			w.step(st)
			if w.table(rule.Sub, w.r.SubRules[rule.Sub], from, depth+1) {
				return true
			}
			w.step(Step{Index: i, Table: name, Rule: rule.Line, Result: "no-match",
				Note: fmt.Sprintf("no rule of sub-rule table %s matched and it has no MATCH: back to the next rule", rule.Sub)})
			continue
		}
		w.step(st)
		if res == "unknown" {
			w.ex.Uncertain = append(w.ex.Uncertain, st)
			continue
		}
		if res == "match" {
			w.ex.Rule, w.ex.Policy = rule.Line, rule.Policy
			where := "rules"
			if name != "" {
				where = "sub_rules." + name
			}
			if g, ok := w.r.GoneAt(where, i); ok {
				w.ex.Note = fmt.Sprintf("the rule's line %s is gone (not in any subscription now): %s until it is back", g.Policy, g.Using)
			}
			idx := i
			if name != "" {
				sub := i
				w.ex.SubRule, w.ex.SubIndex = name, &sub
				idx = main
			}
			if idx >= 0 {
				w.ex.RuleIndex = &idx
			}
			return true
		}
	}
	return false
}

func (w *walker) step(st Step) {
	if w.verbose {
		w.ex.Steps = append(w.ex.Steps, st)
	}
}

func follow(r *profile.Resolved, policy string, sel Selection) ([]string, string) {
	chain := []string{policy}
	seen := map[string]bool{}
	cur := policy
	for {
		g, ok := r.Group(cur)
		if !ok || seen[cur] {
			return chain, cur
		}
		seen[cur] = true
		next := ""
		if sel != nil {
			next = sel(cur)
		}
		if next == "" && len(g.Members) > 0 {
			next = g.Members[0]
		}
		if next == "" {
			return chain, cur
		}
		chain = append(chain, next)
		cur = next
	}
}

// hops follows proxy chains back from node: the nodes its connection goes
// through, first hop first. A group in a chain counts as its current
// member (the first, for a load balancer).
func hops(r *profile.Resolved, node string, sel Selection) []string {
	var out []string
	seen := map[string]bool{node: true}
	for cur := node; r.Chains[cur] != ""; {
		_, hop := follow(r, r.Chains[cur], sel)
		if seen[hop] {
			break
		}
		seen[hop] = true
		out = append([]string{hop}, out...)
		cur = hop
	}
	return out
}

func match(rule profile.Rule, req Request) (string, string) {
	host := strings.ToLower(strings.TrimSuffix(req.Host, "."))
	hostIP, hostIsIP := parseIP(host)
	b := func(ok bool) (string, string) {
		if ok {
			return "match", ""
		}
		return "no-match", ""
	}
	v := strings.ToLower(rule.Value)
	switch rule.Type {
	case profile.RuleMatch:
		return "match", ""
	case profile.RuleAnd, profile.RuleOr, profile.RuleNot:
		return logical(rule, req)
	case profile.RuleSubRule:
		return match(rule.Conditions[0], req)
	case profile.RuleDomain:
		return b(!hostIsIP && host == v)
	case profile.RuleDomainSuffix:
		v = strings.TrimPrefix(v, ".")
		return b(!hostIsIP && (host == v || strings.HasSuffix(host, "."+v)))
	case profile.RuleDomainKeyword:
		return b(!hostIsIP && strings.Contains(host, v))
	case profile.RuleDomainRegex:
		re, err := regexp.Compile(rule.Value)
		return b(err == nil && !hostIsIP && re.MatchString(host))
	case profile.RuleIPCIDR:
		pfx, err := netip.ParsePrefix(rule.Value)
		if err != nil {
			return "no-match", "bad prefix"
		}
		ips := candidateIPs(hostIP, hostIsIP, req.IPs, rule.NoResolve)
		if len(ips) == 0 && !hostIsIP && !rule.NoResolve {
			return "unknown", "domain not resolved; pass --resolve or --ip"
		}
		for _, ip := range ips {
			if pfx.Contains(ip) {
				return "match", ""
			}
		}
		return "no-match", ""
	case profile.RuleSubnet:
		result, note := profile.EvalSubnet(rule.Value, req.NetworkSnapshot)
		return result.String(), note
	case profile.RuleIPASN:
		ips := candidateIPs(hostIP, hostIsIP, req.IPs, rule.NoResolve)
		if len(ips) == 0 {
			if rule.NoResolve {
				return "no-match", "domain skipped by no-resolve"
			}
			return "unknown", "domain not resolved; pass --resolve or --ip"
		}
		prefixes, ok := req.ASNPrefixes[rule.Value]
		if !ok {
			return "unknown", "IP-ASN needs cached rule-list data; run linker rulelist update"
		}
		for _, ip := range ips {
			for _, p := range prefixes {
				if p.Contains(ip) {
					return "match", "cached ASN IP ranges"
				}
			}
		}
		return "no-match", "cached ASN IP ranges"
	case profile.RuleSrcMAC:
		mac, err := net.ParseMAC(req.SrcMAC)
		if err != nil || len(mac) != 6 {
			return "no-match", "no source MAC given"
		}
		return b(mac.String() == rule.Value)
	case profile.RuleSrcIPCIDR:
		pfx, _ := netip.ParsePrefix(rule.Value)
		ip, ok := parseIP(req.SrcIP)
		if !ok {
			return "no-match", "no source IP given"
		}
		return b(pfx.Contains(ip))
	case profile.RuleGeoIP:
		if v == "private" || v == "lan" {
			ips := candidateIPs(hostIP, hostIsIP, req.IPs, rule.NoResolve)
			for _, ip := range ips {
				if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
					return "match", ""
				}
			}
			if len(ips) == 0 && !hostIsIP && !rule.NoResolve {
				return "unknown", "domain not resolved"
			}
			return "no-match", ""
		}
		ips := candidateIPs(hostIP, hostIsIP, req.IPs, rule.NoResolve)
		known := hostIsIP || rule.NoResolve || len(ips) > 0
		return inSet(req, profile.GeoRuleSetName("geoip-"+rule.Value), rule.Type, "", ips, known)
	case profile.RuleGeoSite, profile.RuleRuleSet:
		name := rule.Value
		if rule.Type == profile.RuleGeoSite {
			name = profile.GeoRuleSetName("geosite-" + rule.Value)
		}
		domain, ips, known := host, []netip.Addr(nil), true
		switch {
		case hostIsIP:
			domain, ips = "", []netip.Addr{hostIP}
		case req.resolved:
			// Addresses only when the core resolved the domain first.
			ips = candidateIPs(hostIP, false, req.IPs, false)
			known = len(ips) > 0
		}
		return inSet(req, name, rule.Type, domain, ips, known)
	case profile.RuleProcessName:
		if req.Process == "" {
			return "no-match", "no process given"
		}
		return b(filepath.Base(req.Process) == rule.Value)
	case profile.RuleProcessPath:
		return b(req.Process != "" && req.Process == rule.Value)
	case profile.RuleDstPort, profile.RuleSrcPort:
		port := req.Port
		if rule.Type == profile.RuleSrcPort {
			port = req.SrcPort
		}
		lo, hi, _ := profile.PortRange(rule.Value)
		if port == 0 {
			if rule.Type == profile.RuleSrcPort {
				return "unknown", "no source port given; pass --src-port"
			}
			return "no-match", "no port given"
		}
		return b(port >= lo && port <= hi)
	case profile.RuleProtocol:
		if v == "tcp" || v == "udp" {
			return b(strings.EqualFold(req.Network, v))
		}
		if (v == "quic" && req.Network != "udp") || (v != "quic" && req.Network != "tcp") {
			return "no-match", "different transport"
		}
		protocol := strings.ToLower(req.Protocol)
		if protocol == "" {
			return "unknown", "no sniffed protocol given; pass --protocol"
		}
		if protocol == "tls" {
			protocol = "https"
		}
		return b(protocol == v)
	case profile.RuleNetwork:
		return b(req.Network == v)
	case profile.RuleInboundUser:
		return b(req.User == rule.Value)
	case profile.RuleInboundName:
		return b(req.Listener == rule.Value)
	case profile.RuleInboundPort:
		lo, hi, _ := profile.PortRange(rule.Value)
		return b(req.InPort >= lo && req.InPort <= hi)
	case profile.RuleInboundType:
		if req.inType == "" {
			return "unknown", "the port's type is not known; pass --listener or --in-port"
		}
		return b(req.inType == v)
	}
	return "unknown", "unsupported rule type"
}

// logical evaluates AND, OR and NOT with three values: a condition that
// cannot be decided offline makes the whole rule unknown only when it
// could change the outcome.
func logical(rule profile.Rule, req Request) (string, string) {
	unknown := ""
	for _, c := range rule.Conditions {
		res, note := match(c, req)
		switch {
		case res == "unknown":
			if unknown == "" {
				unknown = note
			}
		case rule.Type == profile.RuleOr && res == "match":
			return "match", ""
		case rule.Type == profile.RuleAnd && res == "no-match":
			return "no-match", ""
		case rule.Type == profile.RuleNot:
			if res == "match" {
				return "no-match", ""
			}
			return "match", ""
		}
	}
	switch {
	case unknown != "":
		return "unknown", unknown
	case rule.Type == profile.RuleOr:
		return "no-match", ""
	}
	return "match", "" // AND: every condition matched
}

// inbound fills in which of Linker's local ports the request came in on:
// the listener and its port, the port's listener, or the main port.
func inbound(r *profile.Resolved, req *Request) error {
	if req.InPort < 0 || req.InPort > 65535 {
		return fmt.Errorf("in_port must be between 1 and 65535")
	}
	if req.Listener != "" {
		l, ok := r.Listener(req.Listener)
		if !ok {
			return fmt.Errorf("unknown listener %q", req.Listener)
		}
		_, port, _ := profile.ListenerPort(l.Listen)
		if req.InPort != 0 && req.InPort != port {
			return fmt.Errorf("listener %s listens on port %d, not %d", l.Name, port, req.InPort)
		}
		req.InPort, req.inType = port, l.Type
		return nil
	}
	for _, l := range r.Listeners {
		if _, port, _ := profile.ListenerPort(l.Listen); req.InPort != 0 && port == req.InPort {
			req.Listener, req.inType = l.Name, l.Type
			return nil
		}
	}
	for _, x := range []struct{ addr, typ string }{
		{r.Listen, profile.ListenerMixed}, {r.SOCKSListen, profile.ListenerSOCKS},
		{r.HTTPListen, profile.ListenerHTTP}, {r.BrowserListen, profile.ListenerMixed},
	} {
		if x.addr == "" {
			continue
		}
		_, port, err := profile.ListenerPort(x.addr)
		if err != nil {
			continue
		}
		if req.InPort == 0 && x.addr == r.Listen {
			req.InPort = port // neither given: the main port
		}
		if port == req.InPort {
			req.inType = x.typ
			return nil
		}
	}
	return nil // a port Linker does not listen on: no IN-TYPE
}

func parseIP(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

// inSet checks a GEOIP, GEOSITE or RULE-SET rule against Linker's local
// copy of its set. A set without a copy, or with rules that cannot be
// decided offline, stays unknown.
func inSet(req Request, name, typ, domain string, ips []netip.Addr, known bool) (string, string) {
	if req.RuleSets == nil {
		return "unknown", typ + " needs rule-set data"
	}
	m, ok, err := req.RuleSets(name)
	switch {
	case !ok:
		return "unknown", typ + " needs rule-set data"
	case err != nil:
		return "unknown", "Linker's copy of this set cannot be read"
	}
	res, why := m.Match(domain, ips, known)
	switch {
	case res != "unknown":
		return res, "Linker's copy of the set"
	case why == "addresses" && typ == profile.RuleGeoIP:
		return res, "domain not resolved; pass --resolve or --ip"
	case why == "addresses":
		return res, "the set has IP ranges and the domain is not resolved; pass --resolve or --ip"
	}
	return res, "the set has conditions that can only be decided on a real connection"
}

// haveASN: every IP-ASN condition in rule has its cached data.
func (w *walker) haveASN(rule profile.Rule) bool {
	ok := true
	rule.Walk(func(part profile.Rule) {
		if part.Type == profile.RuleIPASN {
			if _, have := w.req.ASNPrefixes[part.Value]; !have {
				ok = false
			}
		}
	})
	return ok
}

// needsResolve mirrors the compiler: an IP rule, or one containing an IP
// condition, makes the core resolve the domain first unless no-resolve.
func needsResolve(rule profile.Rule) bool {
	need := false
	rule.Walk(func(c profile.Rule) {
		switch c.Type {
		case profile.RuleIPCIDR, profile.RuleGeoIP, profile.RuleIPASN:
			need = need || !c.NoResolve
		}
	})
	return need
}

func candidateIPs(hostIP netip.Addr, hostIsIP bool, resolved []string, noResolve bool) []netip.Addr {
	if hostIsIP {
		return []netip.Addr{hostIP}
	}
	if noResolve {
		return nil
	}
	var out []netip.Addr
	for _, s := range resolved {
		if ip, ok := parseIP(s); ok {
			out = append(out, ip)
		}
	}
	return out
}

// TailnetRule is how an explanation names the tailnet's own routing (it is
// not one of the profile's rules).
const TailnetRule = "(tailnet)"

// tailnetRanges are the addresses a tailnet gives its nodes.
var tailnetRanges = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// tailnetStep says whether req goes to the tailnet before any rule: its
// addresses always do ("match"); a name does when it is one of the
// tailnet's MagicDNS names, which is only known for its own suffix
// ("match"), else for a name under ts.net (or, with search domains, a
// name without a dot) "unknown".
func tailnetStep(req Request, searchDomain bool) (string, Step) {
	step := Step{Index: -1, Rule: TailnetRule}
	ips := []string{req.Host}
	if _, isIP := parseIP(req.Host); !isIP {
		ips = req.IPs
	}
	for _, s := range ips {
		if a, ok := parseIP(s); ok {
			for _, r := range tailnetRanges {
				if r.Contains(a.Unmap()) {
					step.Result, step.Note = "match", "a tailnet address: it goes to the tailnet in every mode"
					return "match", step
				}
			}
		}
	}
	if _, isIP := parseIP(req.Host); isIP {
		return "no-match", step
	}
	host := strings.TrimSuffix(strings.ToLower(req.Host), ".")
	if req.TailnetSuffix != "" && hasSuffix(host, strings.ToLower(req.TailnetSuffix)) {
		step.Result, step.Note = "match", "a MagicDNS name of the tailnet: it goes to the tailnet in every mode"
		return "match", step
	}
	if hasSuffix(host, "ts.net") || (searchDomain && !strings.Contains(host, ".")) {
		step.Result, step.Note = "unknown", "goes to the tailnet if the tailnet knows this name (decided when it is resolved)"
		return "unknown", step
	}
	return "no-match", step
}

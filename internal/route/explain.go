// Package route explains which rule and policy a request would hit,
// without sending it. Agents use it to answer "why does this go there?".
package route

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
)

// Request describes a hypothetical connection.
type Request struct {
	Host     string `json:"host"`              // domain or IP
	Port     int    `json:"port,omitempty"`    // destination port
	Network  string `json:"network,omitempty"` // tcp (default) or udp
	Process  string `json:"process,omitempty"` // process name or full path
	User     string `json:"user,omitempty"`    // local proxy username (browser profile)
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
}

// Step is one rule the explainer looked at.
type Step struct {
	Index  int    `json:"index"`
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
	Layer string   `json:"layer,omitempty"`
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
	ex := &Explanation{Mode: r.Mode}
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
	case profile.ModeGlobal:
		ex.Policy = r.GlobalPolicy()
	default:
		ex.Policy = profile.PolicyDirect
		for i, rule := range r.Rules {
			res, note := match(rule, req)
			// The compiler disables the whole containing rule until its ASN
			// data exists, even if another OR condition could match.
			rule.Walk(func(part profile.Rule) {
				if part.Type == profile.RuleIPASN {
					if _, ok := req.ASNPrefixes[part.Value]; !ok {
						res, note = "unknown", "containing rule skipped until IP-ASN data is cached; run linker rulelist update"
					}
				}
			})
			st := Step{Index: i, Rule: rule.Line, Result: res, Note: note}
			if verbose {
				ex.Steps = append(ex.Steps, st)
			}
			if res == "unknown" {
				ex.Uncertain = append(ex.Uncertain, st)
				continue
			}
			if res == "match" {
				idx := i
				ex.Rule, ex.Policy, ex.RuleIndex = rule.Line, rule.Policy, &idx
				break
			}
		}
	}
	ex.Chain, ex.Node = follow(r, ex.Policy, sel)
	ex.Via = hops(r, ex.Node, sel)
	return ex, nil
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
		return "unknown", "GEOIP needs rule-set data"
	case profile.RuleGeoSite, profile.RuleRuleSet:
		return "unknown", rule.Type + " needs rule-set data"
	case profile.RuleProcessName:
		if req.Process == "" {
			return "no-match", "no process given"
		}
		return b(strings.EqualFold(filepath.Base(req.Process), rule.Value) ||
			strings.EqualFold(strings.TrimSuffix(filepath.Base(req.Process), ".exe"), strings.TrimSuffix(rule.Value, ".exe")))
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

func parseIP(s string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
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

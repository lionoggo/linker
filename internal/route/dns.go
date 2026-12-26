package route

import (
	"fmt"
	"strings"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// DNS steps, in the order the compiled DNS rules check them.
const (
	DNSStepHosts   = "hosts"    // dns.hosts answers
	DNSStepAlias   = "alias"    // a dns.hosts alias: fake IP, connections go to the target
	DNSStepPolicy  = "policy"   // a dns.policy server
	DNSStepLocal   = "local"    // a local name (.lan, .local, ...): direct resolver
	DNSStepDirect  = "direct"   // a rule sends the name direct: direct resolver
	DNSStepIPCheck = "ip-check" // direct resolver; real answer only if an IP rule covers it
	DNSStepFakeIP  = "fake-ip"  // a fake IP; the line resolves the name
	DNSStepFinal   = "final"    // the final resolver
	DNSStepIPv6Off = "ipv6-off" // IPv6 is off: an empty AAAA answer, nobody asked
)

// Reason codes. ReasonArgs keys are given after each.
const (
	DNSReasonHosts      = "hosts"          // key
	DNSReasonHostsEmpty = "hosts-empty"    // key, type: the entry has no records of the type
	DNSReasonAlias      = "alias"          // key, alias
	DNSReasonPolicy     = "policy"         // match
	DNSReasonLocal      = "local"          // suffix
	DNSReasonFakeFilter = "fake-ip-filter" // entry
	DNSReasonDirectRule = "direct-rule"    // rule
	DNSReasonIPCheck    = "ip-check"       // rule
	DNSReasonFakeIP     = "fake-ip"
	DNSReasonFinal      = "final" // server: direct or remote
	DNSReasonIPv6Off    = "ipv6-off"
	DNSReasonIPv6ULA    = "ipv6-ula" // ipv6_allow_ula: only a non-public direct answer is kept
)

// DNSExplanation says how Linker's DNS would answer a query.
type DNSExplanation struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// Step is which part of the DNS settings decides (DNSStep*).
	Step string `json:"step"`
	// Server is the resolver asked: "hosts", "direct", "remote",
	// "fake-ip", a dns.policy address, a named resolver, or "none" (an
	// empty answer without asking).
	Server string `json:"server"`
	// Address is the resolver's address as configured, when there is one.
	Address string `json:"address,omitempty"`
	// Via is the configured policy, not a measurement of the actual egress.
	Via string `json:"via,omitempty"`
	// Resolver is the named resolver, if the matching policy uses one.
	Resolver string `json:"resolver,omitempty"`
	// Match is the hosts key, dns.policy match or rule that decided.
	Match string `json:"match,omitempty"`
	// Reason is in English, for the CLI and agents; apps translate
	// ReasonCode (DNSReason*) with ReasonArgs instead.
	Reason     string            `json:"reason"`
	ReasonCode string            `json:"reason_code"`
	ReasonArgs map[string]string `json:"reason_args,omitempty"`
	// Hosts are the addresses dns.hosts gives (step hosts).
	Hosts []string `json:"hosts,omitempty"`
	// Alias is the domain connections to the name go to instead.
	Alias string `json:"alias,omitempty"`
	// FakeIP: the answer is a fake IP (enhanced mode).
	FakeIP bool `json:"fake_ip"`
	// Uncertain lists earlier entries that might have matched but need
	// rule-set data (RULE-SET, GEOSITE) to check offline.
	Uncertain []string `json:"uncertain,omitempty"`
}

var localSuffixes = []string{"lan", "local", "localdomain", "home.arpa", "ts.net"}

func hasSuffix(name, suffix string) bool {
	return name == suffix || strings.HasSuffix(name, "."+suffix)
}

// ExplainDNS walks the DNS settings of r for a query, in the order the
// compiled config checks them. It does not send the query.
func ExplainDNS(r *profile.Resolved, name, qtype string) (*DNSExplanation, error) {
	name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if _, ok := parseIP(name); ok {
		return nil, fmt.Errorf("%q is an IP address, not a name", name)
	}
	qtype = strings.ToUpper(qtype)
	if qtype == "" {
		qtype = "A"
	}
	ex := &DNSExplanation{Name: name, Type: qtype}
	addrQuery := qtype == "A" || qtype == "AAAA"
	fake := r.UsesFakeIP()
	reason := func(code, english string, args ...string) {
		ex.ReasonCode, ex.Reason = code, english
		for i := 0; i+1 < len(args); i += 2 {
			if ex.ReasonArgs == nil {
				ex.ReasonArgs = map[string]string{}
			}
			ex.ReasonArgs[args[i]] = args[i+1]
		}
	}
	direct := func(step, match, code, english string, args ...string) *DNSExplanation {
		ex.Step, ex.Match = step, match
		reason(code, english, args...)
		ex.Server, ex.Address = "direct", directAddress(r)
		return ex
	}

	// With IPv6 off, AAAA is answered empty; ipv6_allow_ula keeps the
	// non-public addresses.
	noIPv6 := func() *DNSExplanation {
		ex.Step, ex.Server = DNSStepIPv6Off, "none"
		reason(DNSReasonIPv6Off, "IPv6 is off, so the AAAA answer is empty")
		return withAlias(ex)
	}
	aaaaOff := qtype == "AAAA" && r.IPv6Off()

	if h, ok := profile.LookupHost(r.Hosts, name); ok {
		if h.Alias == "" {
			ex.Step, ex.Server, ex.Match = DNSStepHosts, "hosts", h.Key
			for _, ip := range h.IPs {
				if aaaaOff && profile.IsPublicIPv6(ip) {
					continue // left out of the answer
				}
				if (qtype == "A" && ip.Is4()) || (qtype == "AAAA" && !ip.Is4()) {
					ex.Hosts = append(ex.Hosts, ip.String())
				}
			}
			if len(ex.Hosts) == 0 {
				reason(DNSReasonHostsEmpty, fmt.Sprintf("dns.hosts maps %s; it has no %s records, so the answer is empty", h.Key, qtype), "key", h.Key, "type", qtype)
			} else {
				reason(DNSReasonHosts, "dns.hosts maps "+h.Key, "key", h.Key)
			}
			return ex, nil
		}
		ex.Alias = h.Alias
		if fake && aaaaOff {
			ex.Match = h.Key
			return noIPv6(), nil
		}
		if fake && addrQuery {
			ex.Step, ex.Server, ex.Match, ex.FakeIP = DNSStepAlias, "fake-ip", h.Key, true
			reason(DNSReasonAlias, fmt.Sprintf("dns.hosts maps %s to %s: the app gets a fake IP and connections go to %s", h.Key, h.Alias, h.Alias), "key", h.Key, "alias", h.Alias)
			return ex, nil
		}
	}

	if aaaaOff && !r.IPv6AllowULA {
		return noIPv6(), nil
	}

	for _, pol := range r.DNS.Policy {
		if kind, _ := pol.SplitMatch(); kind != profile.DNSMatchSuffix && kind != profile.DNSMatchWildcard {
			ex.Uncertain = append(ex.Uncertain, "dns.policy "+pol.Match+" (needs rule-set data)")
			continue
		}
		if pol.Matches(name) {
			ex.Step, ex.Match = DNSStepPolicy, pol.Match
			reason(DNSReasonPolicy, "dns.policy sends "+pol.Match+" to its own server", "match", pol.Match)
			if pol.Resolver != "" {
				s, ok := r.DNS.Resolver(pol.Resolver)
				if !ok {
					return nil, fmt.Errorf("dns.policy selects an unknown resolver")
				}
				ex.Server, ex.Resolver, ex.Address, ex.Via = s.Name, s.Name, s.URL, r.DNSServerVia(s)
				if ex.Via != s.Via {
					ex.Reason += fmt.Sprintf("; the line it asks through (%s) is gone, so queries fail until it is back", s.Via)
				}
				return withAlias(ex), nil
			}
			switch pol.Server {
			case profile.DNSServerDirect:
				ex.Server, ex.Address = "direct", directAddress(r)
			case profile.DNSServerRemote:
				ex.Server, ex.Address, ex.Via = remoteServer(r)
			default:
				ex.Server, ex.Address = pol.Server, pol.Server
			}
			return withAlias(ex), nil
		}
	}

	if fake {
		for _, s := range localSuffixes {
			if hasSuffix(name, s) {
				return withAlias(direct(DNSStepLocal, "."+s, DNSReasonLocal, "a local name keeps its real address", "suffix", "."+s)), nil
			}
		}
	}
	if fake {
		for _, e := range r.FakeIPFilter {
			f, ok := profile.ParseFakeIPFilter(e)
			if !ok {
				continue
			}
			hit := false
			switch f.Kind {
			case profile.FakeIPFilterExact:
				hit = name == f.Value
			case profile.FakeIPFilterSuffix:
				hit = hasSuffix(name, f.Value)
			case profile.FakeIPFilterSub:
				hit = strings.HasSuffix(name, "."+f.Value)
			case profile.FakeIPFilterOne:
				label, ok := strings.CutSuffix(name, "."+f.Value)
				hit = ok && label != "" && !strings.Contains(label, ".")
			default:
				ex.Uncertain = append(ex.Uncertain, "fake_ip_filter "+e+" (needs rule-set data)")
			}
			if hit {
				return withAlias(direct(DNSStepDirect, e, DNSReasonFakeFilter, "fake_ip_filter keeps its real address, so the direct resolver answers", "entry", e)), nil
			}
		}
	}
	server, addr, via := remoteServer(r)
	if (server == "remote" || fake) && r.Mode == profile.ModeRule {
		for _, rule := range r.Rules {
			if rule.Policy != profile.PolicyDirect {
				continue
			}
			switch rule.Type {
			case profile.RuleDomain, profile.RuleDomainSuffix:
				if res, _ := match(rule, Request{Host: name}); res == "match" {
					return withAlias(direct(DNSStepDirect, rule.Line, DNSReasonDirectRule, "a rule sends it direct, so the direct resolver answers", "rule", rule.Line)), nil
				}
			case profile.RuleGeoSite:
				ex.Uncertain = append(ex.Uncertain, rule.Line+" (needs rule-set data)")
			}
		}
	}
	if fake && aaaaOff && r.Mode == profile.ModeGlobal {
		return noIPv6(), nil // nobody is asked: the name goes to the line
	}
	if fake && aaaaOff {
		return withAlias(direct(DNSStepIPCheck, "", DNSReasonIPv6ULA,
			"IPv6 is off except private addresses: the direct resolver is asked, and only a private (ULA) address is kept; otherwise the answer is empty")), nil
	}
	if fake && addrQuery {
		if r.Mode == profile.ModeRule {
			for _, rule := range r.Rules {
				if isIPRule(rule) && !rule.NoResolve {
					return withAlias(direct(DNSStepIPCheck, rule.Line, DNSReasonIPCheck,
						"IP rules decide by the real address: the direct resolver is asked and its answer kept only if an IP rule covers it; otherwise the app gets a fake IP", "rule", rule.Line)), nil
				}
			}
		}
		ex.Step, ex.Server, ex.FakeIP = DNSStepFakeIP, "fake-ip", true
		reason(DNSReasonFakeIP, "enhanced mode answers with a fake IP; the line resolves the name at its end")
		return withAlias(ex), nil
	}
	ex.Step, ex.Server, ex.Address, ex.Via = DNSStepFinal, server, addr, via
	reason(DNSReasonFinal, "no hosts entry, dns.policy or rule decides, so the "+server+" resolver answers", "server", server)
	return withAlias(ex), nil
}

func isIPRule(rule profile.Rule) bool {
	return rule.Type == profile.RuleIPCIDR || rule.Type == profile.RuleGeoIP
}

func withAlias(ex *DNSExplanation) *DNSExplanation {
	if ex.Alias != "" {
		ex.Reason += fmt.Sprintf("; connections to it go to %s (dns.hosts)", ex.Alias)
	}
	return ex
}

func directAddress(r *profile.Resolved) string {
	d := "system"
	if len(r.DNS.Direct) > 0 {
		d = r.DNS.Direct[0]
	}
	if r.TUN && (d == "system" || d == "local") {
		return dhcpWithFallback
	}
	return d
}

// dhcpWithFallback is what "system" means in enhanced mode: the network's
// DNS server, with public servers answering when it does not (#290).
var dhcpWithFallback = "the network's DNS server (DHCP), with " + core.FallbackDNS1 + " and " + core.FallbackDNS2 + " when it does not answer"

// remoteServer is the final resolver: remote when configured (and not in
// direct mode), else direct.
func remoteServer(r *profile.Resolved) (server, address, via string) {
	if len(r.DNS.Remote) == 0 || r.Mode == profile.ModeDirect {
		return "direct", directAddress(r), ""
	}
	a := r.DNS.Remote[0]
	if r.TUN && (a == "system" || a == "local") {
		return "remote", dhcpWithFallback, ""
	}
	if a == "system" || a == "local" {
		return "remote", a, ""
	}
	if r.DNS.RemoteDirect() || profile.IsLoopbackDNS(profile.DNSServerHost(a)) {
		return "remote", a, "" // asked from this computer
	}
	via = r.GlobalPolicy()
	if r.Mode == profile.ModeRule {
		via = profile.PolicyDirect
		for _, rule := range r.Rules {
			if rule.Type == profile.RuleMatch {
				via = rule.Policy
			}
		}
	}
	if via == profile.PolicyDirect || via == profile.PolicyReject {
		via = ""
	}
	return "remote", a, via
}

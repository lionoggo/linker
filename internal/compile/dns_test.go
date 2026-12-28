package compile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func dnsRules(m map[string]any) []map[string]any {
	var out []map[string]any
	rs, _ := m["dns"].(map[string]any)["rules"].([]any)
	for _, r := range rs {
		out = append(out, r.(map[string]any))
	}
	return out
}

// dnsKind names a DNS rule by what it does, for order checks.
func dnsKind(r map[string]any) string {
	switch {
	case r["action"] == "predefined":
		return "hosts"
	case r["action"] == "evaluate":
		return "evaluate"
	case r["action"] == "respond":
		return "respond"
	case r["server"] == TagDNSFake:
		if r["domain"] != nil || r["domain_suffix"] != nil {
			return "alias-fake"
		}
		return "fake"
	case strings.HasPrefix(toString(r["server"]), TagDNSPolicy), r["rule_set"] == "set-corp", r["domain_suffix"] == "cn":
		return "policy"
	case fmt.Sprint(r["domain_suffix"]) == "[lan local localdomain home.arpa ts.net]":
		return "local"
	case r["server"] == TagDNSDirect:
		return "direct"
	}
	return "?"
}

func toString(v any) string { s, _ := v.(string); return s }

// The Tailscale option changes only Quad100 (100.100.100.100): another
// remote server keeps going through the proxy. (A loopback one is asked
// directly whatever the option: TestDNSRemoteDirect.)
func TestTailscaleOptionPreservesRemoteDetour(t *testing.T) {
	for _, preserve := range []bool{false, true} {
		cfg := build(t, base+fmt.Sprintf("tun_preserve_tailscale: %t\nrules: ['MATCH,Proxy']\ndns: {remote: ['9.9.9.9']}\n", preserve), Options{Platform: PlatformDarwin})
		remote := cfg["dns"].(map[string]any)["servers"].([]any)[1].(map[string]any)
		if remote["detour"] != "Proxy" {
			t.Fatalf("Tailscale setting changed the ordinary DNS detour: %v", remote)
		}
	}
}

const dnsProfile = `
dns:
  remote: [https://1.1.1.1/dns-query]
  hosts:
    router.lan: 192.168.1.1
    "*.dev.test": [127.0.0.1, "::1"]
    "+.both.test": 10.0.0.9
    old.test: new.test
  policy:
    - {match: corp.example, server: 10.0.0.53}
    - {match: "RULE-SET:corp", server: 10.0.0.53}
    - {match: "+.cn", server: direct}
rule_sets:
  - {name: corp, url: "https://example.com/corp.list", format: list}
rules:
  - DOMAIN-SUFFIX,example.org,DIRECT
  - GEOIP,cn,DIRECT
  - MATCH,Proxy
`

// TestDNSRuleOrder locks the order of DNS rules: hosts, then per-domain
// servers, then local and direct names, then IP-rule evaluation, then fake
// IPs. Fake IP broke once because of order; hosts and dns.policy names
// must never get a fake answer.
func TestDNSRuleOrder(t *testing.T) {
	m := build(t, base+"tun: true\n"+dnsProfile, Options{})
	var kinds []string
	for _, r := range dnsRules(m) {
		k := dnsKind(r)
		if len(kinds) == 0 || kinds[len(kinds)-1] != k {
			kinds = append(kinds, k)
		}
	}
	want := "hosts alias-fake policy local direct evaluate respond fake"
	if got := strings.Join(kinds, " "); got != want {
		t.Fatalf("DNS rule order:\n got %s\nwant %s\n%s", got, want, mustJSON(t, m["dns"]))
	}

	// Without fake IPs: hosts, policy, then direct names; no fake rules.
	m = build(t, base+dnsProfile, Options{})
	kinds = nil
	for _, r := range dnsRules(m) {
		k := dnsKind(r)
		if len(kinds) == 0 || kinds[len(kinds)-1] != k {
			kinds = append(kinds, k)
		}
	}
	if got := strings.Join(kinds, " "); got != "hosts policy direct" {
		t.Fatalf("DNS rule order without fake IP: %s\n%s", got, mustJSON(t, m["dns"]))
	}
}

func TestHostsAnswers(t *testing.T) {
	m := build(t, base+dnsProfile, Options{})
	js := mustJSON(t, m["dns"])
	for _, want := range []string{
		`"router.lan. 60 IN A 192.168.1.1"`,
		`"*.dev.test. 60 IN A 127.0.0.1"`,
		`"*.dev.test. 60 IN AAAA ::1"`,
		`"both.test. 60 IN A 10.0.0.9"`,
		`"*.both.test. 60 IN A 10.0.0.9"`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("missing answer %s in\n%s", want, js)
		}
	}
	rs := dnsRules(m)
	// router.lan: A with the address, AAAA empty (no upstream lookup).
	if rs[0]["domain"] == nil || toStrings(rs[0]["query_type"])[0] != "A" || rs[1]["answer"] != nil || toStrings(rs[1]["query_type"])[0] != "AAAA" {
		t.Fatalf("router.lan rules: %v %v", rs[0], rs[1])
	}
	// A catch-all for other query types of every mapped name; aliases
	// have no fixed answer.
	var other map[string]any
	for _, r := range rs {
		if r["action"] == "predefined" && r["query_type"] == nil {
			other = r
		}
	}
	if other == nil || strings.Contains(mustJSON(t, other), "old.test") || !strings.Contains(mustJSON(t, other), `".dev.test"`) {
		t.Fatalf("catch-all rule: %v", other)
	}
	if strings.Contains(js, "old.test") {
		t.Fatalf("alias in DNS rules without fake IP:\n%s", js)
	}
}

// dns.hosts answers are predefined and skip the core's DNS filter, so with
// IPv6 off the compiler drops public IPv6 records itself (ULA and private
// addresses stay). The name keeps its rules, with an empty answer when no
// address is left: it must not fall through to an upstream server. Aliases
// have no answer and stay.
func TestHostsPublicIPv6Filtered(t *testing.T) {
	const y = `dns:
  hosts:
    "dual.test": [10.0.0.5, "2001:db8::1", "fd12::1"]
    "public.test": ["2001:db8::2"]
    "alias.test": upstream.test
rules:
  - MATCH,Proxy
`
	for _, tc := range []struct {
		name       string
		extra      string
		keepPublic bool
	}{
		{"ipv6 off", "ipv6: false\n", false},
		{"allow ULA", "ipv6: false\nipv6_allow_ula: true\n", false},
		{"ipv6 on", "ipv6: true\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := profile.Parse([]byte(base + tc.extra + y))
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := SingBox(r, Options{})
			if err != nil {
				t.Fatal(err)
			}
			dns := mustJSON(t, res.Config["dns"])
			route := mustJSON(t, res.Config["route"])
			if !tc.keepPublic && strings.Contains(dns, "2001:db8") {
				t.Fatalf("public IPv6 leaked into DNS answers:\n%s", dns)
			}
			if !strings.Contains(dns, "10.0.0.5") || !strings.Contains(dns, "fd12::1") {
				t.Fatalf("IPv4 or ULA address dropped:\n%s", dns)
			}
			if !strings.Contains(dns, "public.test") || !strings.Contains(route, "public.test") {
				t.Fatalf("a public-only hosts name lost its rules:\n%s\n%s", dns, route)
			}
			if !strings.Contains(route, `"alias.test"`) || !strings.Contains(route, `"override_address":"upstream.test"`) {
				t.Fatalf("alias lost while filtering hosts:\n%s", route)
			}
			warned := strings.Join(res.Warnings, "\n")
			if tc.keepPublic {
				if strings.Contains(warned, "public IPv6") {
					t.Fatalf("warning with IPv6 on: %s", warned)
				}
			} else if len(res.Warnings) != 1 || !strings.Contains(warned, "2 public IPv6 address(es) ignored") {
				t.Fatalf("warnings = %q", res.Warnings)
			}
		})
	}

	// The named-resolver step skips every hosts name, a public-only one
	// too: its (empty) answer is fixed.
	const named = `ipv6: false
ipv6_allow_ula: true
dns:
  hosts:
    "public.test": ["2001:db8::2"]
    "lan.test": ["fd12::1"]
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: REJECT}]
  policy: [{match: "work.test", resolver: work}]
rules: ["MATCH,DIRECT"]
`
	p, err := profile.Parse([]byte(base + named))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	route := mustJSON(t, res.Config["route"])
	skips := 0
	for _, r := range res.Config["route"].(obj)["rules"].([]any) {
		if s := mustJSON(t, r); strings.Contains(s, `"invert":true`) && strings.Contains(s, "public.test") && strings.Contains(s, "lan.test") {
			skips++
		}
	}
	if skips == 0 {
		t.Fatalf("a hosts name lost its named lookup skip:\n%s", route)
	}
}

func TestDNSPolicyServers(t *testing.T) {
	m := build(t, base+dnsProfile, Options{})
	servers := m["dns"].(map[string]any)["servers"].([]any)
	var policy []map[string]any
	for _, s := range servers {
		if strings.HasPrefix(toString(s.(map[string]any)["tag"]), TagDNSPolicy) {
			policy = append(policy, s.(map[string]any))
		}
	}
	// One server per distinct address; "direct" reuses the direct resolver.
	if len(policy) != 1 || policy[0]["server"] != "10.0.0.53" || policy[0]["type"] != "udp" || policy[0]["detour"] != nil {
		t.Fatalf("policy servers: %v", policy)
	}
	rs := dnsRules(m)
	var corp, cn map[string]any
	for _, r := range rs {
		if r["rule_set"] == "set-corp" {
			corp = r
		}
		if r["domain_suffix"] == "cn" {
			cn = r
		}
	}
	if corp == nil || corp["server"] != policy[0]["tag"] || cn == nil || cn["server"] != TagDNSDirect {
		t.Fatalf("policy rules: corp=%v cn=%v", corp, cn)
	}
	// The rule set is defined although no route rule names it.
	if !strings.Contains(mustJSON(t, m["route"]), `"tag":"set-corp"`) {
		t.Fatalf("set-corp not defined:\n%s", mustJSON(t, m["route"]))
	}
	// "remote" names the remote resolver; without one (direct mode), direct.
	y := base + "mode: direct\ndns: {remote: [https://1.1.1.1/dns-query], policy: [{match: x.example, server: remote}, {match: 'GEOSITE:apple', server: 'tls://1.0.0.1'}]}\nrules: ['MATCH,Proxy']\n"
	m = build(t, y, Options{})
	rs = dnsRules(m)
	if len(rs) != 2 || rs[0]["server"] != TagDNSDirect || rs[1]["rule_set"] != "geosite-apple" {
		t.Fatalf("direct-mode policy: %v", rs)
	}
	if !strings.Contains(mustJSON(t, m["route"]), `"tag":"geosite-apple"`) {
		t.Fatalf("geosite-apple not defined in direct mode:\n%s", mustJSON(t, m["route"]))
	}
}

func TestNamedDNSPolicyCompilesIndependentOutbound(t *testing.T) {
	const y = `
dns:
  direct: [system]
  remote: [https://192.0.2.10/dns-query]
  servers:
    - {name: protected-doh, url: "https://192.0.2.11/private%%2Fpath", via: Protected}
    - {name: direct-doh, url: "https://192.0.2.12/dns-query", via: DIRECT}
    - {name: tail, url: "udp://100.100.100.100", via: DIRECT}
  policy:
    - {match: tail.test, resolver: tail}
    - {match: corp.test, server: "10.0.0.53"}
    - {match: service.test, resolver: protected-doh}
    - {match: local.test, resolver: direct-doh}
tun_preserve_tailscale: true
proxies:
  - {name: A, type: http, server: 192.0.2.1, port: 1080}
  - {name: B, type: http, server: 192.0.2.2, port: 1080}
groups:
  - {name: Protected, type: select, proxies: [A, REJECT]}
rules:
  - DOMAIN-SUFFIX,service.test,Protected
  - MATCH,%s
`
	for _, final := range []string{"DIRECT", "B"} {
		m := build(t, fmt.Sprintf(y, final), Options{Platform: PlatformDarwin})
		byTag := map[string]obj{}
		for _, raw := range m["dns"].(obj)["servers"].([]any) {
			s := raw.(obj)
			byTag[s["tag"].(string)] = s
		}
		protected := byTag[TagDNSResolver+"protected-doh"]
		direct, tail := byTag[TagDNSResolver+"direct-doh"], byTag[TagDNSResolver+"tail"]
		if protected["type"] != "https" || protected["detour"] != "Protected" || protected["path"] != "/private%2Fpath" ||
			protected["domain_resolver"] != nil || direct["detour"] != nil || tail["detour"] != nil || tail["type"] != TypeTailscaleDNS ||
			byTag[TagDNSPolicy+"1"]["detour"] != nil {
			t.Fatal("named resolver lost its independent transport, detour or path")
		}
		rs := dnsRules(m)
		if rule := rs[2]; rule["action"] != "route" || rule["server"] != TagDNSResolver+"protected-doh" ||
			rule["disable_cache"] != true || rule["disable_optimistic_cache"] != true || rule["rewrite_ttl"] != float64(0) {
			t.Fatalf("a protected DNS policy must choose a single terminal route, without cached answers: %v", rule)
		}
		if !strings.Contains(mustJSON(t, m["route"]), `"action":"resolve"`) ||
			!strings.Contains(mustJSON(t, m["route"]), `"server":"dns-resolver-protected-doh"`) ||
			m["route"].(obj)["default_domain_resolver"].(obj)["server"] != TagDNSDirect {
			t.Fatal("connection lookup did not explicitly use the resolver, or changed the bootstrap resolver")
		}
	}
}

func TestNamedDNSRequiresPolicyListData(t *testing.T) {
	const y = `
dns:
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: REJECT}]
  policy:
    - {match: "RULE-SET:work", resolver: work}
rule_sets:
  - {name: work, url: "https://example.test/list", format: list}
`
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SingBox(r, Options{}); err == nil || !strings.Contains(err.Error(), "download DNS rule set") {
		t.Fatalf("an empty rule-set stand-in would permit DNS fallback: %v", err)
	}
	if _, err := SingBox(r, Options{RuleSetFiles: map[string]LocalRuleSet{"work": {Path: "/test/work.json", Format: "source"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestNamedDNSRejectsOverlappingHostsAlias(t *testing.T) {
	const y = `
dns:
  hosts: {%s}
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: REJECT}]
  policy: [{match: bound.test, resolver: work}]
`
	for _, tc := range []struct {
		hosts string
		ok    bool
	}{
		{`alias.bound.test: upstream.bound.test`, false},
		{`local.test: upstream.bound.test`, false},
		{`"*.test": other.invalid`, false},
		{`local.test: other.invalid`, true},
		{`alias.bound.test: "192.0.2.9"`, true},
	} {
		p, err := profile.Parse([]byte(fmt.Sprintf(y, tc.hosts)))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = SingBox(r, Options{}); (err == nil) != tc.ok || err != nil && !strings.Contains(err.Error(), "hosts alias") {
			t.Fatalf("alias validation for %s: %v", tc.hosts, err)
		}
	}
}

func TestHostsRouteRules(t *testing.T) {
	m := build(t, base+dnsProfile, Options{})
	rs := rules(m)
	// The hosts lookup comes before any user rule, so IP rules see the
	// mapped addresses and domain rules the name.
	var resolveAt, firstUser = -1, -1
	for i, r := range rs {
		if r["action"] == "resolve" && r["domain"] != nil && resolveAt < 0 {
			resolveAt = i
			if strings.Contains(mustJSON(t, r), "old.test") {
				t.Fatalf("alias in the hosts lookup: %v", r)
			}
		}
		if r["domain_suffix"] == "example.org" && firstUser < 0 {
			firstUser = i
		}
	}
	if resolveAt < 0 || firstUser < resolveAt {
		t.Fatalf("hosts resolve at %d, first user rule at %d", resolveAt, firstUser)
	}
	// Each route rule is preceded by its alias copy, which redirects only
	// alias names; the final policy gets one too.
	alias := rs[firstUser-1]
	if alias["type"] != "logical" || alias["override_address"] != "new.test" || alias["outbound"] != "DIRECT" ||
		!strings.Contains(mustJSON(t, alias), `"domain_suffix":"example.org"`) || !strings.Contains(mustJSON(t, alias), `"old.test"`) {
		t.Fatalf("alias copy: %v", alias)
	}
	last := rs[len(rs)-1]
	if last["override_address"] != "new.test" || last["outbound"] != "Proxy" || last["type"] != nil {
		t.Fatalf("final alias rule: %v", last)
	}
	// Global mode: one alias rule to the global policy.
	m = build(t, base+"mode: global\n"+dnsProfile, Options{})
	found := false
	for _, r := range rules(m) {
		if r["override_address"] == "new.test" && r["outbound"] == "Proxy" {
			found = true
		}
	}
	if !found {
		t.Fatalf("global mode alias:\n%s", mustJSON(t, m["route"]))
	}
	// Nothing about hosts without hosts.
	m = build(t, base+"rules: ['MATCH,Proxy']\n", Options{})
	for _, r := range rules(m) {
		if r["override_address"] != nil || (r["action"] == "resolve" && r["domain"] != nil) {
			t.Fatalf("hosts rules without hosts: %v", r)
		}
	}
}

func TestAliasNamesGetFakeIP(t *testing.T) {
	m := build(t, base+"tun: true\n"+dnsProfile, Options{})
	for _, r := range dnsRules(m) {
		if r["server"] == TagDNSFake && strings.Contains(mustJSON(t, r), "old.test") {
			return
		}
	}
	t.Fatalf("no fake rule for the alias:\n%s", mustJSON(t, m["dns"]))
}

// Aliases to the same target share one copy of each route rule; many
// targets warn, since each multiplies the rules.
func TestAliasGroupingAndWarning(t *testing.T) {
	compileRes := func(hosts string) (*Result, int) {
		t.Helper()
		p, err := profile.Parse([]byte(base + "dns:\n  hosts:\n" + hosts + "rules:\n  - DOMAIN-SUFFIX,example.org,DIRECT\n  - MATCH,Proxy\n"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := SingBox(r, Options{})
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, rule := range res.Config["route"].(map[string]any)["rules"].([]any) {
			if rule.(map[string]any)["override_address"] != nil {
				n++
			}
		}
		return res, n
	}
	// Three names, one target: one copy of the rule and one for the final.
	res, n := compileRes("    a.test: t.example\n    b.test: t.example\n    c.test: t.example\n")
	if n != 2 || len(res.Warnings) != 0 {
		t.Fatalf("one target: %d alias rules, warnings %v", n, res.Warnings)
	}
	var hosts strings.Builder
	for i := 0; i < 11; i++ {
		fmt.Fprintf(&hosts, "    a%d.test: t%d.example\n", i, i)
	}
	res, n = compileRes(hosts.String())
	if n != 22 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "11 alias targets") {
		t.Fatalf("11 targets: %d alias rules, warnings %v", n, res.Warnings)
	}
}

// dns.policy names are looked up through their servers only on the way to
// DIRECT (LNK-39): a resolved connection is dialled by address whatever
// the outbound, and a proxy should get the name.
func TestPolicyResolveOnlyForDirect(t *testing.T) {
	const policy = "dns: {policy: [{match: corp.test, server: 10.0.0.53}, {match: 'RULE-SET:corp', server: 10.0.0.54}, {match: cn, server: direct}]}\n" +
		"rule_sets: [{name: corp, url: 'https://lists.example/corp.list', format: list}]\n"
	resolves := func(rs []map[string]any) (out []map[string]any) {
		for _, r := range rs {
			if r["action"] == "resolve" {
				out = append(out, r)
			}
		}
		return out
	}
	y := base + policy + "rules: ['DOMAIN-SUFFIX,vpn.corp.test,Proxy', 'PROCESS-NAME,Mail,DIRECT', 'MATCH,Proxy']\n"
	rs := rules(build(t, y, Options{}))
	got := resolves(rs)
	if len(got) != 1 {
		t.Fatalf("resolve rules: %v", got)
	}
	// Only before the DIRECT rule, limited to its condition and the policy
	// names; a "direct" policy needs no lookup of its own.
	j := mustJSON(t, got[0])
	if got[0]["type"] != "logical" || got[0]["mode"] != "and" || !strings.Contains(j, `"process_name":"Mail"`) ||
		!strings.Contains(j, `"domain_suffix":"corp.test"`) || !strings.Contains(j, `"rule_set":"set-corp"`) || strings.Contains(j, `"cn"`) {
		t.Fatalf("resolve rule: %s", j)
	}
	for i, r := range rs {
		if r["process_name"] == "Mail" && (i == 0 || rs[i-1]["action"] != "resolve") {
			t.Fatalf("resolve not right before the DIRECT rule:\n%s", mustJSON(t, rs))
		}
	}

	// Everything else DIRECT: one more lookup after the rules, of the names alone.
	y = base + policy + "rules: ['DOMAIN-SUFFIX,vpn.corp.test,Proxy', 'MATCH,DIRECT']\n"
	got = resolves(rules(build(t, y, Options{})))
	if len(got) != 1 || got[0]["mode"] != "or" {
		t.Fatalf("final DIRECT: %v", got)
	}
	// Direct mode: the names alone; global mode through a proxy: none.
	got = resolves(rules(build(t, base+"mode: direct\n"+policy, Options{})))
	if len(got) != 1 || got[0]["mode"] != "or" {
		t.Fatalf("direct mode: %v", got)
	}
	if got := resolves(rules(build(t, base+"mode: global\n"+policy, Options{}))); len(got) != 0 {
		t.Fatalf("global mode: %v", got)
	}
	// Only "direct" policies: nothing to look up.
	y = base + "dns: {policy: [{match: cn, server: direct}]}\nrules: ['MATCH,DIRECT']\n"
	if got := resolves(rules(build(t, y, Options{}))); len(got) != 0 {
		t.Fatalf("direct-only policy: %v", got)
	}
}

// fake_ip_filter names get real answers: their rules come with the
// built-in local names, ahead of the fake IP rule; each kind compiles to
// its matcher; without Fake IP they add nothing.
func TestFakeIPFilterRules(t *testing.T) {
	y := base + `tun: true
rule_sets:
  - {name: lan-names, url: "https://example.com/lan.list", format: list}
fake_ip_filter: ["+.corp.example", ".sub.example", "time.apple.com", "*.printers.example", "geosite:apple", "rule-set:lan-names"]
rules: ["MATCH,Proxy"]
`
	m := build(t, y, Options{})
	rs := m["dns"].(map[string]any)["rules"].([]any)
	local, names, sets, fake := -1, -1, -1, -1
	for i, r := range rs {
		r := r.(map[string]any)
		s := fmt.Sprint(r)
		switch {
		case strings.Contains(s, "home.arpa"):
			local = i
		case r["domain"] != nil && strings.Contains(s, "time.apple.com"):
			names = i
			if fmt.Sprint(r["domain_suffix"]) != "[corp.example .sub.example]" || fmt.Sprint(r["domain_regex"]) != `[^[^.]+\.printers\.example$]` || r["server"] != TagDNSDirect {
				t.Fatalf("names rule %v", r)
			}
		case r["rule_set"] != nil && strings.Contains(s, "lan-names"):
			sets = i
			if !strings.Contains(s, "geosite-apple") || r["server"] != TagDNSDirect {
				t.Fatalf("sets rule %v", r)
			}
		case r["server"] == TagDNSFake && fake < 0 && r["query_type"] != nil && r["domain_suffix"] == nil && r["domain"] == nil:
			fake = i
		}
	}
	if !(local >= 0 && local < names && names < sets && sets < fake) {
		t.Fatalf("order: local %d, names %d, sets %d, fake %d\n%v", local, names, sets, fake, rs)
	}
	// A rule-set entry warns that its IP-CIDR entries can't match DNS.
	p, _ := profile.Parse([]byte(y))
	r, _ := p.Resolve(nil)
	res, err := SingBox(r, Options{})
	if err != nil || !strings.Contains(strings.Join(res.Warnings, "\n"), "rule set lan-names apply; IP-CIDR") {
		t.Fatalf("warnings %v, %v", res.Warnings, err)
	}
	// Without Fake IP: nothing.
	m = build(t, base+"fake_ip_filter: [\"+.corp.example\"]\nrules: [\"MATCH,Proxy\"]\n", Options{})
	if strings.Contains(fmt.Sprint(m["dns"]), "corp.example") {
		t.Fatal("a filter without Fake IP")
	}
	// A bad entry or an unknown rule set is refused.
	for _, f := range []string{`["exa mple"]`, `["rule-set:nope"]`} {
		p, err := profile.Parse([]byte(base + "tun: true\nfake_ip_filter: " + f + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SingBox(r, Options{}); err == nil {
			t.Errorf("accepted %s", f)
		}
	}
}

// dns.proxy_server resolves lines' server names, and only those: a line
// given by IP and a hop behind another line keep theirs.
func TestProxyServerDNS(t *testing.T) {
	y := `
proxies:
  - uri: "trojan://pw@a.example.com:443#A"
  - uri: "trojan://pw@10.0.0.1:443#B"
  - uri: "trojan://pw@c.example.com:443#C"
via:
  C: A
rules:
  - MATCH,A
dns: {proxy_server: ["tls://223.5.5.5"]%s}
`
	resolvers := func(m map[string]any) (map[string]any, map[string]any) {
		ob := map[string]any{}
		for _, o := range m["outbounds"].([]any) {
			o := o.(map[string]any)
			ob[o["tag"].(string)] = o["domain_resolver"]
		}
		var server map[string]any
		for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
			if s := s.(map[string]any); s["tag"] == TagDNSProxyServer {
				server = s
			}
		}
		return ob, server
	}
	ob, server := resolvers(build(t, fmt.Sprintf(y, ""), Options{}))
	if ob["A"] != TagDNSProxyServer || ob["B"] != nil || ob["C"] != nil {
		t.Fatalf("resolvers: %v", ob)
	}
	if server == nil || server["type"] != "tls" || server["server"] != "223.5.5.5" {
		t.Fatalf("server: %v", server)
	}
	if ob, _ := resolvers(build(t, fmt.Sprintf(y, ""), Options{})); ob["DIRECT"] != nil {
		t.Fatalf("direct: %v", ob["DIRECT"])
	}
	// Without it, nothing changes.
	m := build(t, strings.Replace(fmt.Sprintf(y, ""), `proxy_server: ["tls://223.5.5.5"]`, "", 1), Options{})
	if ob, server := resolvers(m); ob["A"] != nil || server != nil {
		t.Fatalf("unset: %v %v", ob, server)
	}
}

// remoteDNS is the compiled remote DNS server of a profile.
func remoteDNS(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	for _, sv := range m["dns"].(map[string]any)["servers"].([]any) {
		if s, ok := sv.(map[string]any); ok && s["tag"] == TagDNSRemote {
			return s
		}
	}
	t.Fatal("no remote DNS server")
	return nil
}

// dns.remote_detour direct asks the remote resolver from this computer, in
// every mode a proxy would be used; a resolver on this computer always is;
// the default and "proxy" keep the proxy.
func TestDNSRemoteDirect(t *testing.T) {
	for _, c := range []struct {
		name, dns string
		tun       bool
		detour    any
	}{
		{"default", `{remote: ["https://dns.google/dns-query"]}`, false, "Proxy"},
		{"proxy", `{remote: ["https://dns.google/dns-query"], remote_detour: proxy}`, false, "Proxy"},
		{"direct", `{remote: ["https://dns.google/dns-query"], remote_detour: direct}`, false, nil},
		{"direct, enhanced mode", `{remote: ["tls://10.0.0.53"], remote_detour: direct}`, true, nil},
		{"mosdns on loopback", `{remote: ["127.0.0.1:5335"]}`, false, nil},
		{"loopback in enhanced mode", `{remote: ["udp://127.0.0.1:5335"]}`, true, nil},
		{"loopback v6", `{remote: ["tcp://[::1]:53"]}`, false, nil},
		{"localhost", `{remote: ["https://localhost/dns-query"], remote_detour: proxy}`, false, nil},
		{"loopback-looking name", `{remote: ["https://127.0.0.1.example/dns-query"]}`, false, "Proxy"},
	} {
		y := base + "rules: ['MATCH,Proxy']\ndns: " + c.dns + "\n"
		if c.tun {
			y += "tun: true\n"
		}
		rs := remoteDNS(t, build(t, y, Options{}))
		if rs["detour"] != c.detour {
			t.Errorf("%s: remote server %v, want detour %v", c.name, rs, c.detour)
		}
	}
	// Direct, unmatched traffic still goes through the proxy: only the
	// resolver changes.
	m := build(t, base+"rules: ['MATCH,Proxy']\ndns: {remote: [\"https://dns.google/dns-query\"], remote_detour: direct}\n", Options{})
	if m["route"].(map[string]any)["final"] != "Proxy" {
		t.Fatalf("route final %v", m["route"].(map[string]any)["final"])
	}
	if rs := remoteDNS(t, m); rs["domain_resolver"] != TagDNSDirect {
		t.Fatalf("its name is no longer resolved by the direct resolver: %v", rs)
	}
}

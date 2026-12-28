package profile

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

const sample = `
mode: rule
listen: 127.0.0.1:7890
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - {name: JP, type: shadowsocks, server: jp.example.com, port: 8388, method: aes-128-gcm, password: pw}
subscriptions:
  - {name: air, url: "https://sub.example.com/x", filter: "US|SG"}
groups:
  - {name: Proxy, type: select, proxies: [Auto, HK, JP, DIRECT]}
  - {name: Auto, type: url-test, proxies: [HK, JP], use: [air]}
  - {name: US, type: select, use: [air], filter: "US"}
rules:
  - DOMAIN-SUFFIX,openai.com,US
  - PROCESS-NAME,Telegram,Proxy
  - IP-CIDR6,2001:db8::/32,REJECT
  - GEOIP,CN,DIRECT,no-resolve
  - FINAL,Proxy
`

func subNodes(name string) []node.Node {
	if name != "air" {
		return nil
	}
	return []node.Node{
		{Name: "US 1", Type: node.TypeTrojan, Server: "us1.example.com", Port: 443, Password: "x"},
		{Name: "SG 1", Type: node.TypeTrojan, Server: "sg1.example.com", Port: 443, Password: "x"},
		{Name: "DE 1", Type: node.TypeTrojan, Server: "de1.example.com", Port: 443, Password: "x"},
		{Name: "HK", Type: node.TypeTrojan, Server: "hk2.example.com", Port: 443, Password: "x"},
	}
}

func TestResolve(t *testing.T) {
	p, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(subNodes)
	if err != nil {
		t.Fatal(err)
	}
	// DE filtered out by subscription filter; HK passes? no: filter is US|SG.
	if got := len(r.Nodes); got != 4 {
		t.Fatalf("nodes = %d, want 4 (HK, JP, US 1, SG 1)", got)
	}
	auto, _ := r.Group("Auto")
	if strings.Join(auto.Members, "|") != "HK|JP|US 1|SG 1" {
		t.Fatalf("Auto members = %v", auto.Members)
	}
	us, _ := r.Group("US")
	if strings.Join(us.Members, "|") != "US 1" {
		t.Fatalf("US members = %v", us.Members)
	}
	if r.Rules[2].Type != RuleIPCIDR || r.Rules[3].Value != "cn" || !r.Rules[3].NoResolve || r.Rules[4].Type != RuleMatch {
		t.Fatalf("rules = %+v", r.Rules)
	}
	if r.GlobalPolicy() != "Proxy" {
		t.Fatalf("global = %s", r.GlobalPolicy())
	}
}

func TestResolveSubscriptionNameCollision(t *testing.T) {
	p, _ := Parse([]byte(sample))
	p.Subscriptions[0].Filter = ""
	r, err := p.Resolve(subNodes)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Node("air/HK"); !ok {
		t.Fatalf("colliding subscription node should be namespaced: %+v", r.Nodes)
	}
}

func TestResolveErrors(t *testing.T) {
	cases := map[string]string{
		"bad type": "groups: [{name: G, type: round-robin, proxies: [DIRECT]}]",
		"cycle":    "groups: [{name: A, type: select, proxies: [B]}, {name: B, type: select, proxies: [A]}]",
		"dup name": "proxies: [{uri: \"trojan://p@a.example.com:443#X\"}]\ngroups: [{name: X, type: select, proxies: [DIRECT]}]",
		"bad rule": "rules: [\"IP-ASN,invalid,DIRECT\"]",
		"bad mode": "mode: tunnel",
	}
	for name, y := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := Parse([]byte(y))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Resolve(nil); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestDefaultResolves(t *testing.T) {
	if _, err := Default().Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	p, _ := Parse([]byte(sample))
	path := filepath.Join(t.TempDir(), "sub", "profile.yaml")
	if err := p.Save(path); err != nil {
		t.Fatal(err)
	}
	q, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if q.Proxies[0].URI == "" || q.Proxies[1].Method != "aes-128-gcm" || len(q.Rules) != 5 {
		t.Fatalf("round trip lost data: %+v", q)
	}
}

func TestParseRule(t *testing.T) {
	good := []string{
		"DOMAIN,a.com,DIRECT", "DOMAIN-KEYWORD,goog,Proxy", "DOMAIN-REGEX,^a\\.,Proxy",
		"SRC-IP-CIDR,192.168.1.0/24,DIRECT", "DST-PORT,8000-9000,REJECT", "NETWORK,UDP,DIRECT",
		"GEOSITE,Google,Proxy", "RULE-SET,ads,REJECT", "IN-USER,work,Proxy", "PROCESS-PATH,/usr/bin/curl,Proxy",
	}
	for _, l := range good {
		if _, err := ParseRule(l); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
	bad := []string{"DOMAIN,a.com", "MATCH", "IP-CIDR,300.0.0.0/8,DIRECT", "DST-PORT,9-1,DIRECT", "NETWORK,icmp,DIRECT", "DOMAIN,a.com,DIRECT,foo"}
	for _, l := range bad {
		if _, err := ParseRule(l); err == nil {
			t.Errorf("%s: expected error", l)
		}
	}
	r, _ := ParseRule("DOMAIN,a.com,reject-tinygif")
	if r.Policy != PolicyReject {
		t.Fatalf("policy = %s", r.Policy)
	}
}

const clashConfig = `
mode: Rule
proxies:
  - {name: A, type: ss, server: a.example.com, port: 1, cipher: aes-128-gcm, password: p}
  - {name: B, type: trojan, server: b.example.com, port: 443, password: p}
  - {name: C, type: snell, server: c.example.com, port: 1, psk: x}
proxy-groups:
  - {name: Proxy, type: select, proxies: [Auto, A, B, C, DIRECT]}
  - {name: Auto, type: url-test, proxies: [A, B], url: "http://cp.cloudflare.com", interval: 300, tolerance: 50}
  - {name: LB, type: load-balance, proxies: [A, B]}
rules:
  - DOMAIN-SUFFIX,google.com,Proxy
  - IP-ASN,13335,DIRECT
  - DOMAIN,x.com,Gone
  - GEOIP,CN,DIRECT
  - MATCH,Proxy
`

func TestFromClash(t *testing.T) {
	p, warns, err := FromClash([]byte(clashConfig))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Proxies) != 2 || len(p.Groups) != 3 || len(p.Rules) != 4 {
		t.Fatalf("got %d proxies %d groups %d rules", len(p.Proxies), len(p.Groups), len(p.Rules))
	}
	// C proxy, C member, Gone policy (ASN rules and load-balance import as is).
	if len(warns) != 3 || p.Groups[2].Type != GroupLoadBalance {
		t.Fatalf("warnings = %+v", warns)
	}
	if p.Groups[1].Interval != "300s" || p.Groups[1].Tolerance != 50 {
		t.Fatalf("auto group = %+v", p.Groups[1])
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatalf("imported profile does not resolve: %v", err)
	}
}

func TestCountryAndIncludeAllGroups(t *testing.T) {
	p, err := Parse([]byte(`
proxies:
  - name: la-1
    uri: "ss://YWVzLTI1Ni1nY206cHc@1.2.3.4:8388"
  - name: tw-1
    uri: "ss://YWVzLTI1Ni1nY206cHc@1.2.3.5:8388"
groups:
  - {name: Auto, type: url-test, include_all: true}
  - {name: Auto US, type: url-test, country: US}
  - {name: Auto JP, type: url-test, country: JP}
rules:
  - MATCH,Auto
`))
	if err != nil {
		t.Fatal(err)
	}
	where := map[string]string{"la-1": "US", "tw-1": "TW"}
	r, err := p.ResolveWith(nil, func(n string) string { return where[n] })
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Auto": "la-1,tw-1", "Auto US": "la-1", "Auto JP": "REJECT"} {
		g, _ := r.Group(name)
		if got := strings.Join(g.Members, ","); got != want {
			t.Errorf("%s = %s, want %s", name, got, want)
		}
	}
	if g, _ := r.Group("Auto JP"); g.Type != GroupSelect {
		t.Errorf("empty country group type %s", g.Type)
	}
}

func TestFromClashRuleProviders(t *testing.T) {
	y := `
proxies:
  - {name: a, type: socks5, server: 1.1.1.1, port: 1080}
proxy-groups:
  - {name: Proxy, type: select, proxies: [a]}
rule-providers:
  openai: {type: http, behavior: classical, url: "https://example.com/openai.yaml", interval: 86400}
  fast: {type: http, behavior: domain, format: mrs, url: "https://example.com/fast.mrs"}
  local: {type: file, path: ./x.yaml}
rules:
  - RULE-SET,openai,Proxy
  - RULE-SET,fast,DIRECT
  - MATCH,Proxy
`
	p, warns, err := FromClash([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.RuleSets) != 1 || p.RuleSets[0] != (RuleSet{Name: "openai", URL: "https://example.com/openai.yaml", Format: RuleSetList, Interval: "86400s"}) {
		t.Fatalf("rule sets %+v", p.RuleSets)
	}
	if len(p.Rules) != 2 || p.Rules[0] != "RULE-SET,openai,Proxy" {
		t.Fatalf("rules %v", p.Rules)
	}
	if len(warns) != 3 {
		t.Fatalf("warnings %+v", warns)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

func TestLogicalRules(t *testing.T) {
	r, err := ParseRule("AND,((DOMAIN-SUFFIX,google.com),(NETWORK,UDP)),REJECT")
	if err != nil || r.Type != RuleAnd || r.Policy != PolicyReject || len(r.Conditions) != 2 ||
		r.Conditions[0].Type != RuleDomainSuffix || r.Conditions[0].Value != "google.com" || r.Conditions[1].Value != "udp" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = ParseRule("OR,((IP-CIDR,10.0.0.0/8,no-resolve),(AND,((PROCESS-NAME,curl),(DST-PORT,443)))),Proxy")
	if err != nil || r.Type != RuleOr || len(r.Conditions) != 2 || !r.Conditions[0].NoResolve ||
		r.Conditions[1].Type != RuleAnd || len(r.Conditions[1].Conditions) != 2 || r.Policy != "Proxy" {
		t.Fatalf("nested: %+v %v", r, err)
	}
	r, err = ParseRule("NOT,((DOMAIN-SUFFIX,cn)),Proxy")
	if err != nil || r.Type != RuleNot || len(r.Conditions) != 1 {
		t.Fatalf("not: %+v %v", r, err)
	}
	n := 0
	r.Walk(func(Rule) { n++ })
	if n != 2 {
		t.Fatalf("walk visited %d", n)
	}
	for _, bad := range []string{
		"AND,((DOMAIN,a.com),(NETWORK,udp)",          // unbalanced, no policy
		"AND,((DOMAIN,a.com)),",                      // empty policy
		"NOT,((DOMAIN,a.com),(DOMAIN,b.com)),DIRECT", // NOT takes one
		"AND,((MATCH,x)),DIRECT",                     // MATCH cannot be a condition
		"AND,((IP-CIDR,notacidr)),DIRECT",            // a bad condition
		"OR,(DOMAIN,a.com),DIRECT",                   // conditions need their own parentheses
		"AND,(),DIRECT",                              // no conditions
	} {
		if _, err := ParseRule(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// A RULE-SET inside a condition must exist like any other.
	p := Default()
	p.Rules = append([]string{"AND,((RULE-SET,missing),(NETWORK,tcp)),DIRECT"}, p.Rules...)
	if _, err := p.Resolve(nil); err == nil {
		t.Fatal("unknown rule set inside a condition accepted")
	}
}

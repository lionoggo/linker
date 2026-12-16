package singbox

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
)

// CheckRules names each route rule as connections report it, and the
// compiler says which profile rule each route rule routes for.
func TestCheckRulesNames(t *testing.T) {
	p, err := profile.Parse([]byte(`mode: rule
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk]}
rules:
  - DOMAIN-SUFFIX,a.example,DIRECT
  - PROCESS-NAME,Zoom,Proxy
  - IP-CIDR,10.1.0.0/16,DIRECT
  - DOMAIN,b.example,REJECT
  - MATCH,Proxy
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, compile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	names, err := New().CheckRules(res.JSON())
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != len(res.RuleOrigin) {
		t.Fatalf("%d names for %d route rules", len(names), len(res.RuleOrigin))
	}
	want := map[int]string{0: "domain_suffix=a.example", 1: "process_name=Zoom", 2: "ip_cidr=10.1.0.0/16", 3: "domain=b.example"}
	seen := map[int]bool{}
	for k, o := range res.RuleOrigin {
		if o < 0 {
			continue
		}
		seen[o] = true
		if !strings.Contains(names[k], want[o]) || strings.Contains(names[k], "=>") {
			t.Errorf("route rule %d (profile rule %d): %q, want %q", k, o, names[k], want[o])
		}
	}
	if len(seen) != len(want) {
		t.Fatalf("origins %v", res.RuleOrigin)
	}
}

// The names line up with the compiler's rules one for one also when it
// adds rules of its own: dns.hosts aliases (copies of the rules for the
// alias), the resolve an IP rule needs, and the DNS policy's direct rules.
func TestCheckRulesNamesCount(t *testing.T) {
	p, err := profile.Parse([]byte(`mode: rule
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk]}
dns:
  hosts:
    alias.example: real.example
    fixed.example: 10.9.9.9
  policy:
    - {match: corp.example, server: direct}
rules:
  - DOMAIN-SUFFIX,real.example,Proxy
  - DOMAIN,corp.example,DIRECT
  - IP-CIDR,10.1.0.0/16,DIRECT
  - GEOIP,CN,DIRECT
  - MATCH,Proxy
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, compile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	names, err := New().CheckRules(res.JSON())
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != len(res.RuleOrigin) {
		t.Fatalf("%d names for %d route rules:\n%q\n%v", len(names), len(res.RuleOrigin), names, res.RuleOrigin)
	}
	// Linker's own rules (resolve, sniff, ...) have no profile rule; every
	// profile rule but MATCH has at least one route rule.
	seen := map[int]bool{}
	own := 0
	for _, o := range res.RuleOrigin {
		if o < 0 {
			own++
			continue
		}
		seen[o] = true
	}
	if own == 0 || len(seen) != 4 {
		t.Fatalf("origins %v", res.RuleOrigin)
	}
}

func TestTailnetDirectRuleOrigins(t *testing.T) {
	p, err := profile.Parse([]byte(`mode: rule
tun_preserve_tailscale: true
dns:
  policy: [{match: tail.test, server: udp://100.100.100.100}]
  hosts: {alias.tail.test: canonical.tail.test}
rules:
  - DOMAIN,initial.tail.test,DIRECT
  - NOT,((IP-CIDR,10.0.0.0/8,no-resolve)),DIRECT
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(resolved, compile.Options{Platform: compile.PlatformDarwin})
	if err != nil {
		t.Fatal(err)
	}
	names, err := New().CheckRules(res.JSON())
	if err != nil {
		t.Fatal(err)
	}
	rules := res.Config["route"].(map[string]any)["rules"].([]any)
	if len(rules) != len(names) || len(rules) != len(res.RuleOrigin) {
		t.Fatalf("mismatched route rules, names, and origins: %d / %d / %d", len(rules), len(names), len(res.RuleOrigin))
	}
	seen := map[[2]string]bool{}
	for i, raw := range rules {
		r := raw.(map[string]any)
		origin := res.RuleOrigin[i]
		if r["action"] != "route" {
			if origin != -1 {
				t.Fatalf("generated rule %d (%q) assigned to profile rule %d", i, names[i], origin)
			}
			continue
		}
		outbound, _ := r["outbound"].(string)
		kind := outbound
		if r["override_address"] != nil {
			kind = "alias"
		}
		boundTo := "generated"
		switch origin {
		case 0:
			boundTo = "name"
			if !strings.Contains(names[i], "initial.tail.test") {
				t.Fatalf("rule %d is attributed to the name rule: %q", i, names[i])
			}
		case 1:
			boundTo = "address"
			if !strings.Contains(names[i], "10.0.0.0/8") {
				t.Fatalf("rule %d is attributed to the address rule: %q", i, names[i])
			}
		case -1:
			if strings.Contains(names[i], "initial.tail.test") || strings.Contains(names[i], "10.0.0.0/8") {
				t.Fatalf("selected rule %d has no origin: %q", i, names[i])
			}
		default:
			t.Fatalf("unexpected origin %d for %q", origin, names[i])
		}
		seen[[2]string{boundTo, kind}] = true
	}
	for _, pair := range [][2]string{
		{"name", "alias"}, {"name", compile.TagTailscaleDirect}, {"name", "DIRECT"},
		{"address", "alias"}, {"address", compile.TagTailscaleDirect}, {"address", "DIRECT"},
		{"address", compile.TagTailscaleDirect + "-resolve"}, {"address", compile.TagTailscaleDirect + "-policy"},
		{"generated", "alias"}, {"generated", compile.TagTailscaleDirect},
	} {
		if !seen[pair] {
			t.Errorf("missing origin mapping %v", pair)
		}
	}
}

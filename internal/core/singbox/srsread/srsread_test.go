package srsread

import (
	"testing"

	_ "github.com/chenhg5/linker/internal/core/singbox" // registers ruleset.CompileBinary
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
	"github.com/chenhg5/linker/internal/rulematch"
	"github.com/chenhg5/linker/internal/ruleset"
)

// A .srs written by the core's own writer is read back for route explain:
// GEOSITE and RULE-SET rules are decided from Linker's local copies, a
// GEOIP rule from the resolved addresses, and a set without a copy stays
// unknown.
func TestExplainReadsBinaryRuleSets(t *testing.T) {
	srs := func(set ruleset.Set) *rulematch.Matcher {
		t.Helper()
		b, err := ruleset.CompileBinary(set)
		if err != nil {
			t.Fatal(err)
		}
		m, err := rulematch.Load(b, ruleset.FormatBinary)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	copies := map[string]*rulematch.Matcher{
		profile.GeoRuleSetName("geosite-openai"): srs(ruleset.Set{Rules: []ruleset.SetRule{{Domain: []string{"chatgpt.com"}, DomainSuffix: []string{"openai.com"}}}}),
		"ai":                                     srs(ruleset.Set{Rules: []ruleset.SetRule{{DomainSuffix: []string{"anthropic.com", "claude.ai"}}}}),
		profile.GeoRuleSetName("geoip-us"):       srs(ruleset.Set{Rules: []ruleset.SetRule{{IPCIDR: []string{"203.0.113.0/24"}}}}),
		"ports":                                  srs(ruleset.Set{Rules: []ruleset.SetRule{{DomainSuffix: []string{"ports.example"}, Port: []uint16{443}}}}),
	}
	p, err := profile.Parse([]byte(`mode: rule
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
  - {name: us, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk, us]}
rule_sets:
  - {name: ai, url: "https://example.invalid/ai.list", format: list}
  - {name: ports, url: "https://example.invalid/ports.list", format: list}
  - {name: none, url: "https://example.invalid/none.list", format: list}
rules:
  - RULE-SET,ports,REJECT
  - GEOSITE,openai,us
  - RULE-SET,ai,us
  - GEOIP,us,us
  - MATCH,Proxy
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	sets := func(name string) (*rulematch.Matcher, bool, error) {
		m, ok := copies[name]
		return m, ok, nil
	}
	sel := func(string) string { return "hk" }
	for _, c := range []struct {
		host string
		ips  []string
		rule string
	}{
		{"api.openai.com", nil, "GEOSITE,openai,us"},
		{"chatgpt.com", nil, "GEOSITE,openai,us"},
		{"claude.ai", nil, "RULE-SET,ai,us"},
		{"example.org", []string{"203.0.113.9"}, "GEOIP,us,us"},
		{"example.org", []string{"198.51.100.1"}, "MATCH,Proxy"},
	} {
		ex, err := route.Explain(r, route.Request{Host: c.host, IPs: c.ips, RuleSets: sets}, sel, false)
		if err != nil {
			t.Fatal(err)
		}
		if ex.Rule != c.rule {
			t.Errorf("%s %v: %q, want %q", c.host, c.ips, ex.Rule, c.rule)
		}
		// The port condition cannot be checked offline: ports.example is
		// unknown; other hosts miss it for certain.
		if len(ex.Uncertain) != 0 {
			t.Errorf("%s: uncertain %+v", c.host, ex.Uncertain)
		}
	}
	ex, _ := route.Explain(r, route.Request{Host: "www.ports.example", IPs: []string{"198.51.100.1"}, RuleSets: sets}, sel, false)
	if ex.Rule != "MATCH,Proxy" || len(ex.Uncertain) != 1 || ex.Uncertain[0].Rule != "RULE-SET,ports,REJECT" {
		t.Errorf("port condition: %+v", ex)
	}
	// No resolved addresses: GEOIP stays unknown, as before.
	ex, _ = route.Explain(r, route.Request{Host: "example.org", RuleSets: sets}, sel, false)
	if ex.Rule != "MATCH,Proxy" || len(ex.Uncertain) != 1 || ex.Uncertain[0].Rule != "GEOIP,us,us" || ex.Uncertain[0].Note != "domain not resolved; pass --resolve or --ip" {
		t.Errorf("unresolved: %+v", ex)
	}
	// No copy: unknown with the old note.
	delete(copies, "ai")
	ex, _ = route.Explain(r, route.Request{Host: "claude.ai", IPs: []string{"198.51.100.1"}, RuleSets: sets}, sel, false)
	if ex.Rule != "MATCH,Proxy" || len(ex.Uncertain) != 1 || ex.Uncertain[0].Note != "RULE-SET needs rule-set data" {
		t.Errorf("missing copy: %+v", ex)
	}
}

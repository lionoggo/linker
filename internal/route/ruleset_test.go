package route

import (
	"testing"

	"github.com/chenhg5/linker/internal/rulematch"
)

// A rule set's IP ranges match a domain only once the core has resolved
// it: after an earlier IP rule without no-resolve, as the compiler adds
// the resolve step. Before that, a domain is matched by name alone.
func TestRuleSetAddressesAfterResolve(t *testing.T) {
	mixed := rulematch.NewMatcher([]rulematch.Rule{{DomainSuffix: []string{"t.me"}, IPCIDR: []string{"149.154.160.0/20"}}})
	sets := func(name string) (*rulematch.Matcher, bool, error) { return mixed, name == "tg", nil }
	const head = `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
rule_sets:
  - {name: tg, url: "https://example.invalid/tg.list", format: list}
rules:
`
	ip := []string{"149.154.167.99"}
	for _, c := range []struct {
		rules  string
		ips    []string
		rule   string
		unsure int
	}{
		// No earlier IP rule: the core has no addresses; certain miss.
		{"  - RULE-SET,tg,HK\n  - MATCH,DIRECT\n", ip, "MATCH,DIRECT", 0},
		// An earlier IP rule resolves: the addresses decide.
		{"  - IP-CIDR,10.0.0.0/8,DIRECT\n  - RULE-SET,tg,HK\n  - MATCH,DIRECT\n", ip, "RULE-SET,tg,HK", 0},
		// Resolved but no addresses given: undecided, not a guess.
		{"  - IP-CIDR,10.0.0.0/8,DIRECT\n  - RULE-SET,tg,HK\n  - MATCH,DIRECT\n", nil, "MATCH,DIRECT", 2},
		// no-resolve on the IP rule: nothing resolves.
		{"  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve\n  - RULE-SET,tg,HK\n  - MATCH,DIRECT\n", ip, "MATCH,DIRECT", 0},
	} {
		ex, err := Explain(resolved(t, head+c.rules), Request{Host: "web.example", IPs: c.ips, RuleSets: sets}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if ex.Rule != c.rule || len(ex.Uncertain) != c.unsure {
			t.Errorf("%q %v: %s, uncertain %+v", c.rules, c.ips, ex.Rule, ex.Uncertain)
		}
	}
	// By name, with or without addresses.
	ex, _ := Explain(resolved(t, head+"  - RULE-SET,tg,HK\n  - MATCH,DIRECT\n"), Request{Host: "web.t.me", RuleSets: sets}, nil, false)
	if ex.Rule != "RULE-SET,tg,HK" {
		t.Errorf("by name: %s", ex.Rule)
	}
}

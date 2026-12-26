package route

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func listenerResolved(t *testing.T) *profile.Resolved {
	t.Helper()
	p, err := profile.Parse([]byte(`
mode: rule
listen: 127.0.0.1:7890
socks_listen: 127.0.0.1:7892
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
listeners:
  - {name: work, type: mixed, listen: 127.0.0.1:7900, rules: work}
  - {name: game, type: socks, listen: 127.0.0.1:7901, policy: Proxy}
  - {name: plain, type: http, listen: 127.0.0.1:7902}
sub_rules:
  work:
    - DOMAIN-SUFFIX,corp.example.com,REJECT
    - SUB-RULE,(NETWORK,udp),inner
  inner:
    - DOMAIN,u.example.com,Proxy
rules:
  - SUB-RULE,(DOMAIN-SUFFIX,example.io),inner
  - IN-TYPE,socks,REJECT
  - IN-PORT,7902,Proxy
  - DOMAIN,u.example.com,DIRECT
  - MATCH,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestExplainListeners(t *testing.T) {
	r := listenerResolved(t)
	for _, tc := range []struct {
		name string
		req  Request
		// policy, rule, sub-rule table and index, main rule index (-1: none)
		policy, rule, sub string
		subIndex, index   int
		fellBack          bool
		note              string
	}{
		{"listener table", Request{Host: "a.corp.example.com", Listener: "work"}, profile.PolicyReject, "DOMAIN-SUFFIX,corp.example.com,REJECT", "work", 0, -1, false, ""},
		{"nested table", Request{Host: "u.example.com", Network: "udp", Listener: "work"}, "Proxy", "DOMAIN,u.example.com,Proxy", "inner", 0, -1, false, ""},
		{"fall back", Request{Host: "u.example.com", Listener: "work"}, profile.PolicyDirect, "DOMAIN,u.example.com,DIRECT", "", 0, 3, true, "fell back to the main rules"},
		{"by in-port", Request{Host: "x.test", InPort: 7900}, profile.PolicyDirect, "MATCH,DIRECT", "", 0, 4, true, "listener work's sub-rule table work"},
		{"policy", Request{Host: "x.test", Listener: "game"}, "Proxy", "", "", 0, -1, false, "sends every connection to Proxy"},
		{"main SUB-RULE", Request{Host: "u.example.io"}, profile.PolicyDirect, "MATCH,DIRECT", "", 0, 4, false, ""},
		{"IN-TYPE main socks port", Request{Host: "x.test", InPort: 7892}, profile.PolicyReject, "IN-TYPE,socks,REJECT", "", 0, 1, false, ""},
		{"IN-PORT", Request{Host: "x.test", Listener: "plain"}, "Proxy", "IN-PORT,7902,Proxy", "", 0, 2, false, ""},
		{"main port", Request{Host: "x.test"}, profile.PolicyDirect, "MATCH,DIRECT", "", 0, 4, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex, err := Explain(r, tc.req, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			idx := -1
			if ex.RuleIndex != nil {
				idx = *ex.RuleIndex
			}
			sub := -1
			if ex.SubIndex != nil {
				sub = *ex.SubIndex
			}
			if tc.sub == "" {
				tc.subIndex = -1
			}
			if ex.Policy != tc.policy || ex.Rule != tc.rule || ex.SubRule != tc.sub || sub != tc.subIndex || idx != tc.index || ex.FellBack != tc.fellBack || !strings.Contains(ex.Note, tc.note) {
				t.Fatalf("got %+v (rule index %d, sub index %d)", ex, idx, sub)
			}
		})
	}
	// A SUB-RULE whose table matches: the table's rule, the SUB-RULE's index.
	r.SubRules["inner"] = append(r.SubRules["inner"], profile.Rule{Type: profile.RuleDomainSuffix, Value: "example.io", Policy: "Proxy", Line: "DOMAIN-SUFFIX,example.io,Proxy"})
	ex, err := Explain(r, Request{Host: "u.example.io"}, nil, true)
	if err != nil || ex.SubRule != "inner" || *ex.SubIndex != 1 || *ex.RuleIndex != 0 || ex.Policy != "Proxy" {
		t.Fatalf("%+v %v", ex, err)
	}
	if ex.Steps[1].Table != "inner" {
		t.Fatalf("steps %+v", ex.Steps)
	}
	for _, req := range []Request{{Host: "x", Listener: "nope"}, {Host: "x", Listener: "work", InPort: 1}, {Host: "x", InPort: 70000}} {
		if _, err := Explain(r, req, nil, false); err == nil {
			t.Errorf("%+v: no error", req)
		}
	}
	r.Mode = profile.ModeGlobal
	ex, _ = Explain(r, Request{Host: "x", Listener: "game"}, nil, false)
	if !strings.Contains(ex.Note, "rule mode only") {
		t.Fatalf("global mode note %q", ex.Note)
	}
}

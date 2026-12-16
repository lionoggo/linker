package daemon

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

const (
	devA = "SRC-IP-CIDR,198.51.100.2/32,DIRECT"
	devB = "SRC-IP-CIDR,2001:db8::2/128,REJECT"
)

func TestRuleSourcesAndErrors(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{
		devA,
		"SRC-IP-CIDR,198.51.100.0/24,REJECT",
		"PROCESS-NAME,Telegram,DIRECT",
		"IN-USER,work,DIRECT",
		"DOMAIN-SUFFIX,example.com,REJECT",
		"RULE-SET,ads,REJECT",
		"GEOIP,cn,DIRECT",
		"NOT,((NETWORK,udp)),DIRECT",
		"BOGUS,x,DIRECT",
		"MATCH,DIRECT",
	}
	got := s.Rules().Rules
	want := []string{"device", "manual", "app", "browser", "site", "list", "category", "manual", "", "final"}
	for i, r := range got {
		if r.Source != want[i] {
			t.Errorf("rule %d %q: source %q, want %q", i, r.Line, r.Source, want[i])
		}
	}
	if got[8].Error == "" || got[8].Line != "BOGUS,x,DIRECT" {
		t.Fatalf("unreadable line: %+v", got[8])
	}
	if len(got[7].Conditions) != 1 || got[7].Conditions[0].Type != "NETWORK" {
		t.Fatalf("logical conditions: %+v", got[7])
	}
}

func TestRuleTypes(t *testing.T) {
	s, _ := newHistService(t)
	rt := s.RuleTypes()
	if len(rt.Types) != len(profile.RuleTypes) {
		t.Fatalf("types: %d, want %d", len(rt.Types), len(profile.RuleTypes))
	}
	by := map[string]profile.RuleTypeInfo{}
	for _, ti := range rt.Types {
		if ti.Kind == "" || ti.Kind == "text" {
			t.Errorf("%s has no description in RuleTypeDetails", ti.Type)
		}
		by[ti.Type] = ti
	}
	if !by["IP-CIDR"].NoResolve || !by["IP-ASN"].NoResolve || by["DOMAIN"].NoResolve || !by["AND"].Logical || by["NOT"].MaxConditions != 1 {
		t.Fatalf("type details: %+v", rt.Types)
	}
	for _, ti := range rt.Types {
		if ti.Example == "" || ti.Logical {
			continue
		}
		if _, err := profile.ParseRule(ti.Type + "," + ti.Example + ",DIRECT"); err != nil {
			t.Errorf("%s example %q does not parse: %v", ti.Type, ti.Example, err)
		}
	}
	if len(rt.Policies) < 2 || rt.Policies[0] != "DIRECT" || rt.Policies[1] != "REJECT" {
		t.Fatalf("policies: %v", rt.Policies)
	}
	for _, g := range rt.Groups {
		if !slices.Contains(rt.Policies, g) {
			t.Fatalf("group %q missing from policies %v", g, rt.Policies)
		}
	}
}

func TestCheckRule(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{"DOMAIN,a.test,DIRECT", "MATCH,DIRECT"}
	zero, last := 0, 1
	for _, c := range []struct {
		rule  string
		index *int
		ok    bool
		error string
	}{
		{"DOMAIN-SUFFIX,example.com,DIRECT", nil, true, ""},
		{"IP-CIDR,10.0.0.0/8,REJECT,no-resolve", nil, true, ""},
		{"AND,((DOMAIN-SUFFIX,example.com),(OR,((NETWORK,udp),(DST-PORT,443)))),REJECT", nil, true, ""},
		{"IP-CIDR,10.0.0.300/8,DIRECT", nil, false, "bad CIDR"},
		{"DOMAIN-SUFFIX,example.com", nil, false, "want TYPE,VALUE,POLICY"},
		{"DOMAIN-SUFFIX,example.com,Nowhere", nil, false, "unknown policy"},
		{"RULE-SET,missing,DIRECT", nil, false, "unknown rule set"},
		{"NOT,((NETWORK,udp),(NETWORK,tcp)),DIRECT", nil, false, "NOT takes one condition"},
		{"MATCH,REJECT", nil, false, "MATCH cannot be added"},
		{"MATCH,REJECT", &last, true, ""},
		{"DOMAIN,b.test,DIRECT", &last, false, "must stay MATCH"},
		{"MATCH,REJECT", &zero, false, "only be the final rule"},
	} {
		res := s.CheckRule(api.RuleCheck{Rule: c.rule, Index: c.index})
		if res.OK != c.ok || !strings.Contains(res.Error, c.error) {
			t.Errorf("%q: %+v; want ok=%v error~%q", c.rule, res, c.ok, c.error)
		}
		if !res.OK && res.Suggestion == "" {
			t.Errorf("%q: no suggestion", c.rule)
		}
		if res.OK && (res.Rule == nil || res.Rule.Line == "") {
			t.Errorf("%q: no parsed rule", c.rule)
		}
	}
	bad := s.CheckRule(api.RuleCheck{Rule: "IP-CIDR,nope,DIRECT"})
	if !strings.Contains(bad.Suggestion, "IP-CIDR,10.0.0.0/8") {
		t.Errorf("suggestion should show the type's example: %q", bad.Suggestion)
	}
}

func TestUpdateRule(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{devA, "DOMAIN,a.test,DIRECT", "DOMAIN,b.test,DIRECT", "MATCH,DIRECT"}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 2, Rule: "DOMAIN-SUFFIX,b.test,REJECT", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Rules[2] != "DOMAIN,b.test,DIRECT" {
		t.Fatal("dry run changed rules")
	}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 2, Rule: "DOMAIN-SUFFIX,b.test,REJECT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 3, Rule: "MATCH,REJECT"}); err != nil {
		t.Fatal(err)
	}
	want := []string{devA, "DOMAIN,a.test,DIRECT", "DOMAIN-SUFFIX,b.test,REJECT", "MATCH,REJECT"}
	if !slices.Equal(s.prof.Rules, want) {
		t.Fatalf("rules: %v", s.prof.Rules)
	}
	// A device rule can change its policy, but not become a rule that
	// would sit above other device rules.
	s.prof.Rules = []string{devA, devB, "DOMAIN,a.test,DIRECT", "MATCH,DIRECT"}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 0, Rule: "SRC-IP-CIDR,198.51.100.2/32,REJECT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 0, Rule: "DOMAIN,c.test,DIRECT"}); err == nil {
		t.Fatal("a site rule replaced a device rule above another device rule")
	}
	for _, req := range []api.RuleUpdate{{Index: 9, Rule: "DOMAIN,c.test,DIRECT"}, {Index: 2, Rule: "DOMAIN,c.test"}, {Index: 3, Rule: "DOMAIN,c.test,DIRECT"}} {
		if _, err := s.UpdateRule(req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
}

func TestDeviceRulesStayFirst(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{devA, devB, "DOMAIN,a.test,DIRECT", "MATCH,DIRECT"}
	// Position 0 for an ordinary rule means the first place after devices.
	if _, err := s.AddRule(api.RuleAdd{Rule: "DOMAIN-SUFFIX,new.test,REJECT", Position: 0}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Rules[2] != "DOMAIN-SUFFIX,new.test,REJECT" {
		t.Fatalf("add at 0: %v", s.prof.Rules)
	}
	// A device rule added at the end goes to the end of the device rules.
	if _, err := s.AddRule(api.RuleAdd{Rule: "SRC-IP-CIDR,198.51.100.9/32,REJECT", Position: -1}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Rules[2] != "SRC-IP-CIDR,198.51.100.9/32,REJECT" || deviceRun(s.prof.Rules) != 3 {
		t.Fatalf("device add: %v", s.prof.Rules)
	}
	// Ordinary rules cannot move above device rules, nor devices below others.
	for _, m := range []api.RuleMove{{From: 3, To: 0}, {From: 4, To: 2}, {From: 0, To: 4}} {
		if _, err := s.MoveRule(m); err == nil {
			t.Fatalf("move %+v accepted: %v", m, s.prof.Rules)
		}
	}
	for _, m := range []api.RuleMove{{From: 0, To: 2}, {From: 4, To: 3}} {
		if _, err := s.MoveRule(m); err != nil {
			t.Fatalf("move %+v: %v", m, err)
		}
	}
	if !devicesFirst(s.prof.Rules) {
		t.Fatalf("devices not first: %v", s.prof.Rules)
	}
	// Apps and sites write their rules after the device rules too.
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "site.test", Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if !devicesFirst(s.prof.Rules) || deviceRun(s.prof.Rules) != 3 {
		t.Fatalf("site rule above devices: %v", s.prof.Rules)
	}
}

func TestExplainRuleIndex(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{devA, "DOMAIN-SUFFIX,example.com,REJECT", "MATCH,DIRECT"}
	ex, err := s.Explain(context.Background(), api.ExplainRequest{Request: route.Request{Host: "www.example.com"}})
	if err != nil || ex.RuleIndex == nil || *ex.RuleIndex != 1 {
		t.Fatalf("explain: %+v %v", ex, err)
	}
	ex, err = s.Explain(context.Background(), api.ExplainRequest{Request: route.Request{Host: "other.test"}})
	if err != nil || ex.RuleIndex == nil || *ex.RuleIndex != 2 {
		t.Fatalf("explain final: %+v %v", ex, err)
	}
}

func TestRulePoliciesIncludeTailnet(t *testing.T) {
	s, _ := newHistService(t)
	if _, e := s.checkRule(s.prof, "IP-CIDR,10.0.0.0/8,TAILNET", nil); e == nil {
		t.Fatal("TAILNET accepted without a tailscale block")
	}
	s.prof.Tailscale = &profile.Tailscale{}
	rt := s.RuleTypes()
	if len(rt.Policies) < 3 || rt.Policies[2] != "TAILNET" {
		t.Fatalf("policies: %v", rt.Policies)
	}
	if _, e := s.checkRule(s.prof, "IP-CIDR,10.0.0.0/8,TAILNET", nil); e != nil {
		t.Fatalf("tailnet policy refused: %v", e)
	}
}

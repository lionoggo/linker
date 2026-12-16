package profile

import (
	"fmt"
	"testing"
)

func TestParseFakeIPFilter(t *testing.T) {
	for in, want := range map[string]FakeIPFilterEntry{
		"example.com":         {FakeIPFilterExact, "example.com"},
		"Example.COM":         {FakeIPFilterExact, "example.com"},
		"+.example.com":       {FakeIPFilterSuffix, "example.com"},
		".example.com":        {FakeIPFilterSub, "example.com"},
		"*.example.com":       {FakeIPFilterOne, "example.com"},
		"geosite:Apple":       {FakeIPFilterGeoSite, "apple"},
		"GEOSITE:cn":          {FakeIPFilterGeoSite, "cn"},
		"rule-set:lan-names":  {FakeIPFilterRuleSet, "lan-names"},
		" RULE-SET:lan-names": {FakeIPFilterRuleSet, "lan-names"},
	} {
		if got, ok := ParseFakeIPFilter(in); !ok || got != want {
			t.Errorf("%q: %+v %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "+.", "*", "*.*.example.com", "exa mple.com", "geoip:cn", "rule-set:", "geosite:", "http://example.com", "example.com."} {
		if _, ok := ParseFakeIPFilter(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCheckFakeIPFilter(t *testing.T) {
	p := Default()
	p.RuleSets = []RuleSet{{Name: "lan-names", URL: "https://example.com/l.list", Format: RuleSetList}}
	p.FakeIPFilter = []string{"+.example.com", "rule-set:lan-names"}
	if err := p.CheckNetwork(); err != nil {
		t.Fatal(err)
	}
	p.FakeIPFilter = []string{"rule-set:nope"}
	if err := p.CheckNetwork(); err == nil || err.Args["name"] != "nope" {
		t.Fatalf("unknown rule set: %v", err)
	}
	p.FakeIPFilter = []string{"exa mple"}
	if err := p.CheckNetwork(); err == nil || err.Args["entry"] != "exa mple" {
		t.Fatalf("bad entry: %v", err)
	}
	p.FakeIPFilter = nil
	for i := 0; i <= MaxFakeIPFilter; i++ {
		p.FakeIPFilter = append(p.FakeIPFilter, fmt.Sprintf("n%d.example.com", i))
	}
	if err := p.CheckNetwork(); err == nil || err.Args["count"] != fmt.Sprint(MaxFakeIPFilter+1) {
		t.Fatalf("too many: %v", err)
	}
}

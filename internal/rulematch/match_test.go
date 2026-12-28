package rulematch

import (
	"net/netip"
	"testing"

	"github.com/chenhg5/linker/internal/ruleset"
)

func TestMatcherSource(t *testing.T) {
	src := `{"version":3,"rules":[
		{"domain":"exact.example","domain_suffix":["openai.com",".only-sub.example"]},
		{"domain_keyword":"nflx","domain_regex":["^gh-[0-9]+\\.example$"]},
		{"ip_cidr":["10.1.0.0/16","192.0.2.7"]},
		{"domain_suffix":"proc.example","process_name":["curl"]},
		{"type":"logical","mode":"and","rules":[{"domain":"logic.example"}]},
		{"domain":"inverted.example","invert":true}
	]}`
	m, err := Load([]byte(src), ruleset.FormatSource)
	if err != nil {
		t.Fatal(err)
	}
	ip := func(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }
	for _, c := range []struct {
		host  string
		ips   []netip.Addr
		known bool
		want  string
	}{
		{"exact.example", nil, true, "match"},
		{"sub.exact.example", nil, true, "unknown"}, // the logical and process rules
		{"openai.com", nil, true, "match"},
		{"api.openai.com", nil, true, "match"},
		{"notopenai.com", nil, true, "unknown"},
		{"a.only-sub.example", nil, true, "match"},
		{"ipv4-nflxvideo.net", nil, true, "match"},
		{"gh-12.example", nil, true, "match"},
		{"", ip("10.1.2.3"), true, "match"},
		{"", ip("192.0.2.7"), true, "match"},
		{"x.example", ip("10.1.2.3"), true, "match"},
	} {
		if got, _ := m.Match(c.host, c.ips, c.known); got != c.want {
			t.Errorf("%s %v: %s, want %s", c.host, c.ips, got, c.want)
		}
	}
	// Without the logical, process and invert rules a miss is certain;
	// with IP ranges and unknown addresses it is not.
	plain, _ := Load([]byte(`{"version":2,"rules":[{"domain_suffix":"openai.com"},{"ip_cidr":"10.0.0.0/8"}]}`), ruleset.FormatSource)
	if got, _ := plain.Match("example.org", nil, true); got != "no-match" {
		t.Errorf("plain miss: %s", got)
	}
	if got, why := plain.Match("example.org", nil, false); got != "unknown" || why != "addresses" {
		t.Errorf("unresolved: %s %s", got, why)
	}
	if got, _ := plain.Match("api.openai.com", nil, false); got != "match" {
		t.Errorf("domain hit with unknown addresses: %s", got)
	}
	if got, why := m.Match("proc.example", nil, true); got != "unknown" || why != "conditions" {
		t.Errorf("process rule: %s %s", got, why)
	}
	if _, err := Load([]byte(`not json`), ruleset.FormatSource); err == nil {
		t.Error("a damaged copy must not read")
	}
}

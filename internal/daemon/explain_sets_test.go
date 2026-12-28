package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// putCopy writes a local rule-set copy as the downloader leaves it.
func putCopy(t *testing.T, s *Service, name, format string, data []byte) string {
	t.Helper()
	s.saveRuleListMeta(name, ruleListMeta{Format: format, UpdatedAt: time.Now()})
	f := ruleListFile(s.ruleListBase(name), format)
	if err := os.WriteFile(f, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// Home's "Which line will it use?" and `linker route explain` check
// GEOSITE and RULE-SET rules against Linker's downloaded copies instead
// of skipping them as "only decided on a real connection".
func TestExplainUsesLocalRuleSetCopies(t *testing.T) {
	s := siteService(t)
	s.prof.RuleSets = []profile.RuleSet{
		{Name: "ai", URL: "https://example.invalid/ai.json", Format: "source"},
		{Name: "gone", URL: "https://example.invalid/gone.list", Format: profile.RuleSetList},
	}
	s.prof.Rules = []string{"RULE-SET,gone,REJECT", "RULE-SET,ai,DIRECT", "GEOSITE,netflix,REJECT", "MATCH,Proxy"}
	putCopy(t, s, "ai", ruleset.FormatSource, []byte(`{"version":2,"rules":[{"domain_suffix":["openai.com"]},{"domain":"claude.ai"}]}`))
	geo := profile.GeoRuleSetName("geosite-netflix")
	// A .srs written by the core is read the same way (internal/core/singbox).
	putCopy(t, s, geo, ruleset.FormatSource, []byte(`{"version":2,"rules":[{"domain_suffix":"netflix.com","domain_keyword":["nflx"]}]}`))
	if err := os.WriteFile(filepath.Join(s.home, "rulesets", "geo.json"), []byte(`{"geosite-netflix":"https://example.invalid/geosite-netflix.srs"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	explain := func(host string) (rule string, uncertain []string) {
		t.Helper()
		ex, err := s.Explain(context.Background(), api.ExplainRequest{}.WithHost(host))
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range ex.Uncertain {
			uncertain = append(uncertain, st.Rule+": "+st.Note)
		}
		return ex.Rule, uncertain
	}
	for host, want := range map[string]string{
		"api.openai.com":     "RULE-SET,ai,DIRECT",
		"claude.ai":          "RULE-SET,ai,DIRECT",
		"www.netflix.com":    "GEOSITE,netflix,REJECT",
		"ipv4-nflxvideo.net": "GEOSITE,netflix,REJECT",
		"example.org":        "MATCH,Proxy",
	} {
		rule, uncertain := explain(host)
		if rule != want {
			t.Errorf("%s: rule %q, want %q", host, rule, want)
		}
		// Only the set without a copy is left undecided, as before.
		if len(uncertain) != 1 || !strings.HasPrefix(uncertain[0], "RULE-SET,gone,REJECT: RULE-SET needs rule-set data") {
			t.Errorf("%s: uncertain %q", host, uncertain)
		}
	}
	// A changed copy is read again; an unchanged one comes from the cache.
	f := putCopy(t, s, "ai", ruleset.FormatSource, []byte(`{"version":2,"rules":[{"domain_suffix":["anthropic.com"]}]}`))
	later := time.Now().Add(time.Minute)
	_ = os.Chtimes(f, later, later)
	if rule, _ := explain("api.openai.com"); rule != "MATCH,Proxy" {
		t.Errorf("after the update: %q", rule)
	}
	if rule, _ := explain("console.anthropic.com"); rule != "RULE-SET,ai,DIRECT" {
		t.Errorf("after the update: %q", rule)
	}
}

// The matchers are dropped once nothing was explained for a while.
func TestExplainCacheDropsItsMatchers(t *testing.T) {
	c := &setCache{m: map[string]cachedSet{"a": {}}}
	c.mu.Lock()
	c.used()
	c.mu.Unlock()
	defer c.idle.Stop()
	c.drop()
	if c.m != nil {
		t.Fatalf("matchers kept: %v", c.m)
	}
}

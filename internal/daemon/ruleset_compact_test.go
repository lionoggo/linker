package daemon

import (
	"bytes"
	"os"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// Lists an earlier Linker stored as source get a binary copy at start; the
// source file stays, and IP-ASN data, which Linker reads itself, is left.
func TestCompactStoredRuleSets(t *testing.T) {
	s := siteService(t)
	asn := profile.ASNRuleSetName("13335")
	s.prof.RuleSets = []profile.RuleSet{
		{Name: "ai", URL: "https://example.invalid/ai.json", Format: profile.RuleSetList},
		{Name: asn, URL: "https://example.invalid/asn.json", Format: profile.RuleSetList},
	}
	src := []byte(`{"version":2,"rules":[{"domain_suffix":["openai.com"]}]}`)
	source := putCopy(t, s, "ai", ruleset.FormatSource, src)
	putCopy(t, s, asn, ruleset.FormatSource, []byte(`{"version":2,"rules":[{"ip_cidr":["1.1.1.0/24"]}]}`))
	before := s.ruleListMeta("ai")

	s.compactStoredRuleSets(s.prof)

	m := s.ruleListMeta("ai")
	if m.Format != ruleset.FormatBinary || !m.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("meta %+v, was %+v", m, before)
	}
	files := s.ruleSetFiles(s.prof)
	if f := files["ai"]; f.Format != ruleset.FormatBinary || f.Path != ruleListFile(s.ruleListBase("ai"), ruleset.FormatBinary) {
		t.Fatalf("the core gets %+v", f)
	}
	if b, err := os.ReadFile(source); err != nil || !bytes.Equal(b, src) {
		t.Fatalf("source copy: %q, %v", b, err)
	}
	if f := files[asn]; f.Format != ruleset.FormatSource {
		t.Fatalf("IP-ASN data: %+v", f)
	}
}

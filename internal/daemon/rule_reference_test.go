package daemon

import (
	"net/url"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

func TestRuleReferencesUseLoadedConfigurationAndPreserveHistory(t *testing.T) {
	s, h := newHistService(t)
	now := time.Now()
	s.runReferences.Store(&ruleReferences{Revision: "old-config", LoadedAt: now, Indexes: map[string]int{"domain=example.test": 2}, Layers: map[string]string{}})
	c := core.Connection{ID: "known", Host: "example.test", Rule: "domain=example.test", Start: now.Add(time.Second)}
	h.open = []core.Connection{c}
	l, err := s.Requests(url.Values{})
	if err != nil || len(l.Requests) != 1 {
		t.Fatal("request fixture unavailable")
	}
	if l.Requests[0].RuleIndex == nil || *l.Requests[0].RuleIndex != 2 || l.Requests[0].RuleRevision != "old-config" {
		t.Fatal("loaded rule reference missing")
	}
	h.open = nil
	h.closed = []core.Connection{c}
	s.pollClosed()
	s.runReferences.Store(&ruleReferences{Revision: "new-config", LoadedAt: now.Add(2 * time.Second), Indexes: map[string]int{"domain=example.test": 0}})
	l, err = s.Requests(url.Values{})
	if err != nil || len(l.Requests) != 1 || l.Requests[0].RuleRevision != "old-config" || *l.Requests[0].RuleIndex != 2 {
		t.Fatal("historical request relabeled by new rules")
	}
	if r := s.ruleReference(c); r.Index != nil || r.Revision != "" {
		t.Fatal("a pre-reload connection was assigned a new index")
	}
}

func TestRuleIndexesDoNotPairUnknownOrLayeredRules(t *testing.T) {
	if len(ruleIndexes([]string{"x"}, nil, func(int) (string, int) { return "", 0 })) != 0 {
		t.Fatal("unpaired rule received an index")
	}
	got := ruleIndexes([]string{"system", "duplicate", "duplicate", "own"}, []int{-1, 0, 1, 2}, func(i int) (string, int) {
		if i == 0 {
			return "module:First", -1
		}
		return "", i
	})
	if len(got) != 1 || got["own"] != 2 {
		t.Fatal("a layered or duplicate condition received a profile index")
	}
}

func TestRuleAnchorFollowsConditionAndUndoRejectsLaterChoice(t *testing.T) {
	s, _, _ := routingFixture(t)
	anchor := s.prof.Rules[8]
	if _, err := s.AddRule(api.RuleAdd{Rule: "DOMAIN,other.test,DIRECT", Position: 0}); err != nil {
		t.Fatal(err)
	}
	pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN,login.google.com,Proxy", BeforeRule: anchor})
	if err != nil || !pv.CanApply || pv.Index != 9 {
		t.Fatalf("anchor: %+v %v", pv, err)
	}
	r, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID})
	if err != nil || r.UndoBase == "" {
		t.Fatal("rule apply did not bind undo state")
	}
	if _, err = s.Select(api.SelectRequest{Group: "Proxy", Member: "us"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PreviewRestore(api.RestorePreviewRequest{BackupID: r.BackupID, ExpectRevision: r.Revision, ExpectBase: r.UndoBase}); err == nil {
		t.Fatal("undo would restore over a later group choice")
	}
}

func TestRuleReferencesStayValidAcrossSelectionButPreviewsInvalidate(t *testing.T) {
	s, c, _ := routingFixture(t)
	before, profileRevision := s.Rules(), s.rev
	starts := c.starts
	loaded := s.runReferences.Load()
	loaded.Indexes = map[string]int{"domain=accounts.google.com": 5}
	old := core.Connection{ID: "before", Rule: "domain=accounts.google.com", Start: loaded.LoadedAt.Add(time.Second)}
	oldRef := s.ruleReference(old)
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "us"}); err != nil {
		t.Fatal(err)
	}
	after := s.Rules()
	if after.Revision != before.Revision || after.PreviewBase == before.PreviewBase || s.rev != profileRevision || c.starts != starts {
		t.Fatal("selection must invalidate previews without changing configured rule identity or reloading")
	}
	next := s.ruleReference(core.Connection{ID: "after", Rule: old.Rule, Start: old.Start.Add(time.Second)})
	if next.Index == nil || *next.Index != 5 || next.Revision != after.Revision || s.ruleReference(old).Revision != oldRef.Revision {
		t.Fatal("selection made new requests stale or relabelled an existing request")
	}
	before = after
	addModule(t, s, api.ModuleSource{Text: "name: Reference module\nrules:\n - DOMAIN,reference.test,DIRECT\n"})
	if s.Rules().Revision == before.Revision {
		t.Fatal("display reference did not change with module rules")
	}
}

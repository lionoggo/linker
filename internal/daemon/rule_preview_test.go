package daemon

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

func ruleInt(v int) *int { return &v }

func routingFixture(t *testing.T) (*Service, *tempCore, *time.Time) {
	t.Helper()
	s, c, now := newTempService(t)
	p := s.prof.Clone()
	p.Rules = []string{devA,
		"AND,((PROCESS-NAME,Google Chrome Helper (Aperitif)),(DOMAIN-SUFFIX,claude.ai)),Proxy",
		"AND,((PROCESS-NAME,Google Chrome Helper (Aperitif Renderer)),(DOMAIN-SUFFIX,claude.ai)),Proxy",
		"DOMAIN-SUFFIX,claude.ai,Proxy", "DOMAIN-SUFFIX,anthropic.com,Proxy",
		"DOMAIN,accounts.google.com,Proxy", "DOMAIN,oauth2.googleapis.com,Proxy",
		"PROCESS-NAME,claude,Proxy", "DOMAIN-SUFFIX,google.com,DIRECT", "MATCH,DIRECT"}
	y, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(y), Revision: s.rev}); err != nil {
		t.Fatal(err)
	}
	return s, c, now
}

func checkRoutingFixture(t *testing.T, s *Service) {
	t.Helper()
	for _, helper := range []string{"Google Chrome Helper (Aperitif)", "Google Chrome Helper (Aperitif Renderer)"} {
		for _, tc := range []struct{ host, policy string }{{"claude.ai", "Proxy"}, {"api.anthropic.com", "Proxy"}, {"accounts.google.com", "Proxy"}, {"www.google.com", "DIRECT"}} {
			ex, err := s.Explain(context.Background(), api.ExplainRequest{Request: route.Request{Host: tc.host, Process: "/fixtures/" + helper}})
			if err != nil || ex.Policy != tc.policy {
				t.Fatalf("%s with %s: %+v %v", tc.host, helper, ex, err)
			}
		}
	}
}

func TestRulePreviewAppendShadowAndExplicitResolution(t *testing.T) {
	s, _, _ := routingFixture(t)
	before := slices.Clone(s.prof.Rules)
	profileData, _ := os.ReadFile(s.profilePath())
	stateData, _ := os.ReadFile(s.statePath())
	pointsBefore := len(points(t, s).Backups)
	blocked, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN-SUFFIX,login.google.com,Proxy"})
	if err != nil {
		t.Fatal(err)
	}
	if blocked.CanApply || blocked.Shadow == nil || blocked.Shadow.Index == nil || *blocked.Shadow.Index != 8 || blocked.Index != len(before)-1 {
		t.Fatalf("shadow: %+v", blocked)
	}
	if _, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: blocked.PreviewID}); err == nil {
		t.Fatal("applied a fully shadowed new condition")
	}
	if !slices.Equal(s.prof.Rules, before) || len(points(t, s).Backups) != pointsBefore {
		t.Fatal("preview changed configuration or recovery history")
	}
	gotProfile, _ := os.ReadFile(s.profilePath())
	gotState, _ := os.ReadFile(s.statePath())
	if string(gotProfile) != string(profileData) || string(gotState) != string(stateData) {
		t.Fatal("preview wrote configuration or state")
	}
	pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN-SUFFIX,login.google.com,Proxy", Position: blocked.Shadow.Position})
	if err != nil || !pv.CanApply {
		t.Fatalf("resolved: %+v %v", pv, err)
	}
	dry, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID, DryRun: true})
	if err != nil || dry.Applied || !slices.Equal(s.prof.Rules, before) {
		t.Fatalf("dry-run: %+v %v", dry, err)
	}
	ch, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID})
	if err != nil || !ch.Saved || !ch.Live || ch.BackupID == "" {
		t.Fatalf("apply: %+v %v", ch, err)
	}
	if _, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID}); err == nil {
		t.Fatal("preview reused")
	}
	withoutNew := slices.Delete(slices.Clone(s.prof.Rules), 8, 9)
	if !slices.Equal(withoutNew, before) {
		t.Fatal("insertion reordered unrelated rules")
	}
	checkRoutingFixture(t, s)
	if ex, err := s.Explain(context.Background(), api.ExplainRequest{Request: route.Request{Host: "login.google.com"}}); err != nil || ex.Policy != "Proxy" {
		t.Fatalf("login: %+v %v", ex, err)
	}
}

func TestRuleEditsKeepExistingPositionsAndLogicalConditions(t *testing.T) {
	s, _, _ := routingFixture(t)
	before := slices.Clone(s.prof.Rules)
	for _, line := range []string{"DOMAIN,accounts.google.com,Proxy", "DOMAIN-SUFFIX,anthropic.com,Proxy"} {
		if _, err := s.AddRule(api.RuleAdd{Rule: line, Position: 0}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(before, s.prof.Rules) {
		t.Fatal("repeated add moved an existing rule")
	}
	alpha := "AND,((DOMAIN,alpha.test),(NETWORK,tcp)),DIRECT"
	beta := "AND,((DOMAIN,beta.test),(NETWORK,tcp)),DIRECT"
	for _, line := range []string{alpha, beta} {
		if _, err := s.AddRule(api.RuleAdd{Rule: line, Position: -1}); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Contains(s.prof.Rules, alpha) || !slices.Contains(s.prof.Rules, beta) {
		t.Fatal("distinct logical conditions collapsed")
	}
	if _, err := s.AddRule(api.RuleAdd{Rule: "PROCESS-NAME,legacy-helper,DIRECT", Position: 2}); err != nil {
		t.Fatal(err)
	}
	old := slices.Clone(s.prof.Rules)
	if _, err := s.RouteApp(api.AppRoute{Name: "Browser", Matches: []string{"legacy-helper", "new-helper"}, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	for i, line := range old[:len(old)-1] {
		if i == 2 {
			if s.prof.Rules[i] != "PROCESS-NAME,legacy-helper,App: Browser" {
				t.Fatal("existing app condition moved")
			}
			continue
		}
		if s.prof.Rules[i] != line {
			t.Fatal("app creation moved unrelated conditions")
		}
	}
	checkRoutingFixture(t, s)
}

func TestRulePreviewRejectsConfigurationSelectionAndExpiryChanges(t *testing.T) {
	for _, kind := range []string{"configuration", "selection", "expiry", "temporary-expiry"} {
		t.Run(kind, func(t *testing.T) {
			s, _, now := routingFixture(t)
			if kind == "temporary-expiry" {
				if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "temporary.test", Via: "proxy", Temporary: api.Temporary{For: "2h"}}); err != nil {
					t.Fatal(err)
				}
			}
			pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "update", Index: ruleInt(5), Rule: "DOMAIN,accounts.google.com,REJECT"})
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "configuration":
				_, err = s.AddRule(api.RuleAdd{Rule: "DOMAIN,other.test,DIRECT", Position: -1})
			case "selection":
				_, err = s.Select(api.SelectRequest{Group: "Proxy", Member: "us"})
			case "expiry":
				*now = now.Add(rulePreviewTTL + time.Second)
			case "temporary-expiry":
				*now = now.Add(3 * time.Hour)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := slices.Clone(s.prof.Rules)
			if _, err = s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID}); err == nil {
				t.Fatal("stale draft applied")
			}
			if !slices.Equal(before, s.prof.Rules) {
				t.Fatal("stale draft changed rules")
			}
		})
	}
}

func TestRulePreviewMoveBackupAndSavedReloadFailure(t *testing.T) {
	s, c := newBackupService(t)
	pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN,created.test,DIRECT"})
	if err != nil {
		t.Fatal(err)
	}
	c.failReload = true
	ch, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID})
	if err != nil || !ch.Saved || ch.Live || ch.Error == nil || ch.BackupID == "" {
		t.Fatalf("saved failure lost: %+v %v", ch, err)
	}
	c.failReload = false
	index := slices.Index(s.prof.Rules, "DOMAIN,created.test,DIRECT")
	move, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "move", From: &index, To: ruleInt(0)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: move.PreviewID})
	if err != nil || result.BackupID == "" || s.prof.Rules[0] != "DOMAIN,created.test,DIRECT" {
		t.Fatalf("move: %+v %v", result, err)
	}
}

func TestRulePreviewExistingLayersStayAhead(t *testing.T) {
	s, _, _ := routingFixture(t)
	addModule(t, s, api.ModuleSource{Text: "name: Existing\nrules:\n - DOMAIN-SUFFIX,layer.test,DIRECT\n"})
	pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN,layer.test,Proxy"})
	if err != nil || pv.CanApply || pv.Shadow == nil || pv.Shadow.Layer != "module:Existing" || pv.Shadow.Position != nil {
		t.Fatalf("layer: %+v %v", pv, err)
	}
	other, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "add", Rule: "DOMAIN,not-layer.test,Proxy"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SetModuleEnabled(api.ModuleRef{Name: "Existing"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApplyRuleEdit(api.RuleEditApply{PreviewID: other.PreviewID}); err == nil {
		t.Fatal("module change did not invalidate preview")
	}
}

func TestCategoryUpdatesKeepNonContiguousPositions(t *testing.T) {
	s, _, _ := routingFixture(t)
	lines := []string{"GEOSITE,youtube,DIRECT", "DOMAIN,between.test,DIRECT", "GEOSITE,netflix,DIRECT", "MATCH,DIRECT"}
	got := setCategory(lines, SiteCategories[2], "Proxy")
	if got[0] != "GEOSITE,youtube,Proxy" || got[1] != lines[1] || got[2] != "GEOSITE,netflix,Proxy" {
		t.Fatalf("category moved: %v", got)
	}
	if _, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "category", Category: "ai", Policy: "Proxy"}); err != nil {
		t.Fatal(err)
	}
}

func TestRulePreviewRejectsSubnetNetworkChange(t *testing.T) {
	s, _, _ := routingFixture(t)
	s.setNetwork(homeNet)
	if _, err := s.AddRule(api.RuleAdd{Rule: "SUBNET,ROUTER:192.168.1.1,DIRECT", Position: 1}); err != nil {
		t.Fatal(err)
	}
	for _, network := range []netinfo.Snapshot{homeNet, cafeNet} {
		s.setNetwork(network)
		pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "update", Index: ruleInt(6), Rule: "DOMAIN,accounts.google.com,REJECT", Sample: &route.Request{Host: "accounts.google.com"}})
		if err != nil || len(pv.Impacts) == 0 {
			t.Fatalf("preview: %+v %v", pv, err)
		}
		want := "REJECT"
		next := homeNet
		if network.Gateway == homeNet.Gateway {
			want, next = "DIRECT", cafeNet
		}
		if pv.Impacts[0].After.Policy != want {
			t.Fatalf("network match: %+v", pv.Impacts[0])
		}
		before, revision, backups := slices.Clone(s.prof.Rules), s.rev, len(points(t, s).Backups)
		s.setNetwork(next)
		if _, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID}); err == nil {
			t.Fatal("applied a preview from another SUBNET network")
		}
		if !slices.Equal(before, s.prof.Rules) || revision != s.rev || len(points(t, s).Backups) != backups {
			t.Fatal("stale network preview changed profile or backups")
		}
		fresh, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "update", Index: ruleInt(6), Rule: "DOMAIN,accounts.google.com,REJECT", Sample: &route.Request{Host: "accounts.google.com"}})
		if err != nil || fresh.Impacts[0].After.Policy == want {
			t.Fatalf("fresh preview did not show new network result: %+v %v", fresh, err)
		}
	}
}

func TestCategoryPreviewChecksEveryNewConditionForShadow(t *testing.T) {
	for _, layer := range []string{"module", "override", "existing", "later-condition"} {
		t.Run(layer, func(t *testing.T) {
			s, _, _ := routingFixture(t)
			line, category := "GEOSITE,category-ai-!cn,DIRECT", "ai"
			if layer == "later-condition" {
				line, category = "GEOSITE,netflix,DIRECT", "streaming"
			}
			switch layer {
			case "module", "existing", "later-condition":
				addModule(t, s, api.ModuleSource{Text: "name: Category cover\nrules:\n - " + line + "\n"})
			case "override":
				_, err := s.SetOverride(api.OverrideSet{Override: profile.Override{Name: "Category cover", Rules: &profile.OverrideRules{Prepend: []string{line}}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if layer == "existing" {
				if _, err := s.AddRule(api.RuleAdd{Rule: line, Position: -1}); err != nil {
					t.Fatal(err)
				}
			}
			pv, err := s.PreviewRuleEdit(api.RuleEdit{Kind: "category", Category: category, Policy: "Proxy"})
			if err != nil {
				t.Fatal(err)
			}
			if pv.Shadow == nil || pv.CanApply != (layer == "existing") {
				t.Fatalf("category shadow: %+v", pv)
			}
			before := slices.Clone(s.prof.Rules)
			result, err := s.ApplyRuleEdit(api.RuleEditApply{PreviewID: pv.PreviewID})
			if layer == "existing" {
				if err != nil || !result.Saved || result.Shadow == nil {
					t.Fatalf("existing category update: %+v %v", result, err)
				}
			} else if err == nil || !slices.Equal(before, s.prof.Rules) {
				t.Fatal("completely covered new category was applied")
			}
		})
	}
}

func TestRuleCoverProofIsConservative(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{{"DOMAIN-SUFFIX,google.com,DIRECT", "DOMAIN,accounts.google.com,REJECT", true}, {"DOMAIN,google.com,DIRECT", "DOMAIN-SUFFIX,google.com,REJECT", false}, {"PROCESS-NAME,helper,DIRECT", "PROCESS-NAME,Helper,REJECT", false}, {"DOMAIN-REGEX,.*google.*,DIRECT", "DOMAIN,google.com,REJECT", false}} {
		a, e1 := profile.ParseRule(tc.a)
		b, e2 := profile.ParseRule(tc.b)
		if e1 != nil || e2 != nil {
			t.Fatal("invalid containment fixture")
		}
		if ruleCovers(a, b) != tc.want {
			t.Fatalf("unexpected containment for %s and %s", tc.a, tc.b)
		}
	}
}

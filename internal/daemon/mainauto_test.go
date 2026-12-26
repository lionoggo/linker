package daemon

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

func setMain(t *testing.T, s *Service, g profile.Group) api.Change {
	t.Helper()
	ch, err := s.SetGroup(api.GroupSet{Group: g})
	if err != nil {
		t.Fatal(err)
	}
	return ch
}

// wantMainOnAuto checks that Proxy is a select group on group auto, which
// has these members.
func wantMainOnAuto(t *testing.T, s *Service, auto, members string) {
	t.Helper()
	main, _ := groupNamed(s.prof, "Proxy")
	a, ok := groupNamed(s.prof, auto)
	if mainGroupOf(s.prof) != "Proxy" || main.Type != profile.GroupSelect || !slices.Contains(main.Proxies, auto) || s.st.Selected["Proxy"] != auto {
		t.Fatalf("main %+v selected %v", main, s.st.Selected)
	}
	if !ok || strings.Join(a.Proxies, ",") != members {
		t.Fatalf("auto %+v", a)
	}
}

// Making the main group automatic left no group to choose a line in: the
// Lines page showed no lines, however many subscriptions were added.
func TestSetMainGroupAutomaticKeepsTheLines(t *testing.T) {
	s := newGroupService(t)
	req := profile.Group{Name: "Proxy", Type: profile.GroupURLTest, Proxies: []string{"DIRECT", "hk", "jp"}, Interval: "1m"}
	rev := s.rev
	if _, err := s.SetGroup(api.GroupSet{Group: req, DryRun: true}); err != nil || s.rev != rev {
		t.Fatalf("dry run: %v", err)
	}
	ch := setMain(t, s, req)
	if ch.SummaryCode != api.SumGroupMainAuto || !maps.Equal(ch.SummaryArgs, map[string]string{"group": "Proxy", "name": "Auto"}) || ch.BackupID == "" {
		t.Fatalf("change %+v", ch)
	}
	// Not DIRECT: it would often win the speed test.
	wantMainOnAuto(t, s, "Auto", "hk,jp")
	if a, _ := groupNamed(s.prof, "Auto"); a.Type != profile.GroupURLTest || a.Interval != "1m" {
		t.Fatalf("auto %+v", a)
	}
	if main, _ := groupNamed(s.prof, "Proxy"); strings.Join(main.Proxies, ",") != "Auto,DIRECT,hk,jp" || main.Interval != "" {
		t.Fatalf("main %+v", main)
	}
	// Once more: the automatic group there is used, not a second one.
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "jp"}); err != nil {
		t.Fatal(err)
	}
	setMain(t, s, profile.Group{Name: "Proxy", Type: profile.GroupURLTest, Proxies: []string{"Auto", "DIRECT", "hk", "jp"}})
	wantMainOnAuto(t, s, "Auto", "hk,jp")
	if len(s.prof.Groups) != 2 {
		t.Fatalf("groups %+v", s.prof.Groups)
	}
	// Another kind gets a group of its own.
	setMain(t, s, profile.Group{Name: "Proxy", Type: profile.GroupFallback, Proxies: []string{"hk", "jp"}})
	wantMainOnAuto(t, s, "Fallback", "hk,jp")
}

func TestSetMainGroupAutomaticNeedsALine(t *testing.T) {
	s := newGroupService(t)
	_, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Proxy", Type: profile.GroupURLTest, Proxies: []string{"DIRECT"}}})
	wantReason(t, err, api.CodeInvalid, api.ReasonGroupFewLines, map[string]string{"group": "Proxy", "count": "0"})
	if main, _ := groupNamed(s.prof, "Proxy"); main.Type != profile.GroupSelect {
		t.Fatalf("main %+v", main)
	}
}

// Renamed and made automatic in one save.
func TestRenameMainGroupAutomatic(t *testing.T) {
	s := newGroupService(t)
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "jp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGroup(api.GroupSet{OldName: "Proxy", Group: profile.Group{Name: "Main", Type: profile.GroupURLTest, Proxies: []string{"hk", "jp"}}}); err != nil {
		t.Fatal(err)
	}
	if mainGroupOf(s.prof) != "Main" || !maps.Equal(s.st.Selected, map[string]string{"Main": "Auto"}) || !slices.Contains(s.prof.Rules, "MATCH,Main") {
		t.Fatalf("selected %v groups %+v rules %v", s.st.Selected, s.prof.Groups, s.prof.Rules)
	}
}

// A profile an earlier version left without a main group gets it back. An
// app's own group is not the main one.
func TestAddAutoGroupBringsTheMainGroupBack(t *testing.T) {
	s := newGroupService(t)
	p := s.prof.Clone()
	p.Groups = []profile.Group{
		{Name: "Other", Type: profile.GroupFallback, Proxies: []string{"hk"}},
		{Name: "Proxy", Type: profile.GroupURLTest, Proxies: []string{"DIRECT", "hk", "jp"}},
		{Name: "App: x", Type: profile.GroupSelect, IncludeAll: true},
	}
	s.mu.Lock()
	_, err := s.apply(p, false, sum(api.SumGroupSet, "", "name", "Proxy"))
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if m := mainGroupOf(s.prof); m != "" {
		t.Fatalf("main group %q", m)
	}
	ch, err := s.AddAutoGroup(api.GroupAddAuto{Name: "自动"})
	if err != nil || ch.SummaryCode != api.SumGroupMainAuto {
		t.Fatalf("%v %+v", err, ch)
	}
	wantMainOnAuto(t, s, "自动", "hk,jp")
}

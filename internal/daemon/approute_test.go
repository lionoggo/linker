package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

type appSelectionCore struct{ *tempCore }

func (c appSelectionCore) Groups() ([]core.GroupState, error) {
	groups, err := c.tempCore.Groups()
	for group, member := range c.sel {
		if group != "Proxy" {
			groups = append(groups, core.GroupState{Name: group, Type: "select", Selected: member})
		}
	}
	return groups, err
}

func TestAppRouteRepeatsSavedChoiceOverNetworkSelection(t *testing.T) {
	for _, dry := range []bool{true, false} {
		t.Run(map[bool]string{true: "dry-run", false: "apply"}[dry], func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tempProfile), 0o600); err != nil {
				t.Fatal(err)
			}
			c := &tempCore{}
			s, err := New(Config{Home: home, Core: appSelectionCore{c}, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.Start(api.StartRequest{}); err != nil {
				t.Fatal(err)
			}
			req := api.AppRoute{Name: "Browser", Matches: []string{"Browser Helper"}, Via: "direct"}
			if _, err := s.RouteApp(req); err != nil {
				t.Fatal(err)
			}
			group := appGroupName(req.Name)
			before, starts := slices.Clone(s.prof.Rules), c.starts
			s.netOv.sel = map[string]string{group: "us"}
			if err := c.Select(group, "us"); err != nil {
				t.Fatal(err)
			}
			req.DryRun = dry
			result, err := s.RouteApp(req)
			if err != nil || !result.Changed || result.Applied == dry {
				t.Fatalf("route: %+v %v", result, err)
			}
			if !slices.Equal(before, s.prof.Rules) || c.starts != starts {
				t.Fatal("fast selection changed rule order or reloaded")
			}
			if dry {
				if c.sel[group] != "us" || s.netOv.sel[group] != "us" {
					t.Fatal("dry-run changed the live network choice")
				}
			} else {
				if c.sel[group] != "DIRECT" || s.netOv.sel[group] != "" {
					t.Fatal("manual app route did not override network selection")
				}
				again, err := s.RouteApp(req)
				if err != nil || again.Changed {
					t.Fatalf("identical route is not a no-op: %+v %v", again, err)
				}
				if s.runReferences.Load().Revision != s.Rules().Revision {
					t.Fatal("fast app selection invalidated new request references")
				}
				// Runtime truth can also differ without a network overlay.
				if err := c.Select(group, "us"); err != nil {
					t.Fatal(err)
				}
				actual, err := s.RouteApp(req)
				if err != nil || !actual.Changed || c.sel[group] != "DIRECT" {
					t.Fatalf("ignored actual core selection: %+v %v", actual, err)
				}
			}
		})
	}
}

// The automatic groups earlier Linkers made become smart groups in place;
// groups of other shapes, the user's own, stay as they are.
func TestMigrateAutoGroups(t *testing.T) {
	p := &profile.Profile{Groups: []profile.Group{
		{Name: "Proxy", Type: profile.GroupSelect, Proxies: []string{"a"}},
		// What earlier Linkers made.
		{Name: "Auto", Type: profile.GroupURLTest, IncludeAll: true},
		{Name: "Auto JP", Type: profile.GroupSelect, Pick: profile.PickSpeed, Country: "JP"},
		{Name: "Auto 2", Type: profile.GroupSelect, Pick: profile.PickSpeed, IncludeAll: true},
		{Name: "Auto US 2", Type: profile.GroupURLTest, Country: "US"},
		// The user's own: other names, or anything set by hand.
		{Name: "Mine", Type: profile.GroupSelect, Pick: profile.PickSpeed, Proxies: []string{"a", "b"}},
		{Name: "Fast", Type: profile.GroupSelect, Pick: profile.PickSpeed, IncludeAll: true},
		{Name: "My test", Type: profile.GroupURLTest, Proxies: []string{"a", "b"}},
		{Name: "Filtered", Type: profile.GroupURLTest, IncludeAll: true, Use: []string{"sub"}, Filter: "HK"},
		{Name: "♻️ 自动选择", Type: profile.GroupURLTest, IncludeAll: true, URL: "https://www.gstatic.com/generate_204", Interval: "300s", Tolerance: 50}, // from Clash
		{Name: "Auto HK", Type: profile.GroupURLTest, Country: "HK", Interval: "10m"},                                                                 // hand-tuned
		{Name: "Auto SG", Type: profile.GroupURLTest, IncludeAll: true, Tolerance: 80},                                                                // hand-tuned
		{Name: "Auto KR", Type: profile.GroupURLTest, Country: "JP"},                                                                                  // name and country disagree
		{Name: "Smart", Type: profile.GroupSmart, IncludeAll: true},
	}}
	if !migrateAutoGroups(p) {
		t.Fatal("nothing migrated")
	}
	want := map[string]string{
		"Proxy": "select", "Auto": "smart", "Auto JP": "smart", "Auto 2": "smart", "Auto US 2": "smart",
		"Mine": "select", "Fast": "select", "My test": "url-test", "Filtered": "url-test", "♻️ 自动选择": "url-test",
		"Auto HK": "url-test", "Auto SG": "url-test", "Auto KR": "url-test", "Smart": "smart",
	}
	for _, g := range p.Groups {
		if g.Type != want[g.Name] {
			t.Errorf("%s: %s, want %s", g.Name, g.Type, want[g.Name])
		}
		if g.Type == profile.GroupSmart && g.Pick != "" {
			t.Errorf("%s keeps pick: %+v", g.Name, g)
		}
		if g.Name == "Fast" && g.Pick != profile.PickSpeed || g.Name == "♻️ 自动选择" && (g.Tolerance != 50 || g.Interval != "300s") {
			t.Errorf("user group changed: %+v", g)
		}
	}
	if p.Groups[2].Country != "JP" || !p.Groups[1].IncludeAll {
		t.Fatalf("membership lost: %+v", p.Groups)
	}
	if migrateAutoGroups(p) {
		t.Fatal("migrated twice")
	}
	// The migrated groups still count as automatic, so app routes read
	// "auto" and the country.
	isNode := func(string) bool { return false }
	if r := routeOf(p, "Auto", isNode); r != "auto" {
		t.Fatalf("route %q", r)
	}
	if r := routeOf(p, "Auto JP", isNode); r != "JP" {
		t.Fatalf("route %q", r)
	}
	if name, added := ensureAutoGroup(p, "JP"); name != "Auto JP" || added != "" {
		t.Fatalf("ensure JP: %q %q", name, added)
	}
}

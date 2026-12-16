package daemon

import (
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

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

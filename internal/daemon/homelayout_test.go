package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// The home page layout is a preference of this computer in state.json:
// absent (the UI's default) until changed, checked loosely (the UI owns
// the card ids), kept across restarts, and forgotten on reset.
func TestHomeLayoutSetting(t *testing.T) {
	home := t.TempDir()
	open := func() *Service {
		s, err := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if l := s.Settings().HomeLayout; l != nil {
		t.Fatalf("default: %+v", l)
	}
	layout := &api.HomeLayout{Cards: []api.HomeCard{{ID: "connection", Size: "full"}, {ID: "fastest"}, {ID: "card-from-a-newer-ui", Size: "third"}}}

	// Dry run: would change, saves nothing.
	ch, err := s.PatchSettings(api.SettingsPatch{HomeLayout: layout, DryRun: true})
	if err != nil || !ch.Changed || ch.Applied {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	if s.Settings().HomeLayout != nil {
		t.Fatal("dry run saved")
	}
	ch, err = s.PatchSettings(api.SettingsPatch{HomeLayout: layout})
	if err != nil || !ch.Changed || !ch.Applied || ch.SummaryCode != api.SumSettingsSaved {
		t.Fatalf("set: %+v %v", ch, err)
	}
	got := s.Settings().HomeLayout
	if got == nil || got.Version != api.HomeLayoutVersion || len(got.Cards) != 3 || got.Cards[2].ID != "card-from-a-newer-ui" {
		t.Fatalf("get: %+v", got)
	}
	// GET hands out a copy.
	got.Cards[0].ID = "changed"
	if s.Settings().HomeLayout.Cards[0].ID != "connection" {
		t.Fatal("GET shares the state's layout")
	}
	// The same again: unchanged. Other settings leave it alone.
	if ch, err := s.PatchSettings(api.SettingsPatch{HomeLayout: layout}); err != nil || ch.Changed {
		t.Fatalf("again: %+v %v", ch, err)
	}
	sage := "sage"
	if _, err := s.PatchSettings(api.SettingsPatch{Accent: &sage}); err != nil || s.Settings().HomeLayout == nil {
		t.Fatalf("accent patch dropped the layout: %v", err)
	}
	// An old client's PUT without the field keeps it.
	put := s.Settings()
	put.HomeLayout = nil
	if _, err := s.SetSettings(put); err != nil || s.Settings().HomeLayout == nil {
		t.Fatalf("PUT without the layout: %v", err)
	}
	// Kept in state.json, not the profile; survives a restart.
	b, _ := os.ReadFile(filepath.Join(home, "state.json"))
	if !strings.Contains(string(b), `"home_layout"`) {
		t.Fatalf("state.json: %s", b)
	}
	if p, _ := os.ReadFile(filepath.Join(home, "profile.yaml")); strings.Contains(string(p), "home") {
		t.Fatalf("layout in the profile:\n%s", p)
	}
	s = open()
	if l := s.Settings().HomeLayout; l == nil || len(l.Cards) != 3 {
		t.Fatalf("after restart: %+v", l)
	}
	// An empty layout (every card removed) is a choice too.
	if _, err := s.PatchSettings(api.SettingsPatch{HomeLayout: &api.HomeLayout{Cards: []api.HomeCard{}}}); err != nil {
		t.Fatal(err)
	}
	if l := s.Settings().HomeLayout; l == nil || len(l.Cards) != 0 {
		t.Fatalf("empty: %+v", l)
	}

	// Refused: odd ids, twice the same card, unknown sizes, too many
	// cards, layout and reset together.
	many := &api.HomeLayout{}
	for i := 0; i <= api.MaxHomeCards; i++ {
		many.Cards = append(many.Cards, api.HomeCard{ID: fmt.Sprintf("c%d", i)})
	}
	for name, p := range map[string]api.SettingsPatch{
		"id":       {HomeLayout: &api.HomeLayout{Cards: []api.HomeCard{{ID: "Bad ID"}}}},
		"empty id": {HomeLayout: &api.HomeLayout{Cards: []api.HomeCard{{ID: ""}}}},
		"twice":    {HomeLayout: &api.HomeLayout{Cards: []api.HomeCard{{ID: "fastest"}, {ID: "fastest"}}}},
		"size":     {HomeLayout: &api.HomeLayout{Cards: []api.HomeCard{{ID: "fastest", Size: "huge"}}}},
		"version":  {HomeLayout: &api.HomeLayout{Version: -1, Cards: []api.HomeCard{}}},
		"no cards": {HomeLayout: &api.HomeLayout{}},
		"many":     {HomeLayout: many},
		"both":     {HomeLayout: layout, HomeLayoutReset: true},
	} {
		_, err := s.PatchSettings(p)
		var e *api.Error
		if !errors.As(err, &e) || e.Code != api.CodeBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A request refused for another setting keeps the layout too.
	mtu := 50
	if _, err := s.PatchSettings(api.SettingsPatch{HomeLayout: layout, TUNMTU: &mtu}); err == nil {
		t.Fatal("tun_mtu 50 accepted")
	}
	if l := s.Settings().HomeLayout; l == nil || len(l.Cards) != 0 {
		t.Fatalf("a refused patch changed the layout: %+v", l)
	}

	// Reset forgets it; resetting again is unchanged.
	if ch, err := s.PatchSettings(api.SettingsPatch{HomeLayoutReset: true}); err != nil || !ch.Changed {
		t.Fatalf("reset: %+v %v", ch, err)
	}
	if s.Settings().HomeLayout != nil {
		t.Fatal("reset kept the layout")
	}
	if ch, err := s.PatchSettings(api.SettingsPatch{HomeLayoutReset: true}); err != nil || ch.Changed {
		t.Fatalf("reset again: %+v %v", ch, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, "state.json")); strings.Contains(string(b), "home_layout") {
		t.Fatalf("reset left it in state.json: %s", b)
	}
}

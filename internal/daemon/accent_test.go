package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// The UI's accent colour is a preference of this computer in state.json:
// mist until chosen, kept across restarts, checked, and shared through the
// status so every window picks it up.
func TestAccentSetting(t *testing.T) {
	home := t.TempDir()
	open := func() *Service {
		s, err := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if set, st := s.Settings(), s.Status(); set.Accent != "mist" || set.AccentChosen || st.Accent != "mist" || st.AccentChosen {
		t.Fatalf("default: settings %q %v, status %q %v", set.Accent, set.AccentChosen, st.Accent, st.AccentChosen)
	}
	// An old client's PUT echoes what GET gave it: not a choice.
	if _, err := s.SetSettings(s.Settings()); err != nil {
		t.Fatal(err)
	}
	if s.Settings().AccentChosen {
		t.Fatal("PUT of the default chose it")
	}
	// Unknown colours are refused with the choices.
	for _, bad := range []string{"", "pink", "Mist"} {
		_, err := s.PatchSettings(api.SettingsPatch{Accent: &bad})
		var e *api.Error
		if !errors.As(err, &e) || e.Code != api.CodeBadRequest || !strings.Contains(e.Suggestion, "mist, sage, mint, clay, mono") {
			t.Fatalf("accent %q: %v", bad, err)
		}
	}
	if _, err := s.SetSettings(api.Settings{Listen: s.Settings().Listen, Accent: "pink"}); err == nil {
		t.Fatal("PUT took an unknown accent")
	}
	// Dry run says it would change and saves nothing.
	sage := "sage"
	ch, err := s.PatchSettings(api.SettingsPatch{Accent: &sage, DryRun: true})
	if err != nil || !ch.Changed || ch.Applied || ch.SummaryCode != api.SumSettingsSaved {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	if s.Settings().AccentChosen {
		t.Fatal("dry run saved")
	}
	if _, err := os.Stat(filepath.Join(home, "state.json")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(home, "state.json")); strings.Contains(string(b), "accent") {
			t.Fatalf("dry run wrote state: %s", b)
		}
	}
	ch, err = s.PatchSettings(api.SettingsPatch{Accent: &sage})
	if err != nil || !ch.Changed || !ch.Applied {
		t.Fatalf("set: %+v %v", ch, err)
	}
	if st := s.Status(); st.Accent != "sage" || !st.AccentChosen {
		t.Fatalf("status: %q %v", st.Accent, st.AccentChosen)
	}
	// The same again: unchanged.
	if ch, err := s.PatchSettings(api.SettingsPatch{Accent: &sage}); err != nil || ch.Changed {
		t.Fatalf("again: %+v %v", ch, err)
	}
	// Kept in state.json (0600, like the rest of the state), not the profile.
	path := filepath.Join(home, "state.json")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("state.json mode %v", fi.Mode().Perm())
	}
	var raw map[string]any
	b, _ := os.ReadFile(path)
	if err := json.Unmarshal(b, &raw); err != nil || raw["accent"] != "sage" {
		t.Fatalf("state.json: %s", b)
	}
	if p, _ := os.ReadFile(filepath.Join(home, "profile.yaml")); strings.Contains(string(p), "accent") {
		t.Fatalf("accent in the profile:\n%s", p)
	}
	// Survives a restart; choosing mist is a choice too.
	s2 := open()
	if set := s2.Settings(); set.Accent != "sage" || !set.AccentChosen {
		t.Fatalf("after restart: %q %v", set.Accent, set.AccentChosen)
	}
	mist := "mist"
	if _, err := s2.PatchSettings(api.SettingsPatch{Accent: &mist}); err != nil {
		t.Fatal(err)
	}
	if set := open().Settings(); set.Accent != "mist" || !set.AccentChosen {
		t.Fatalf("mist: %q %v", set.Accent, set.AccentChosen)
	}
	// A PUT with another colour chooses it.
	cur := s2.Settings()
	cur.Accent = "clay"
	if _, err := s2.SetSettings(cur); err != nil || s2.Status().Accent != "clay" {
		t.Fatalf("PUT: %v %q", err, s2.Status().Accent)
	}
}

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestGlobalHotkeysAreLocalAndSurviveRestart(t *testing.T) {
	s := newGroupService(t)
	profilePath := filepath.Join(s.home, "profile.yaml")
	before, _ := os.ReadFile(profilePath)
	bindings := map[string]string{"window": "Super+Shift+L"}
	if err := s.SaveGlobalHotkeys(bindings); err != nil {
		t.Fatal(err)
	}
	bindings["window"] = "Ctrl+K"
	if s.GlobalHotkeys()["window"] != "Super+Shift+L" {
		t.Fatal("input map was not copied")
	}
	copy := s.GlobalHotkeys()
	delete(copy, "window")
	if s.GlobalHotkeys()["window"] == "" {
		t.Fatal("returned map was not copied")
	}
	b, _ := os.ReadFile(s.statePath())
	var st state
	if err := json.Unmarshal(b, &st); err != nil || st.GlobalHotkeys["window"] != "Super+Shift+L" {
		t.Fatal("preference did not persist", err)
	}
	s2, err := New(Config{Home: s.home, Core: fakeCore{on: new(bool)}, SystemProxy: nopProxy{}})
	if err != nil || s2.GlobalHotkeys()["window"] != "Super+Shift+L" {
		t.Fatal("preference did not survive restart", err)
	}
	after, _ := os.ReadFile(profilePath)
	if string(before) != string(after) {
		t.Fatal("shortcut preference changed the profile")
	}
	if err := s.SaveGlobalHotkeys(nil); err != nil || len(s.GlobalHotkeys()) != 0 {
		t.Fatal("could not clear preferences", err)
	}
}

func TestGlobalHotkeysSaveFailureKeepsPreviousPreference(t *testing.T) {
	s := newGroupService(t)
	s.st.GlobalHotkeys = map[string]string{"window": "Ctrl+L"}
	if err := os.Mkdir(s.statePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveGlobalHotkeys(map[string]string{"window": "Ctrl+K"}); err == nil {
		t.Fatal("ignored state write failure")
	}
	if s.GlobalHotkeys()["window"] != "Ctrl+L" {
		t.Fatal("save failure changed the preference")
	}
}

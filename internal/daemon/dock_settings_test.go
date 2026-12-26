package daemon

import (
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// "Hide the Dock icon when the window is closed": macOS app only, off by
// default, kept in state.json (read before the app starts), and the app
// hears of a change.
func TestHideDockIconSetting(t *testing.T) {
	old := dockOS
	t.Cleanup(func() { dockOS = old })
	dockOS = true
	home := t.TempDir()
	open := func(exe string) *Service {
		s, err := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}, AppExe: exe})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open("/Applications/Linker.app/Contents/MacOS/Linker")
	if v := s.Settings().HideDockIcon; v == nil || *v {
		t.Fatalf("default: %v", v)
	}
	heard := make(chan bool, 4)
	s.SetDockHook(func(hide bool) { heard <- hide })
	on, off := true, false
	if _, err := s.PatchSettings(api.SettingsPatch{HideDockIcon: &on, DryRun: true}); err != nil || s.HideDockIcon() {
		t.Fatalf("dry run: %v, %v", err, s.HideDockIcon())
	}
	if _, err := s.PatchSettings(api.SettingsPatch{HideDockIcon: &on}); err != nil || !s.HideDockIcon() {
		t.Fatalf("on: %v, %v", err, s.HideDockIcon())
	}
	wait := func(want bool) {
		t.Helper()
		select {
		case got := <-heard:
			if got != want {
				t.Fatalf("hook got %v, want %v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the app did not hear of the change")
		}
	}
	wait(true)
	// The same value again is no change for the app.
	if _, err := s.PatchSettings(api.SettingsPatch{HideDockIcon: &on}); err != nil {
		t.Fatal(err)
	}
	if silent, hide := AppStartState(home); !silent || !hide {
		t.Fatalf("start state: silent %v, hide %v", silent, hide)
	}
	if _, err := s.PatchSettings(api.SettingsPatch{HideDockIcon: &off}); err != nil || s.HideDockIcon() {
		t.Fatalf("off: %v, %v", err, s.HideDockIcon())
	}
	wait(false)
	select {
	case v := <-heard:
		t.Fatalf("an unchanged value reached the app: %v", v)
	default:
	}
	// Outside the app, or on another system: left out and refused.
	if v := open("").Settings().HideDockIcon; v != nil {
		t.Fatalf("outside the app: %v", *v)
	}
	if _, err := open("").PatchSettings(api.SettingsPatch{HideDockIcon: &on}); err == nil {
		t.Fatal("outside the app: accepted")
	}
	dockOS = false
	s2 := open("/usr/lib/linker/linker-app")
	if v := s2.Settings().HideDockIcon; v != nil {
		t.Fatalf("not macOS: %v", *v)
	}
	if _, err := s2.PatchSettings(api.SettingsPatch{HideDockIcon: &on}); err == nil {
		t.Fatal("not macOS: accepted")
	}
	if _, hide := AppStartState(home); hide {
		t.Fatal("not macOS: start without the icon")
	}
}

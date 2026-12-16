package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// The app's window settings: start silently at login (default on) and
// lightweight window (default off). They live in the daemon's state, and
// the login entry carries the silent start.
func TestWindowSettings(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads the XDG autostart entry")
	}
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("APPIMAGE", "")
	entry := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "autostart", "dev.linker.app.desktop")
	open := func() *Service {
		s, err := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}, AppExe: "/usr/lib/linker/linker-app"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	set := s.Settings()
	if set.LaunchSilently == nil || !*set.LaunchSilently || set.LightweightWindow == nil || *set.LightweightWindow {
		t.Fatalf("defaults: silently %v, lightweight %v", set.LaunchSilently, set.LightweightWindow)
	}
	on, off := true, false
	// Turning launch at login on writes the entry with --hidden.
	if _, err := s.PatchSettings(api.SettingsPatch{LaunchAtLogin: &on}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(entry); !strings.Contains(string(b), "linker-app\" --hidden\n") {
		t.Fatalf("entry:\n%s", b)
	}
	// Launch silently off rewrites it; lightweight on is remembered.
	if _, err := s.PatchSettings(api.SettingsPatch{LaunchSilently: &off, LightweightWindow: &on}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(entry); strings.Contains(string(b), "--hidden") {
		t.Fatalf("entry still silent:\n%s", b)
	}
	s2 := open()
	if s2.LaunchSilently() || !s2.LightweightWindow() {
		t.Fatalf("not kept: silently %v, lightweight %v", s2.LaunchSilently(), s2.LightweightWindow())
	}
	// The app refreshes the entry when it starts: back to silent.
	s2.st.ShowAtLogin = false
	if err := s2.RefreshLoginItem(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(entry); !strings.Contains(string(b), "--hidden") {
		t.Fatalf("not refreshed:\n%s", b)
	}
	// Dry run changes nothing.
	if _, err := s2.PatchSettings(api.SettingsPatch{LightweightWindow: &off, DryRun: true}); err != nil || !s2.LightweightWindow() {
		t.Fatalf("dry run: %v, lightweight %v", err, s2.LightweightWindow())
	}
	// With launch at login off, refreshing writes no entry.
	if _, err := s2.PatchSettings(api.SettingsPatch{LaunchAtLogin: &off}); err != nil {
		t.Fatal(err)
	}
	if err := s2.RefreshLoginItem(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(entry); err == nil {
		t.Fatal("entry written with launch at login off")
	}
	// A login entry that cannot be written: the setting is still saved,
	// and the answer says what happened (a warning, not an error).
	if _, err := s2.PatchSettings(api.SettingsPatch{LaunchAtLogin: &on}); err != nil {
		t.Fatal(err)
	}
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", notDir) // its autostart folder cannot be read or made
	ch, err := s2.PatchSettings(api.SettingsPatch{LaunchSilently: &off})
	if err != nil || len(ch.Warnings) != 1 || !strings.Contains(ch.Warnings[0], "launch at login") || s2.LaunchSilently() {
		t.Fatalf("entry failure: %v, warnings %v, silently %v", err, ch.Warnings, s2.LaunchSilently())
	}
	// Outside the app: not shown, and refused.
	cli, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if c := cli.Settings(); c.LaunchSilently != nil || c.LightweightWindow != nil {
		t.Fatalf("outside the app: %v %v", c.LaunchSilently, c.LightweightWindow)
	}
	if _, err := cli.PatchSettings(api.SettingsPatch{LightweightWindow: &on}); err == nil {
		t.Fatal("lightweight window set outside the app")
	}
}

package daemon

import (
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// Kinds of linker:// link the person trusts are remembered by the app, can
// be revoked in Settings, and are not settable outside the app.
func TestQuickLinksTrusted(t *testing.T) {
	home := t.TempDir()
	open := func(app string) *Service {
		s, err := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}, AppExe: app})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	const app = "/Applications/Linker.app/Contents/MacOS/linker-app"
	s := open(app)
	if s.QuickLinkTrusted("mode") || len(*s.Settings().QuickLinksTrusted) != 0 {
		t.Fatal("trusted by default")
	}
	s.TrustQuickLink("select")
	s.TrustQuickLink("select")
	s.TrustQuickLink("mode")
	s.TrustQuickLink("open") // never asked about: not stored
	if got := *open(app).Settings().QuickLinksTrusted; !slices.Equal(got, []string{"mode", "select"}) {
		t.Fatalf("trusted = %v", got)
	}
	// Revoke one in Settings.
	only := []string{"select"}
	if _, err := s.PatchSettings(api.SettingsPatch{QuickLinksTrusted: &only}); err != nil {
		t.Fatal(err)
	}
	if s.QuickLinkTrusted("mode") || !s.QuickLinkTrusted("select") {
		t.Fatal("revoking did not stick")
	}
	// Settings can take trust back, never give it: only the person, in
	// the app's confirmation, does that.
	grant := []string{"select", "route"}
	if _, err := s.PatchSettings(api.SettingsPatch{QuickLinksTrusted: &grant}); err == nil || s.QuickLinkTrusted("route") {
		t.Fatalf("settings granted trust: %v", err)
	}
	none := []string{}
	if _, err := s.PatchSettings(api.SettingsPatch{QuickLinksTrusted: &none, DryRun: true}); err != nil || !s.QuickLinkTrusted("select") {
		t.Fatalf("revoke all, dry run: %v", err)
	}
	bad := []string{"shell"}
	if _, err := s.PatchSettings(api.SettingsPatch{QuickLinksTrusted: &bad}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	cli := open("")
	if cli.Settings().QuickLinksTrusted != nil {
		t.Fatal("quick_links_trusted outside the app")
	}
	if _, err := cli.PatchSettings(api.SettingsPatch{QuickLinksTrusted: &only}); err == nil {
		t.Fatal("set outside the app")
	}
}

package integration

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// TestUpdateRemindersThroughCLI: update reminders turn off from the CLI,
// and a dismissed release is kept by the daemon. Nothing here asks GitHub:
// reminders are off before any update call, and no check is forced.
func TestUpdateRemindersThroughCLI(t *testing.T) {
	h := newHarness(t)
	var s api.Settings
	h.ok(&s, "settings", "show")
	if s.UpdateReminders == nil || !*s.UpdateReminders {
		t.Fatalf("default: %+v", s.UpdateReminders)
	}
	code, out, _ := h.run("settings", "set", "--update-reminders=false", "--dry-run")
	if code != 10 {
		t.Fatalf("dry run: %d %s", code, out)
	}
	h.ok(&s, "settings", "show")
	if !*s.UpdateReminders {
		t.Fatal("a dry run turned reminders off")
	}
	h.ok(nil, "settings", "set", "--update-reminders=false")
	h.ok(&s, "settings", "show")
	if *s.UpdateReminders {
		t.Fatal("still on")
	}
	var u api.UpdateInfo
	h.ok(&u, "update", "check")
	if u.Reminders || !u.CheckedAt.IsZero() {
		t.Fatalf("check with reminders off: %+v", u)
	}
	h.ok(&u, "update", "dismiss", "--version", "v9.9.9")
	if u.Dismissed != "v9.9.9" {
		t.Fatalf("dismiss: %+v", u)
	}
	code, out, errs := h.run("update", "dismiss")
	if code == 0 || !strings.Contains(out+errs, "no release known yet") {
		t.Fatalf("dismiss with no release known: %d %s %s", code, out, errs)
	}
	var cleared api.UpdateInfo
	h.ok(&cleared, "update", "dismiss", "--version", "")
	if cleared.Dismissed != "" {
		t.Fatalf("cleared: %+v", cleared)
	}
}

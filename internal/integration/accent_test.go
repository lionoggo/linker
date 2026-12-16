package integration

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// The accent colour through the CLI (settings set --accent), MCP
// (set_settings accent) and the status every UI window polls.
func TestAccentCLIAndMCP(t *testing.T) {
	h := newHarness(t)
	var st api.Settings
	h.ok(&st, "settings", "show")
	if st.Accent != "mist" || st.AccentChosen {
		t.Fatalf("default: %q %v", st.Accent, st.AccentChosen)
	}
	var ch api.Change
	if code, out, _ := h.run("settings", "set", "--accent", "clay", "--dry-run"); code != cli.ExitDryRun || !strings.Contains(out, `"changed": true`) {
		t.Fatalf("dry run: exit %d %s", code, out)
	}
	h.ok(&st, "settings", "show")
	if st.AccentChosen {
		t.Fatal("dry run saved the accent")
	}
	h.ok(&ch, "settings", "set", "--accent", "clay")
	if !ch.Applied || ch.SummaryCode != api.SumSettingsSaved {
		t.Fatalf("set: %+v", ch)
	}
	var status api.Status
	h.ok(&status, "status")
	if status.Accent != "clay" || !status.AccentChosen {
		t.Fatalf("status: %q %v", status.Accent, status.AccentChosen)
	}
	// An unknown colour is a usage error listing the choices.
	code, _, errs := h.run("settings", "set", "--accent", "pink")
	if code != cli.ExitUsage || !strings.Contains(errs, "mist, sage, mint, clay, mono") {
		t.Fatalf("bad accent: exit %d %s", code, errs)
	}
	a := newAgent(t, h)
	a.must("set_settings", map[string]any{"accent": "mono"}, &ch)
	if !ch.Applied {
		t.Fatalf("mcp: %+v", ch)
	}
	a.must("get_settings", map[string]any{}, &st)
	if st.Accent != "mono" || !st.AccentChosen {
		t.Fatalf("mcp get: %q %v", st.Accent, st.AccentChosen)
	}
	e := a.call("set_settings", map[string]any{"accent": "pink"}, nil)
	if e == nil || e["error"] != api.CodeBadRequest || !strings.Contains(e["suggestion"].(string), "mist, sage, mint, clay, mono") {
		t.Fatalf("mcp bad accent: %v", e)
	}
}

package integration

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// The home page layout through the CLI (settings set --home-layout,
// --home-layout-reset) and MCP (set_settings home_layout).
func TestHomeLayoutCLIAndMCP(t *testing.T) {
	h := newHarness(t)
	var st api.Settings
	h.ok(&st, "settings", "show")
	if st.HomeLayout != nil {
		t.Fatalf("default: %+v", st.HomeLayout)
	}
	layout := `{"cards":[{"id":"connection","size":"full"},{"id":"fastest"}]}`
	if code, out, _ := h.run("settings", "set", "--home-layout", layout, "--dry-run"); code != cli.ExitDryRun || !strings.Contains(out, `"changed": true`) {
		t.Fatalf("dry run: exit %d %s", code, out)
	}
	var ch api.Change
	h.ok(&ch, "settings", "set", "--home-layout", layout)
	if !ch.Applied {
		t.Fatalf("set: %+v", ch)
	}
	h.ok(&st, "settings", "show")
	if st.HomeLayout == nil || len(st.HomeLayout.Cards) != 2 || st.HomeLayout.Cards[0] != (api.HomeCard{ID: "connection", Size: "full"}) {
		t.Fatalf("show: %+v", st.HomeLayout)
	}
	// Not JSON, or a bad size: usage errors.
	if code, _, errs := h.run("settings", "set", "--home-layout", "connection,fastest"); code != cli.ExitUsage || !strings.Contains(errs, "--home-layout") {
		t.Fatalf("not json: exit %d %s", code, errs)
	}
	if code, _, errs := h.run("settings", "set", "--home-layout", `{"cards":[{"id":"fastest","size":"huge"}]}`); code != cli.ExitUsage || !strings.Contains(errs, "third, twoThirds, full") {
		t.Fatalf("bad size: exit %d %s", code, errs)
	}
	h.ok(&ch, "settings", "set", "--home-layout-reset")
	st = api.Settings{}
	h.ok(&st, "settings", "show")
	if st.HomeLayout != nil {
		t.Fatalf("reset: %+v", st.HomeLayout)
	}

	a := newAgent(t, h)
	a.must("set_settings", map[string]any{"home_layout": map[string]any{"cards": []any{map[string]any{"id": "netcheck", "size": "third"}}}}, &ch)
	if !ch.Applied {
		t.Fatalf("mcp: %+v", ch)
	}
	a.must("get_settings", map[string]any{}, &st)
	if st.HomeLayout == nil || len(st.HomeLayout.Cards) != 1 || st.HomeLayout.Cards[0].ID != "netcheck" {
		t.Fatalf("mcp get: %+v", st.HomeLayout)
	}
	a.must("set_settings", map[string]any{"home_layout_reset": true}, &ch)
	st = api.Settings{}
	a.must("get_settings", map[string]any{}, &st)
	if st.HomeLayout != nil {
		t.Fatalf("mcp reset: %+v", st.HomeLayout)
	}
}

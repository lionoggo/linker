package integration

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

func TestRuleDraftsThroughCLIAndMCP(t *testing.T) {
	h := newHarness(t)
	var ch api.Change
	h.ok(&ch, "core", "start")
	var before api.RuleList
	h.ok(&before, "rule", "list")
	var pv api.RuleEditPreview
	h.ok(&pv, "rule", "preview", "--kind", "add", "--rule", "DOMAIN-SUFFIX,draft.test,DIRECT")
	if !pv.CanApply || pv.Index != len(before.Rules)-1 {
		t.Fatalf("new draft: %+v", pv)
	}
	var result api.RuleEditResult
	code, stdout, stderr := h.run("rule", "apply", "--preview-id", pv.PreviewID, "--dry-run")
	if code != cli.ExitDryRun || json.Unmarshal([]byte(stdout), &result) != nil {
		t.Fatalf("apply dry-run: exit %d, %s", code, stderr)
	}
	var list api.RuleList
	h.ok(&list, "rule", "list")
	if result.Saved || result.Live || !slices.EqualFunc(before.Rules, list.Rules, func(a, b api.RuleInfo) bool { return a.Line == b.Line }) {
		t.Fatal("preview or dry-run wrote configuration")
	}
	h.ok(&result, "rule", "apply", "--preview-id", pv.PreviewID)
	if !result.Saved || !result.Live || result.BackupID == "" || result.UndoBase == "" {
		t.Fatalf("apply: %+v", result)
	}
	a := newAgent(t, h)
	a.must("preview_rule_edit", map[string]any{"kind": "update", "index": pv.Index, "rule": "DOMAIN-SUFFIX,draft.test,REJECT"}, &pv)
	a.must("apply_rule_edit", map[string]any{"preview_id": pv.PreviewID}, &result)
	h.ok(&list, "rule", "list")
	if !result.Live || list.Rules[pv.Index].Line != "DOMAIN-SUFFIX,draft.test,REJECT" || list.Rules[0].Line != before.Rules[0].Line {
		t.Fatal("MCP edit failed to preserve the existing position")
	}
	var stale api.RuleEditPreview
	a.must("preview_rule_edit", map[string]any{"kind": "add", "rule": "DOMAIN,other.test,DIRECT"}, &stale)
	a.must("add_rule", map[string]any{"rule": "DOMAIN,legacy.test,DIRECT"}, &ch)
	h.ok(&list, "rule", "list")
	if list.Rules[len(list.Rules)-2].Value != "legacy.test" || list.Rules[0].Line != before.Rules[0].Line {
		t.Fatal("legacy add_rule did not append before MATCH")
	}
	if err := a.call("apply_rule_edit", map[string]any{"preview_id": stale.PreviewID}, nil); err == nil || err["error"] != "conflict" {
		t.Fatalf("stale MCP preview: %v", err)
	}
}

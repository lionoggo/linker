package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// Overrides through the CLI: preview, save, list (secrets masked), switch
// off, move and remove; the dry run exits 10 and saves nothing.
func TestOverridesThroughCLI(t *testing.T) {
	h := newHarness(t)
	file := filepath.Join(h.home, "o.yaml")
	if err := os.WriteFile(file, []byte(`name: Mine
scope: all
nodes:
  add: [{name: Extra, type: trojan, server: e.example.com, port: 443, password: CliOvPw-3z, tls: {enabled: true}}]
rules:
  prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := h.run("override", "set", "--file", file, "--dry-run")
	if code != 10 || !strings.Contains(out, `"Extra"`) || strings.Contains(out, "CliOvPw-3z") {
		t.Fatalf("dry run: exit %d\n%s", code, out)
	}
	var l api.OverrideList
	h.ok(&l, "override", "list")
	if len(l.Overrides) != 0 {
		t.Fatalf("the dry run saved: %+v", l)
	}
	var ch api.OverrideChange
	h.ok(&ch, "override", "set", "--file", file)
	if strings.Join(ch.Diff.Nodes.Added, ",") != "Extra" || len(ch.Diff.Rules.Added) != 1 {
		t.Fatalf("set: %+v", ch.Diff)
	}
	h.ok(nil, "override", "set", "--name", "Second", "--rule-append", "DOMAIN-SUFFIX,late.example,DIRECT")
	code, out, _ = h.run("override", "list")
	if code != 0 || strings.Contains(out, "CliOvPw-3z") || !strings.Contains(out, `"Second"`) {
		t.Fatalf("list: exit %d\n%s", code, out)
	}
	h.ok(nil, "override", "disable", "--name", "Mine")
	h.ok(nil, "override", "move", "--name", "Second", "--to", "0")
	h.ok(&l, "override", "list")
	if l.Overrides[0].Name != "Second" || l.Overrides[1].On() {
		t.Fatalf("after disable and move: %+v", l.Overrides)
	}
	h.ok(nil, "override", "remove", "--name", "Mine")
	if code, _, _ := h.run("override", "remove", "--name", "Mine"); code != 3 {
		t.Fatalf("removing a missing override: exit %d", code)
	}
	// A misspelt key is an error, not an empty override.
	bad := filepath.Join(h.home, "bad.yaml")
	if err := os.WriteFile(bad, []byte("name: Typo\nrule:\n  prepend: [\"DOMAIN,x.example,DIRECT\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := h.run("override", "set", "--file", bad, "--dry-run"); code != 2 || !strings.Contains(out+errOut, "rule") {
		t.Fatalf("unknown key: exit %d\n%s%s", code, out, errOut)
	}
}

func TestImportCVRThroughCLI(t *testing.T) {
	h := newHarness(t)
	file := filepath.Join(h.home, "My Rules.yaml")
	if err := os.WriteFile(file, []byte("prepend:\n  - DOMAIN-SUFFIX,cvr.example,DIRECT\n  - MATCH,DIRECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := h.run("override", "import-cvr", "--file", file, "--dry-run")
	if code != 10 || !strings.Contains(out, "cvr.example") || !strings.Contains(out, "MATCH") {
		t.Fatalf("dry run: exit %d\n%s", code, out)
	}
	var r api.OverrideCVRResult
	h.ok(&r, "override", "import-cvr", "--file", file)
	if r.Override.Name != "My Rules" || len(r.Diff.Rules.Added) != 1 || len(r.Skipped) != 1 {
		t.Fatalf("import: %+v", r)
	}
	if code, _, _ := h.run("override", "import-cvr", "--file", file, "--kind", "merge"); code != 2 {
		t.Fatalf("wrong kind: exit %d", code)
	}
}

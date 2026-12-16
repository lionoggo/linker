package singbox

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/helper"
)

// TestHelperOwnLookupRule: the Helper's own-lookup DNS rule (its own process
// takes the direct resolver, for the tailnet endpoint's relay dials) passes
// the Helper's policy and the core's check, and comes before every other
// DNS rule.
func TestHelperOwnLookupRule(t *testing.T) {
	home := t.TempDir()
	none := ""
	b := compileProfile(t, `
mode: rule
listen: 127.0.0.1:17890
tun: true
dns:
  direct: ["udp://127.0.0.11"]
tailscale:
  control_url: https://hs.example.com
  hostname: linker
rules: ["MATCH,DIRECT"]
`, compile.Options{Platform: compile.PlatformDarwin, TUNDNS: "127.0.0.1:53", Tailnet: compile.TailnetOptions{
		StateDir: filepath.Join(home, "state"), TaildropDir: filepath.Join(home, "taildrop"), ExitNode: &none}})
	filtered, err := helper.Sanitize(b, home, t.TempDir())
	if err != nil {
		t.Fatal("compiler output rejected by Helper policy:", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(filtered, &cfg); err != nil {
		t.Fatal(err)
	}
	dns, _ := cfg["dns"].(map[string]any)
	rules, _ := dns["rules"].([]any)
	if len(rules) == 0 {
		t.Fatalf("no DNS rules: %s", filtered)
	}
	first, _ := rules[0].(map[string]any)
	if first["server"] != compile.TagDNSDirect {
		t.Fatalf("first DNS rule is not the Helper's own lookups: %v", rules[0])
	}
	if paths, _ := first["process_path"].([]any); len(paths) == 0 {
		t.Fatalf("first DNS rule has no process_path: %v", rules[0])
	}
	if err := New().Check(filtered); err != nil {
		t.Fatal("Helper-filtered compiler output rejected by core:", err)
	}
}

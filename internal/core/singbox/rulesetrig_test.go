package singbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sagernet/sing-box/adapter"

	"github.com/chenhg5/linker/internal/ruleset"
)

// ruleSetRig is a running core that rejects what its local rule sets match.
// Each file lies in a folder of its own, as the Linker Helper keeps them.
type ruleSetRig struct {
	c     *Core
	cfg   []byte
	paths []string
	stage string
}

// startRuleSets starts a core with the rule sets set-0 ... set-<n-1>, each
// matching old.test; edit changes the config first.
func startRuleSets(t *testing.T, n int, edit func(cfg map[string]any)) *ruleSetRig {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &ruleSetRig{c: New(), stage: filepath.Join(root, "stage")}
	if err := os.Mkdir(r.stage, 0o700); err != nil {
		t.Fatal(err)
	}
	var sets, rules []any
	for i := range n {
		p := filepath.Join(root, fmt.Sprint(i), fmt.Sprintf("%d.srs", i))
		if err := os.Mkdir(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, domainSet(t, "old.test"), 0o600); err != nil {
			t.Fatal(err)
		}
		tag := fmt.Sprintf("set-%d", i)
		r.paths = append(r.paths, p)
		sets = append(sets, map[string]any{"type": "local", "tag": tag, "format": "binary", "path": p})
		rules = append(rules, map[string]any{"rule_set": tag, "action": "reject"})
	}
	cfg := map[string]any{
		"log":       map[string]any{"level": "error"},
		"inbounds":  []any{map[string]any{"type": "mixed", "listen": "127.0.0.1", "listen_port": freePort(t)}},
		"outbounds": []any{map[string]any{"type": "direct", "tag": "direct"}},
		"route":     map[string]any{"rule_set": sets, "rules": rules, "final": "direct"},
	}
	if edit != nil {
		edit(cfg)
	}
	if r.cfg, err = json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.c.Start(r.cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.c.Stop() })
	return r
}

// matches reports whether the running rule set i matches domain.
func (r *ruleSetRig) matches(t *testing.T, i int, domain string) bool {
	t.Helper()
	b, err := r.c.running()
	if err != nil {
		t.Fatal(err)
	}
	rs, ok := b.Router().RuleSet(fmt.Sprintf("set-%d", i))
	if !ok {
		t.Fatalf("no rule set %d", i)
	}
	return rs.Match(&adapter.InboundContext{Domain: domain})
}

// binarySet is a compiled rule set.
func binarySet(t testing.TB, rules ...ruleset.SetRule) []byte {
	t.Helper()
	b, err := ruleset.CompileBinary(ruleset.Set{Rules: rules})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func domainSet(t testing.TB, domains ...string) []byte {
	t.Helper()
	return binarySet(t, ruleset.SetRule{Domain: domains})
}

package integration

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Editing policy groups one at a time (#295): `group config` gives a
// group as the profile writes it; renaming one moves what names it (other
// groups, rules, chains) and its saved choice in the same change; a dry
// run changes nothing; a taken name or a node's name is refused; removing
// a group still in use is refused, naming what uses it.
func TestGroupRename(t *testing.T) {
	h := newHarness(t)
	link := func(port, name string) string {
		return "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:made-up")) + "@127.0.0.1:" + port + "#" + name
	}
	h.ok(nil, "node", "import", "--text", link("9", "hk")+"\n"+link("10", "jp")+"\n"+link("11", "solo"))
	h.ok(nil, "group", "set", "--name", "Pick", "--type", "select", "--proxies", "hk,jp")
	h.ok(nil, "group", "set", "--name", "Proxy", "--type", "select", "--proxies", "Pick,DIRECT")
	h.ok(nil, "rule", "add", "--rule", "DOMAIN-SUFFIX,pick.test,Pick")
	h.ok(nil, "node", "via", "--name", "solo", "--via", "Pick")
	h.ok(nil, "group", "select", "--group", "Pick", "--member", "jp")
	// An override that names the group: a rule, a members change and a
	// chain. A rename must carry them along, and Delete name them.
	ovr := `name: Group refs
scope: all
rules:
  prepend: ["DOMAIN-SUFFIX,ovr.test,Pick"]
groups:
  members:
    Pick: {append: [DIRECT]}
nodes:
  patch:
    - {match: "^solo$", via: Pick}
`
	if code, out, errs := h.runIn(ovr, "override", "set", "--file", "-"); code != 0 {
		t.Fatalf("override set: %d %s %s", code, out, errs)
	}

	var cfg api.GroupConfigList
	h.ok(&cfg, "group", "config")
	var pick bool
	for _, g := range cfg.Groups {
		if g.Name == "Pick" && strings.Join(g.Proxies, ",") == "hk,jp" && g.Type == "select" {
			pick = true
		}
	}
	if !pick {
		t.Fatalf("group config lacks Pick as written: %+v", cfg)
	}

	var dry api.Change
	code, out, errs := h.run("group", "rename", "--name", "Pick", "--to", "Main", "--dry-run")
	if err := json.Unmarshal([]byte(out), &dry); code != 10 || err != nil || !dry.DryRun || dry.SummaryCode != api.SumGroupRenamed {
		t.Fatalf("dry run: exit %d %v\n%s %s", code, err, out, errs)
	}
	kinds := map[string]bool{}
	for _, c := range dry.Changes {
		kinds[c.Action+" "+c.Kind+":"+c.Name] = true
	}
	for _, want := range []string{"update group:Proxy", "add rule:DOMAIN-SUFFIX,pick.test,Main", "update via:solo", "update override:Group refs"} {
		if !kinds[want] {
			t.Errorf("dry run does not list %q: %+v", want, dry.Changes)
		}
	}
	h.ok(&cfg, "group", "config")
	if !strings.Contains(groupNames(cfg), ",Pick,") {
		t.Fatalf("a dry run renamed it: %+v", cfg.Groups)
	}

	for to, want := range map[string]string{"Proxy": "already named", "hk": "is a node"} {
		if code, out, errs := h.run("group", "rename", "--name", "Pick", "--to", to); code == 0 || !strings.Contains(out+errs, want) {
			t.Fatalf("rename to %s: %d %s %s", to, code, out, errs)
		}
	}

	var ch api.Change
	h.ok(&ch, "group", "rename", "--name", "Pick", "--to", "Main")
	if ch.SummaryArgs["name"] != "Pick" || ch.SummaryArgs["to"] != "Main" {
		t.Fatalf("rename: %+v", ch)
	}
	b, err := os.ReadFile(filepath.Join(h.home, "profile.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	y := string(b)
	for _, want := range []string{"name: Main", "DOMAIN-SUFFIX,pick.test,Main", "solo: Main", "- Main", "DOMAIN-SUFFIX,ovr.test,Main", "Main:", "via: Main"} {
		if !strings.Contains(y, want) {
			t.Errorf("profile lacks %q:\n%s", want, y)
		}
	}
	if strings.Contains(y, "Pick") {
		t.Errorf("profile still names Pick:\n%s", y)
	}
	var groups []core.GroupState
	h.ok(&groups, "group", "list")
	for _, g := range groups {
		if g.Name == "Main" && g.Selected != "jp" {
			t.Errorf("Main lost its choice: %+v", g)
		}
	}

	// Still used by Proxy, the rule and the chain: refused, naming them.
	code, out, errs = h.run("group", "remove", "--name", "Main", "--dry-run")
	if code == 0 || code == 10 {
		t.Fatalf("removing a group in use: exit %d %s", code, out)
	}
	for _, want := range []string{"group Proxy", "rule DOMAIN-SUFFIX,pick.test,Main", "solo goes via it",
		"override Group refs: rule DOMAIN-SUFFIX,ovr.test,Main", "override Group refs: changes its members", `override Group refs: nodes matching \"^solo$\" go via it`} {
		if !strings.Contains(out+errs, want) {
			t.Errorf("refusal does not name %q: %s %s", want, out, errs)
		}
	}
}

func groupNames(cfg api.GroupConfigList) string {
	var names []string
	for _, g := range cfg.Groups {
		names = append(names, g.Name)
	}
	return "," + strings.Join(names, ",") + ","
}

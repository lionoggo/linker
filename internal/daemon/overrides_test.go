package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/route"
)

// Override rules are the person's own: temporary rules (and modules) go
// before them, device rules first of all.
func TestOverrideRulesAfterLayers(t *testing.T) {
	s, _, _ := newTempService(t)
	s.mu.Lock()
	cp := s.prof.Clone()
	s.mu.Unlock()
	y, _ := cp.Marshal()
	y = append(y, []byte(`overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"], append: ["DOMAIN-SUFFIX,last.example,DIRECT"]}}
`)...)
	p := s.GetProfile(true)
	if _, err := s.PutProfile(api.Profile{YAML: string(y), Revision: p.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "chatgpt.com", Via: "node:us", Temporary: api.Temporary{For: "2h"}}); err != nil {
		t.Fatal(err)
	}
	r := builtRules(t, s)
	at := func(sub string) int {
		for i, l := range r {
			if strings.Contains(l, sub) {
				return i
			}
		}
		t.Fatalf("no rule with %q in %q", sub, r)
		return -1
	}
	if !(at("SRC-IP-CIDR") < at("chatgpt.com") && at("chatgpt.com") < at("mine.example") && at("mine.example") < at("last.example") && at("last.example") == len(r)-2) {
		t.Fatalf("rule order %q", r)
	}
	// The saved profile keeps the override as written.
	if strings.Count(s.GetProfile(true).YAML, "mine.example") != 1 {
		t.Fatalf("profile:\n%s", s.GetProfile(true).YAML)
	}
}

// A node an override adds carries secrets like any node: hidden in the
// profile shown without secrets, kept when that is saved back.
func TestOverrideAddedNodeSecrets(t *testing.T) {
	const pw, uuid = "OverridePw-5t1", "7c1e2d3f-4a5b-4c6d-8e7f-9a0b1c2d3e4f"
	home := t.TempDir()
	prof := `proxies: []
subscriptions:
  - {name: air, url: "https://sub.example.com/s?token=Tok-` + pw + `"}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules: ["MATCH,Proxy"]
overrides:
  - name: Extra
    scope: subscription:air
    nodes:
      add:
        - {name: Backup, type: trojan, server: b.example.com, port: 443, password: ` + pw + `}
        - uri: "vless://` + uuid + `@v.example.com:443?security=tls#Backup VL"
`
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	off := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &off}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	full := s.GetProfile(true)
	masked := s.GetProfile(false)
	if strings.Contains(masked.YAML, pw) || strings.Contains(masked.YAML, uuid) {
		t.Fatalf("secret shown:\n%s", masked.YAML)
	}
	if !strings.Contains(masked.YAML, "vless://***@v.example.com:443") {
		t.Fatalf("masked link:\n%s", masked.YAML)
	}
	if _, err := s.PutProfile(api.Profile{YAML: masked.YAML, Revision: masked.Revision}); err != nil {
		t.Fatal(err)
	}
	if got := s.GetProfile(true).YAML; got != full.YAML {
		t.Fatalf("round trip changed the profile:\n%s\nwant\n%s", got, full.YAML)
	}
	// A placeholder in a node the override did not have is refused.
	bad := strings.Replace(masked.YAML, "name: Backup,", "name: Renamed,", 1)
	if bad == masked.YAML {
		bad = strings.Replace(masked.YAML, "name: Backup\n", "name: Renamed\n", 1)
	}
	if _, err := s.PutProfile(api.Profile{YAML: bad, Revision: s.GetProfile(false).Revision}); err == nil {
		t.Fatalf("a placeholder without an original was saved:\n%s", bad)
	}
}

// putOverrides saves the temp service's profile with these overrides.
func putOverrides(t *testing.T, s *Service, overrides string) error {
	t.Helper()
	cur := s.GetProfile(true)
	_, err := s.PutProfile(api.Profile{YAML: cur.YAML + overrides, Revision: cur.Revision})
	return err
}

// route explain reports rule indexes into the person's own rules, and an
// override's rule as layer override:<name>, also with a temporary rule laid
// in between.
func TestOverrideExplainIndexes(t *testing.T) {
	s, _, _ := newTempService(t)
	// tempProfile rules: 0 device, 1 example.org DIRECT, 2 MATCH.
	if err := putOverrides(t, s, `overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"], append: ["DOMAIN-SUFFIX,last.example,DIRECT"]}}
`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "chatgpt.com", Via: "node:us", Temporary: api.Temporary{For: "2h"}}); err != nil {
		t.Fatal(err)
	}
	explain := func(host string) *route.Explanation {
		t.Helper()
		ex, err := s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: host}})
		if err != nil {
			t.Fatal(err)
		}
		return ex
	}
	if ex := explain("www.mine.example"); ex.Layer != "override:Mine" || ex.RuleIndex != nil {
		t.Fatalf("override prepend: layer %q index %v", ex.Layer, ex.RuleIndex)
	}
	if ex := explain("a.last.example"); ex.Layer != "override:Mine" || ex.RuleIndex != nil {
		t.Fatalf("override append: layer %q index %v", ex.Layer, ex.RuleIndex)
	}
	if ex := explain("example.org"); ex.Layer != "" || ex.RuleIndex == nil || *ex.RuleIndex != 1 {
		t.Fatalf("person's rule: layer %q index %v", ex.Layer, ex.RuleIndex)
	}
	if ex := explain("unmatched.example"); ex.Layer != "" || ex.RuleIndex == nil || *ex.RuleIndex != 2 {
		t.Fatalf("MATCH: layer %q index %v", ex.Layer, ex.RuleIndex)
	}
}

// Group and rule checks of overrides apply when saving, although the
// daemon resolves a copy with them already applied.
func TestOverrideRouteErrorsRefusedOnSave(t *testing.T) {
	s, _, _ := newTempService(t)
	cases := map[string]string{
		"select first": `overrides: [{name: A, scope: all, groups: {prepend: [{name: G, type: select, proxies: [DIRECT]}]}}]`,
		"main deleted": `overrides: [{name: A, scope: all, groups: {delete: [Proxy]}}]`,
		"clash":        `overrides: [{name: A, scope: all, groups: {append: [{name: Proxy, type: url-test, proxies: [hk]}]}}]`,
		"bad rule":     `overrides: [{name: A, scope: all, rules: {prepend: ["DOMAIN,x.example"]}}]`,
	}
	for name, y := range cases {
		if err := putOverrides(t, s, y+"\n"); err == nil || !strings.Contains(err.Error(), `override "A"`) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOverrideWarningsInProfileCheck(t *testing.T) {
	s, _, _ := newTempService(t)
	cur := s.GetProfile(true)
	ch, err := s.CheckProfile(cur.YAML + `overides: [{name: typo}]
overrides:
  - {name: A, scope: all, rules: {delete: ["DOMAIN,nothing.example,DIRECT"]}, nodes: {patch: [{match: "^hk$", set: {tls.insecure: true}}]}}
`)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(ch.Warnings, "\n")
	for _, want := range []string{`override "A": rules.delete: no rule`, `unknown profile key "overides"`} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning %q in:\n%s", want, all)
		}
	}
}

// A Clash or Surge import replaces nodes, groups and rules but keeps the
// overrides, applies them to the imported routing and says what of them no
// longer matches.
func TestImportsKeepOverrides(t *testing.T) {
	s, _, _ := newTempService(t)
	if err := putOverrides(t, s, `overrides:
  - name: Mine
    scope: all
    rules:
      prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"]
      delete: ["DOMAIN-SUFFIX,example.org,DIRECT"]
future_key: {kept: true}
`); err != nil {
		t.Fatal(err)
	}
	clash := `proxies:
  - {name: A, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: fixture-only}
proxy-groups:
  - {name: Main, type: select, proxies: [A, DIRECT]}
rules:
  - DOMAIN-SUFFIX,imported.example,DIRECT
  - MATCH,Main
`
	pre, err := s.ImportClash(api.ClashImport{YAML: clash, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(pre.Overrides) != 1 || pre.Overrides[0].Name != "Mine" || !pre.Overrides[0].Enabled ||
		!strings.Contains(strings.Join(pre.Overrides[0].Warnings, "\n"), "rules.delete: no rule") {
		t.Fatalf("preview overrides: %+v", pre.Overrides)
	}
	if _, err := s.ImportClash(api.ClashImport{YAML: clash}); err != nil {
		t.Fatal(err)
	}
	got := s.GetProfile(true).YAML
	if !strings.Contains(got, "name: Mine") || !strings.Contains(got, "future_key:") || !strings.Contains(got, "imported.example") {
		t.Fatalf("after Clash import:\n%s", got)
	}
	r := builtRules(t, s)
	if len(r) != 3 || !strings.Contains(r[0], "mine.example") || !strings.Contains(r[1], "imported.example") {
		t.Fatalf("built rules after import: %q", r)
	}

	surge := `[Proxy]
B = ss, 127.0.0.1, 1, encrypt-method=aes-128-gcm, password=fixture-only

[Proxy Group]
Main = select, B, DIRECT

[Rule]
DOMAIN-SUFFIX,surge.example,DIRECT
FINAL,Main
`
	res, err := s.ImportSurge(api.SurgeImport{Conf: surge})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Overrides) != 1 || res.Overrides[0].Name != "Mine" {
		t.Fatalf("Surge import overrides: %+v", res.Overrides)
	}
	if got := s.GetProfile(true).YAML; !strings.Contains(got, "name: Mine") || !strings.Contains(got, "future_key:") {
		t.Fatalf("after Surge import:\n%s", got)
	}
}

// GET /v1/nodes says where a node an override added comes from.
func TestOverrideAddedNodeSource(t *testing.T) {
	s, _, _ := newTempService(t)
	if err := putOverrides(t, s, `overrides:
  - {name: Mine, scope: all, nodes: {add: [{name: Extra, type: socks, server: 10.0.0.9, port: 1080}]}}
`); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes.Nodes {
		if n.Name == "Extra" {
			if n.Source != "profile" {
				t.Fatalf("source %q", n.Source)
			}
			return
		}
	}
	t.Fatalf("no Extra in %+v", nodes.Nodes)
}

// An import whose routing an override no longer fits (a rule naming a
// group the configuration does not have, a group name it now uses) is not
// refused: the override is switched off, named, and the preview says why.
func TestImportSwitchesOffOverridesThatNoLongerFit(t *testing.T) {
	s, _, _ := newTempService(t)
	if err := putOverrides(t, s, `overrides:
  - {name: Uses Proxy, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,Proxy"]}}
  - {name: Adds Main, scope: all, groups: {append: [{name: Main, type: select, proxies: [DIRECT]}]}}
  - {name: Still fine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,fine.example,DIRECT"]}}
`); err != nil {
		t.Fatal(err)
	}
	clash := `proxies:
  - {name: A, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: fixture-only}
proxy-groups:
  - {name: Main, type: select, proxies: [A, DIRECT]}
rules:
  - MATCH,Main
`
	check := func(what string, res api.ClashImportResult) {
		t.Helper()
		by := map[string]api.KeptOverride{}
		for _, o := range res.Overrides {
			by[o.Name] = o
		}
		up, am, ok := by["Uses Proxy"], by["Adds Main"], by["Still fine"]
		if !up.SwitchedOff || up.Enabled || !strings.Contains(strings.Join(up.Warnings, " "), `unknown policy "Proxy"`) {
			t.Fatalf("%s: Uses Proxy %+v", what, up)
		}
		if !am.SwitchedOff || am.Enabled || !strings.Contains(strings.Join(am.Warnings, " "), `group "Main"`) {
			t.Fatalf("%s: Adds Main %+v", what, am)
		}
		if ok.SwitchedOff || !ok.Enabled {
			t.Fatalf("%s: Still fine %+v", what, ok)
		}
	}
	rev := s.GetProfile(true).Revision
	pre, err := s.ImportClash(api.ClashImport{YAML: clash, DryRun: true})
	if err != nil {
		t.Fatalf("dry run refused: %v", err)
	}
	check("dry run", pre)
	if s.GetProfile(true).Revision != rev {
		t.Fatal("the dry run changed the profile")
	}
	res, err := s.ImportClash(api.ClashImport{YAML: clash})
	if err != nil {
		t.Fatal(err)
	}
	check("import", res)
	got := s.GetProfile(true).YAML
	if strings.Count(got, "enabled: false") != 2 || !strings.Contains(got, "mine.example") {
		t.Fatalf("saved overrides:\n%s", got)
	}
	if r := builtRules(t, s); !strings.Contains(r[0], "fine.example") || strings.Contains(strings.Join(r, " "), "mine.example") {
		t.Fatalf("built rules: %q", r)
	}

	// Surge, dry run: the same, with the override still on in the profile.
	s2, _, _ := newTempService(t)
	if err := putOverrides(t, s2, "overrides: [{name: Uses Proxy, scope: all, rules: {prepend: [\"DOMAIN-SUFFIX,mine.example,Proxy\"]}}]\n"); err != nil {
		t.Fatal(err)
	}
	sres, err := s2.ImportSurge(api.SurgeImport{Conf: "[Proxy]\nB = ss, 127.0.0.1, 1, encrypt-method=aes-128-gcm, password=fixture-only\n\n[Proxy Group]\nMain = select, B, DIRECT\n\n[Rule]\nFINAL,Main\n", DryRun: true})
	if err != nil {
		t.Fatalf("Surge dry run refused: %v", err)
	}
	if len(sres.Overrides) != 1 || !sres.Overrides[0].SwitchedOff {
		t.Fatalf("Surge dry run: %+v", sres.Overrides)
	}
	if strings.Contains(s2.GetProfile(true).YAML, "enabled: false") {
		t.Fatal("the Surge dry run switched the override off in the profile")
	}
}

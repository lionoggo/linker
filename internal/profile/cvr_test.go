package profile

import (
	"slices"
	"strings"
	"testing"
)

func cvrKnown(names ...string) func(string) bool {
	return func(n string) bool { return slices.Contains(names, n) }
}

func skippedItems(imp *CVRImport) string {
	var out []string
	for _, w := range imp.Skipped {
		out = append(out, w.Item)
	}
	return strings.Join(out, "|")
}

func TestCVRRulesSequence(t *testing.T) {
	body := `
prepend:
  - DOMAIN-SUFFIX,a.example,Proxy
  - DOMAIN,b.example,Elsewhere
  - RULE-SET,ads,REJECT
  - RULE-SET,missing,DIRECT
append:
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - MATCH,Proxy
  - NOT-A-RULE,x
delete:
  - GEOIP,CN,DIRECT
`
	imp, err := CVRToOverride([]byte(body), CVROptions{Name: "r", Scope: "all", Known: cvrKnown("Proxy"), RuleSets: []string{"ads"}})
	if err != nil {
		t.Fatal(err)
	}
	r := imp.Override.Rules
	if r == nil || len(r.Prepend) != 2 || r.Prepend[0] != "DOMAIN-SUFFIX,a.example,Proxy" || r.Prepend[1] != "RULE-SET,ads,REJECT" ||
		len(r.Append) != 1 || len(r.Delete) != 1 || imp.Override.Nodes != nil || imp.Override.Groups != nil {
		t.Fatalf("rules %+v", r)
	}
	got := skippedItems(imp)
	for _, want := range []string{"rule DOMAIN,b.example,Elsewhere", "rule RULE-SET,missing,DIRECT", "rule MATCH,Proxy", "rule NOT-A-RULE,x"} {
		if !strings.Contains(got, want) {
			t.Errorf("skipped %q lacks %q", got, want)
		}
	}
	// The override is valid as made.
	p := &Profile{Overrides: []Override{imp.Override}}
	if errs := p.CheckOverrides(); len(errs) > 0 {
		t.Fatal(errs)
	}
}

func TestCVRProxiesSequence(t *testing.T) {
	body := `
prepend:
  - {name: Lax, type: trojan, server: l.example.com, port: 443, password: lax-pw, sni: l.example.com, skip-cert-verify: true}
append:
  - {name: Chained, type: ss, server: c.example.com, port: 8388, cipher: aes-128-gcm, password: c-pw, dialer-proxy: Lax}
  - {name: Broken, type: nothing}
  - {name: Lax, type: trojan, server: x.example.com, port: 443, password: x}
delete:
  - "Old (HK) 1"
  - {name: Other}
`
	imp, err := CVRToOverride([]byte(body), CVROptions{Name: "p", Scope: "subscription:air", Main: "Proxy"})
	if err != nil {
		t.Fatal(err)
	}
	n := imp.Override.Nodes
	if n == nil || len(n.Add) != 2 || n.Add[0].Name != "Lax" || n.Add[0].TLS == nil || !n.Add[0].TLS.Insecure || n.Add[1].Name != "Chained" {
		t.Fatalf("nodes %+v", n)
	}
	if strings.Join(n.Remove, ",") != `^Old \(HK\) 1$,^Other$` {
		t.Fatalf("remove %q", n.Remove)
	}
	// The chain is set on the added node itself: patches never see adds.
	if len(n.Patch) != 0 || len(n.Via) != 1 || n.Via["Chained"] != "Lax" {
		t.Fatalf("patch %+v via %v", n.Patch, n.Via)
	}
	m := imp.Override.Groups.Members["Proxy"]
	if strings.Join(m.Prepend, ",") != "Lax" || strings.Join(m.Append, ",") != "Chained" {
		t.Fatalf("members %+v", m)
	}
	if got := skippedItems(imp); !strings.Contains(got, "proxy Broken") || !strings.Contains(got, "proxy Lax") {
		t.Fatalf("skipped %q", got)
	}
	p := &Profile{Overrides: []Override{imp.Override}}
	if errs := p.CheckOverrides(); len(errs) > 0 {
		t.Fatal(errs)
	}
	// With no select group, the proxies are still added; joining a group
	// is reported.
	imp, err = CVRToOverride([]byte(body), CVROptions{Name: "p", Scope: "all"})
	if err != nil || imp.Override.Groups != nil || !strings.Contains(skippedItems(imp), "proxies") {
		t.Fatalf("no main group: %+v %v", imp, err)
	}
}

func TestCVRGroupsSequence(t *testing.T) {
	body := `
prepend:
  - {name: Pick, type: select, proxies: [HK 1, Gone, DIRECT]}
  - {name: Fast, type: url-test, proxies: [HK 1], url: "https://cp.example/generate_204", interval: 300, tolerance: 50}
append:
  - {name: Balance, type: load-balance, strategy: round-robin, proxies: [Fast, Pick]}
  - {name: Odd, type: relay, proxies: [HK 1]}
delete:
  - Proxy
  - Streaming
`
	imp, err := CVRToOverride([]byte(body), CVROptions{Name: "g", Scope: "all", Main: "Proxy", Known: cvrKnown("HK 1", "Proxy", "Streaming")})
	if err != nil {
		t.Fatal(err)
	}
	g := imp.Override.Groups
	names := func(gs []Group) string {
		var out []string
		for _, x := range gs {
			out = append(out, x.Name)
		}
		return strings.Join(out, ",")
	}
	// The select group goes after the profile's groups: put first, it
	// would become the main group.
	if names(g.Prepend) != "Fast" || names(g.Append) != "Pick,Balance,Odd" || strings.Join(g.Delete, ",") != "Streaming" {
		t.Fatalf("groups prepend %s append %s delete %v", names(g.Prepend), names(g.Append), g.Delete)
	}
	if fast := g.Prepend[0]; fast.Type != GroupURLTest || fast.Interval != "300s" || fast.Tolerance != 50 || strings.Join(fast.Proxies, ",") != "HK 1" {
		t.Fatalf("fast %+v", fast)
	}
	if pick := g.Append[0]; strings.Join(pick.Proxies, ",") != "HK 1,DIRECT" {
		t.Fatalf("pick %+v", pick)
	}
	if bal := g.Append[1]; strings.Join(bal.Proxies, ",") != "Fast,Pick" || bal.Strategy != StrategyRoundRobin {
		t.Fatalf("balance %+v", bal)
	}
	got := skippedItems(imp)
	for _, want := range []string{"group Pick", "group Proxy", "group Odd"} {
		if !strings.Contains(got, want) {
			t.Errorf("skipped %q lacks %q", got, want)
		}
	}
	p := &Profile{Groups: []Group{{Name: "Proxy", Type: GroupSelect}}, Overrides: []Override{imp.Override}}
	if errs := p.CheckOverrides(); len(errs) > 0 {
		t.Fatal(errs)
	}
}

func TestCVRMerge(t *testing.T) {
	body := `
prepend-rules:
  - RULE-SET,streaming,Media
  - RULE-SET,unused-elsewhere,DIRECT
append-proxies:
  - {name: Extra, type: socks5, server: s.example.com, port: 1080}
prepend-proxy-groups:
  - {name: Media, type: select, proxies: [Extra]}
rule-providers:
  streaming: {type: http, behavior: domain, url: "https://lists.example/streaming.yaml", interval: 86400}
  binary: {type: http, behavior: domain, format: mrs, url: "https://lists.example/x.mrs"}
  spare: {type: http, behavior: domain, url: "https://lists.example/spare.yaml"}
dns: {enable: true}
hosts: {a.example: 1.2.3.4}
mode: global
tun: {enable: true}
mixed-port: 7890
rules: [MATCH,DIRECT]
profile: {store-selected: true}
`
	imp, err := CVRToOverride([]byte(body), CVROptions{Name: "m", Scope: "all", Main: "Proxy", Known: cvrKnown("Proxy")})
	if err != nil {
		t.Fatal(err)
	}
	o := imp.Override
	if o.Rules == nil || strings.Join(o.Rules.Prepend, "|") != "RULE-SET,streaming,Media" {
		t.Fatalf("rules %+v", o.Rules)
	}
	if len(imp.RuleSets) != 1 || imp.RuleSets[0].Name != "streaming" || imp.RuleSets[0].Interval != "86400s" || imp.RuleSets[0].Format != RuleSetList {
		t.Fatalf("rule sets %+v", imp.RuleSets)
	}
	if len(o.Nodes.Add) != 1 || len(o.Groups.Append) != 1 || o.Groups.Append[0].Name != "Media" {
		t.Fatalf("nodes %+v groups %+v", o.Nodes, o.Groups)
	}
	got := skippedItems(imp)
	for _, want := range []string{"dns", "hosts", "mode", "tun", "mixed-port", "rules", "profile", "rule-provider binary", "rule-provider spare", "rule RULE-SET,unused-elsewhere,DIRECT"} {
		if !strings.Contains("|"+got+"|", "|"+want+"|") {
			t.Errorf("skipped %q lacks %q", got, want)
		}
	}
	for _, w := range imp.Skipped {
		if w.Item == "rules" && !strings.Contains(w.Reason, "import-clash") {
			t.Errorf("rules reason %q", w.Reason)
		}
	}
}

func TestCVRKinds(t *testing.T) {
	for _, c := range []struct {
		name, body, kind, want, err string
	}{
		{"rules guessed", "prepend: [\"DOMAIN,a.example,DIRECT\"]", "", "rules", ""},
		{"proxies guessed", "append: [{name: A, type: socks5, server: a.example, port: 1}]", "", "proxies", ""},
		{"groups guessed", "append: [{name: G, type: select, proxies: [DIRECT]}]", "", "groups", ""},
		{"delete rule guessed", "delete: [\"DOMAIN,a.example,DIRECT\"]", "", "rules", ""},
		{"delete names need a kind", "delete: [A]", "", "", "give the kind"},
		{"delete names with kind", "delete: [A]", "proxies", "proxies", ""},
		{"proxy-groups alias", "delete: [G]", "proxy-groups", "groups", ""},
		{"merge guessed", "prepend-rules: [\"DOMAIN,a.example,DIRECT\"]", "", "merge", ""},
		{"sequence as merge", "prepend: [\"DOMAIN,a.example,DIRECT\"]", "merge", "", "sequence file"},
		{"merge as sequence", "prepend-rules: [\"DOMAIN,a.example,DIRECT\"]", "rules", "", "only prepend"},
		{"bad kind", "prepend: []", "script", "", "kind"},
		{"script", "// CVR\nfunction main(config) { return config }", "", "", "does not run scripts"},
		{"empty", "", "", "", "empty"},
		{"not yaml", "a: [", "", "", "not a CVR"},
	} {
		imp, err := CVRToOverride([]byte(c.body), CVROptions{Kind: c.kind, Name: "x", Scope: "all"})
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: err %v, want %q", c.name, err, c.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		o := imp.Override
		var got string
		switch {
		case o.Rules != nil:
			got = "rules"
		case o.Nodes != nil:
			got = "proxies"
		case o.Groups != nil:
			got = "groups"
		}
		if c.want == "merge" {
			got = map[bool]string{true: "merge"}[o.Rules != nil]
		}
		if got != c.want {
			t.Errorf("%s: made %+v, want %s", c.name, o, c.want)
		}
	}
}

// What a file brings that cannot work is skipped with the reason, never a
// failed import.
func TestCVRSkipsWhatCannotWork(t *testing.T) {
	body := `
append:
  - {name: ToDirect, type: socks5, server: a.example, port: 1, dialer-proxy: DIRECT}
  - {name: ToNowhere, type: socks5, server: b.example, port: 1, dialer-proxy: Nowhere}
  - {name: ToExisting, type: socks5, server: c.example, port: 1, dialer-proxy: HK}
  - {name: HK, type: socks5, server: d.example, port: 1}
`
	imp, err := CVRToOverride([]byte(body), CVROptions{Name: "x", Scope: "all", Main: "Proxy", Known: cvrKnown("HK", "Proxy")})
	if err != nil {
		t.Fatal(err)
	}
	n := imp.Override.Nodes
	if len(n.Add) != 3 || len(n.Via) != 1 || n.Via["ToExisting"] != "HK" {
		t.Fatalf("nodes %+v", n)
	}
	if m := imp.Override.Groups.Members["Proxy"]; strings.Join(m.Append, ",") != "ToDirect,ToNowhere,ToExisting" {
		t.Fatalf("members %+v", m)
	}
	got := skippedItems(imp)
	for _, want := range []string{"proxy ToDirect", "proxy ToNowhere", "proxy HK"} {
		if !strings.Contains(got, want) {
			t.Errorf("skipped %q lacks %q", got, want)
		}
	}
	p := &Profile{Groups: []Group{{Name: "Proxy", Type: GroupSelect}}, Overrides: []Override{imp.Override}}
	if errs := p.CheckOverrides(); len(errs) > 0 {
		t.Fatal(errs)
	}

	imp, err = CVRToOverride([]byte("append: [{name: Proxy, type: select, proxies: [DIRECT]}, {name: New, type: select, proxies: [DIRECT]}]"), CVROptions{Name: "x", Scope: "all", Main: "Proxy", Known: cvrKnown("Proxy")})
	if err != nil || len(imp.Override.Groups.Append) != 1 || !strings.Contains(skippedItems(imp), "group Proxy") {
		t.Fatalf("existing group: %+v %v", imp, err)
	}
	imp, err = CVRToOverride([]byte("prepend-rules: DOMAIN,a.example,DIRECT\nappend-rules: [\"DOMAIN,b.example,DIRECT\"]\n"), CVROptions{Name: "x", Scope: "all"})
	if err != nil || !strings.Contains(skippedItems(imp), "prepend-rules") {
		t.Fatalf("not a list: %+v %v", imp, err)
	}
	for _, js := range []string{"async function main(c) { return c }", "var x = 1", "module.exports = (c) => c", "'use strict'\nfunction main(c) {}"} {
		if _, err := CVRToOverride([]byte(js), CVROptions{Name: "x", Scope: "all"}); err == nil || !strings.Contains(err.Error(), "scripts") {
			t.Errorf("%q: %v", js, err)
		}
	}
}

// A Merge file's global-ua is kept for the subscriptions, not reported as
// unused; one that is not a line of text is.
func TestCVRMergeGlobalUA(t *testing.T) {
	imp, err := CVRToOverride([]byte("global-ua: clash-verge/v2.6.0\nmode: rule\n"), CVROptions{Name: "cvr", Scope: OverrideScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if imp.UserAgent != "clash-verge/v2.6.0" {
		t.Fatalf("user agent %q", imp.UserAgent)
	}
	for _, sk := range imp.Skipped {
		if sk.Item == "global-ua" {
			t.Fatalf("global-ua skipped: %+v", sk)
		}
	}
	imp, err = CVRToOverride([]byte("global-ua: [a, b]\n"), CVROptions{Name: "cvr", Scope: OverrideScopeAll})
	if err != nil {
		t.Fatal(err)
	}
	if imp.UserAgent != "" || len(imp.Skipped) != 1 || imp.Skipped[0].Item != "global-ua" {
		t.Fatalf("%+v", imp)
	}
}

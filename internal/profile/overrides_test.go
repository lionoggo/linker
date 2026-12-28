package profile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

const overrideBase = `
proxies:
  - {name: Mine, type: trojan, server: mine.example.com, port: 443, password: pw, tls: {enabled: true, sni: mine.example.com}}
subscriptions:
  - {name: air, url: "https://air.example.com/sub"}
  - {name: sky, url: "https://sky.example.com/sub"}
groups:
  - {name: Proxy, type: select, proxies: [Auto, Mine, DIRECT]}
  - {name: Auto, type: url-test, use: [air]}
  - {name: Old, type: select, proxies: [DIRECT]}
rules:
  - SRC-IP-CIDR,192.168.1.20/32,DIRECT
  - DOMAIN-SUFFIX,ads.example,REJECT
  - DOMAIN-SUFFIX,old.example,Old
  - MATCH,Proxy
`

func overrideSubs(name string) []node.Node {
	tls := func(sni string) *node.TLS { return &node.TLS{Enabled: true, SNI: sni} }
	switch name {
	case "air":
		return []node.Node{
			{Name: "HK 01", Type: node.TypeTrojan, Server: "hk.air.example", Port: 443, Password: "a1", TLS: tls("hk.air.example")},
			{Name: "JP 01", Type: node.TypeTrojan, Server: "jp.air.example", Port: 443, Password: "a2", TLS: tls("jp.air.example")},
			{Name: "Expire 2026-12", Type: node.TypeShadowsocks, Server: "x.air.example", Port: 1, Method: "aes-128-gcm", Password: "a3"},
			{Name: "US hy2", Type: node.TypeHysteria2, Server: "us.air.example", Port: 443, Password: "a4", TLS: tls("us.air.example")},
		}
	case "sky":
		return []node.Node{{Name: "SG 01", Type: node.TypeTrojan, Server: "sg.sky.example", Port: 443, Password: "s1", TLS: tls("sg.sky.example")}}
	}
	return nil
}

func resolveWith(t *testing.T, overrides string) (*Resolved, error) {
	t.Helper()
	p, err := Parse([]byte(overrideBase + overrides))
	if err != nil {
		t.Fatal(err)
	}
	return p.Resolve(overrideSubs)
}

func mustResolve(t *testing.T, overrides string) *Resolved {
	t.Helper()
	r, err := resolveWith(t, overrides)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func codes(err error) []string {
	var out []string
	var walk func(error)
	walk = func(e error) {
		if j, ok := e.(interface{ Unwrap() []error }); ok {
			for _, x := range j.Unwrap() {
				walk(x)
			}
			return
		}
		var oe *OverrideError
		if errors.As(e, &oe) {
			out = append(out, oe.Code)
		}
	}
	walk(err)
	return out
}

func warnCodes(r *Resolved) string {
	var out []string
	for _, w := range r.OverrideWarnings {
		out = append(out, w.Code+":"+w.Override+":"+w.Node)
	}
	return strings.Join(out, " ")
}

func TestOverrideNodes(t *testing.T) {
	r := mustResolve(t, `
overrides:
  - name: Air fixes
    scope: subscription:air
    nodes:
      remove: ["^Expire"]
      patch:
        - {match: "HK|JP", set: {tls.sni: cdn.example.com}}
        - {match: "^JP", set: {tls.insecure: true}, via: Mine}
        - {match: "hy2", set: {up_mbps: 20, down_mbps: 100, congestion: bbr}}
      add:
        - {name: Air backup, type: trojan, server: b.air.example, port: 443, password: secret-b, tls: {enabled: true}}
  - name: Everywhere
    scope: all
    nodes:
      patch:
        - {match: "^SG", set: {tls.fingerprint: chrome}}
      add:
        - {name: Extra, type: trojan, server: e.example.com, port: 443, password: secret-e}
`)
	if _, ok := r.Node("Expire 2026-12"); ok {
		t.Fatal("removed node still there")
	}
	hk, _ := r.Node("HK 01")
	jp, _ := r.Node("JP 01")
	sg, _ := r.Node("SG 01")
	hy, _ := r.Node("US hy2")
	if hk.TLS.SNI != "cdn.example.com" || hk.TLS.Insecure || jp.TLS.SNI != "cdn.example.com" || !jp.TLS.Insecure {
		t.Fatalf("patches: hk %+v jp %+v", hk.TLS, jp.TLS)
	}
	if sg.TLS.Fingerprint != "chrome" || hy.UpMbps != 20 || hy.DownMbps != 100 {
		t.Fatalf("patches: sg %+v hy %+v", sg.TLS, hy)
	}
	if r.Chains["JP 01"] != "Mine" {
		t.Fatalf("via from patch: %v", r.Chains)
	}
	// A scoped add counts as the subscription's: its source, and groups
	// that use the subscription.
	if r.Sources["Air backup"] != "subscription:air" || r.Sources["Extra"] != LinesFromProfile {
		t.Fatalf("sources: %v", r.Sources)
	}
	auto, _ := r.Group("Auto")
	if strings.Join(auto.Members, "|") != "HK 01|JP 01|US hy2|Air backup" {
		t.Fatalf("Auto: %v", auto.Members)
	}
	// congestion is TUIC's: skipped for a hysteria2 node; tls.insecure is
	// called out.
	w := warnCodes(r)
	if !strings.Contains(w, OverrideFieldUnsupported+":Air fixes:US hy2") || !strings.Contains(w, OverrideInsecure+":Air fixes:JP 01") {
		t.Fatalf("warnings: %s", w)
	}
	if strings.Contains(w, OverrideInsecure+":Air fixes:HK 01") {
		t.Fatalf("insecure reported for a node it does not touch: %s", w)
	}
	// The profile's own nodes are left alone by a subscription's override.
	mine, _ := r.Node("Mine")
	if mine.TLS.SNI != "mine.example.com" {
		t.Fatalf("Mine changed: %+v", mine.TLS)
	}
}

func TestOverrideLinesFrom(t *testing.T) {
	r := mustResolve(t, `
lines_from: subscription:air
overrides:
  - name: A
    scope: subscription:air
    nodes:
      add: [{name: Air backup, type: trojan, server: b.air.example, port: 443, password: x}]
`)
	auto, _ := r.Group("Auto")
	if !strings.Contains(strings.Join(auto.Members, "|"), "Air backup") {
		t.Fatalf("added node not among the current subscription's lines: %v", auto.Members)
	}
}

func TestOverrideRulesAndGroups(t *testing.T) {
	p, err := Parse([]byte(overrideBase + `
overrides:
  - name: Mine
    scope: all
    groups:
      delete: [Old]
      prepend: [{name: Games, type: url-test, use: [sky]}]
      append: [{name: Streaming, type: select, proxies: [HK 01, JP 01]}]
      members:
        Proxy: {prepend: [Streaming], append: [Games], delete: [DIRECT]}
    rules:
      prepend: ["PROCESS-NAME,Zoom,DIRECT", "DOMAIN-SUFFIX,tv.example,Streaming"]
      delete: ["domain-suffix, old.example , Old", "DOMAIN-SUFFIX,gone.example,REJECT"]
      append: ["GEOIP,JP,Games"]
`))
	if err != nil {
		t.Fatal(err)
	}
	orig := strings.Join(p.Rules, "\n")
	r, err := p.Resolve(overrideSubs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(p.Rules, "\n") != orig || len(p.Overrides[0].Rules.Prepend) != 2 {
		t.Fatal("Resolve changed the profile")
	}
	var lines []string
	for _, ru := range r.Rules {
		lines = append(lines, RuleKey(ru.Line))
	}
	want := "SRC-IP-CIDR,192.168.1.20/32,DIRECT|PROCESS-NAME,Zoom,DIRECT|DOMAIN-SUFFIX,tv.example,Streaming|DOMAIN-SUFFIX,ads.example,REJECT|GEOIP,jp,Games|MATCH,Proxy"
	if strings.Join(lines, "|") != want {
		t.Fatalf("rules:\n%s\nwant\n%s", strings.Join(lines, "|"), want)
	}
	if r.OverrideOwner.Rules[1] != "Mine" || r.OverrideOwner.Rules[2] != "Mine" || r.OverrideOwner.Rules[4] != "Mine" || r.OverrideOwner.Rules[3] != "" {
		t.Fatalf("owners: %v", r.OverrideOwner.Rules)
	}
	var groups []string
	for _, g := range r.Groups {
		groups = append(groups, g.Name)
	}
	if strings.Join(groups, "|") != "Games|Proxy|Auto|Streaming" {
		t.Fatalf("groups: %v", groups)
	}
	if r.MainGroup() != "Proxy" {
		t.Fatalf("main group: %s", r.MainGroup())
	}
	proxy, _ := r.Group("Proxy")
	if strings.Join(proxy.Members, "|") != "Streaming|Auto|Mine|Games" {
		t.Fatalf("Proxy members: %v", proxy.Members)
	}
	if w := warnCodes(r); !strings.Contains(w, OverrideNoMatch+":Mine:") {
		t.Fatalf("a delete matching nothing is not reported: %s", w)
	}
}

func TestOverrideRoutesAppliedOnce(t *testing.T) {
	p, _ := Parse([]byte(overrideBase + `
overrides:
  - {name: R, scope: all, rules: {prepend: ["DOMAIN,a.example,DIRECT"]}}
`))
	applied, _, _ := p.WithOverrideRoutes()
	// Something laid over the applied profile (as the daemon lays module
	// rules) stays before the override's rules, and resolving does not add
	// them a second time.
	applied.Rules = append([]string{applied.Rules[0], "DOMAIN,module.example,REJECT"}, applied.Rules[1:]...)
	r, err := applied.Resolve(overrideSubs)
	if err != nil {
		t.Fatal(err)
	}
	if r.Rules[1].Value != "module.example" || r.Rules[2].Value != "a.example" || len(r.Rules) != 6 {
		var l []string
		for _, x := range r.Rules {
			l = append(l, x.Line)
		}
		t.Fatalf("rules: %v", l)
	}
	if applied.Overrides[0].Rules != nil || p.Overrides[0].Rules == nil {
		t.Fatal("applied operations should be cleared on the copy only")
	}
}

func TestOverrideOffAndMissingScope(t *testing.T) {
	r := mustResolve(t, `
overrides:
  - {name: Off, scope: all, enabled: false, nodes: {remove: ["."]}, rules: {prepend: ["DOMAIN,a.example,REJECT"]}}
  - {name: Gone, scope: "subscription:nope", nodes: {remove: ["."]}, rules: {prepend: ["DOMAIN,b.example,REJECT"]}}
`)
	if len(r.Nodes) != 6 || len(r.Rules) != 4 {
		t.Fatalf("inactive overrides applied: %d nodes, %d rules", len(r.Nodes), len(r.Rules))
	}
	if w := warnCodes(r); !strings.Contains(w, OverrideScopeMissing+":Gone:") || strings.Contains(w, ":Off:") {
		t.Fatalf("warnings: %s", w)
	}
}

func TestOverrideErrors(t *testing.T) {
	cases := map[string]struct{ yaml, code string }{
		"bad regex":       {`[{name: A, scope: all, nodes: {remove: ["("]}}]`, OverrideInvalid},
		"long pattern":    {fmt.Sprintf(`[{name: A, scope: all, nodes: {remove: ["%s"]}}]`, strings.Repeat("a", MaxOverridePattern+1)), OverrideTooLarge},
		"secret":          {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {password: x}}]}}]`, OverrideInvalid},
		"server":          {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {server: evil.example}}]}}]`, OverrideInvalid},
		"unknown field":   {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {colour: red}}]}}]`, OverrideInvalid},
		"wrong type":      {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {tls.insecure: "yes"}}]}}]`, OverrideInvalid},
		"bad fingerprint": {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {tls.fingerprint: netscape}}]}}]`, OverrideInvalid},
		"bad cipher":      {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {security: rot13}}]}}]`, OverrideInvalid},
		"empty cipher":    {`[{name: A, scope: all, nodes: {patch: [{match: ".", set: {security: ""}}]}}]`, OverrideInvalid},
		"empty patch":     {`[{name: A, scope: all, nodes: {patch: [{match: "."}]}}]`, OverrideInvalid},
		"select first":    {`[{name: A, scope: all, groups: {prepend: [{name: G, type: select, proxies: [DIRECT]}]}}]`, OverrideMainGroup},
		"group exists":    {`[{name: A, scope: all, groups: {append: [{name: Old, type: select, proxies: [DIRECT]}]}}]`, OverrideGroupExists},
		"match rule":      {`[{name: A, scope: all, rules: {append: ["MATCH,DIRECT"]}}]`, OverrideInvalid},
		"bad rule":        {`[{name: A, scope: all, rules: {prepend: ["DOMAIN,a.example"]}}]`, OverrideInvalid},
		"bad scope":       {`[{name: A, scope: everything}]`, OverrideInvalid},
		"no name":         {`[{scope: all}]`, OverrideInvalid},
		"same name":       {`[{name: A, scope: all}, {name: A, scope: all}]`, OverrideInvalid},
		"delete main":     {`[{name: A, scope: all, groups: {delete: [Proxy], append: [{name: Proxy, type: select, proxies: [DIRECT]}]}}]`, OverrideMainGroup},
		"via direct":      {`[{name: A, scope: all, nodes: {patch: [{match: ".", via: DIRECT}]}}]`, OverrideInvalid},
		"add via unknown": {`[{name: A, scope: all, nodes: {via: {Ghost: Relay}}}]`, OverrideInvalid},
		"add via reject":  {`[{name: A, scope: all, nodes: {add: [{name: N, type: socks, server: n.example, port: 1}], via: {N: REJECT}}}]`, OverrideInvalid},
	}
	for name, c := range cases {
		_, err := resolveWith(t, "overrides: "+c.yaml+"\n")
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		if got := codes(err); !strings.Contains(strings.Join(got, " "), c.code) {
			t.Errorf("%s: codes %v, want %s (%v)", name, got, c.code, err)
		}
	}
	// A rule naming a group an override deletes is refused like any
	// unknown policy.
	if _, err := resolveWith(t, "overrides: [{name: A, scope: all, groups: {delete: [Auto]}}]\n"); err == nil || !strings.Contains(err.Error(), `unknown member "Auto"`) {
		t.Errorf("deleting a group still in use: %v", err)
	}
}

func TestOverrideLimits(t *testing.T) {
	var b strings.Builder
	b.WriteString("overrides:\n")
	for i := range MaxOverrides + 1 {
		fmt.Fprintf(&b, "  - {name: O%d, scope: all}\n", i)
	}
	if _, err := resolveWith(t, b.String()); !strings.Contains(strings.Join(codes(err), " "), OverrideTooLarge) {
		t.Fatalf("too many overrides: %v", err)
	}
	var lines []string
	for i := range MaxOverrideOperations + 1 {
		lines = append(lines, fmt.Sprintf(`"DOMAIN,d%d.example,DIRECT"`, i))
	}
	_, err := resolveWith(t, "overrides: [{name: Big, scope: all, rules: {prepend: ["+strings.Join(lines, ",")+"]}}]\n")
	if !strings.Contains(strings.Join(codes(err), " "), OverrideTooLarge) {
		t.Fatalf("too many operations: %v", err)
	}
}

func TestOverrideNoMatchOnlyWithNodes(t *testing.T) {
	p, _ := Parse([]byte(overrideBase + `
overrides:
  - {name: A, scope: subscription:air, nodes: {remove: ["^Nothing"], patch: [{match: "^None", set: {tls.sni: x.example}}]}}
`))
	// Without subscription nodes (a profile check), nothing can be said
	// to match nothing.
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.OverrideWarnings) != 0 {
		t.Fatalf("warnings without nodes: %v", r.OverrideWarnings)
	}
	r, _ = p.Resolve(overrideSubs)
	if n := strings.Count(warnCodes(r), OverrideNoMatch); n != 2 {
		t.Fatalf("no_match warnings: %s", warnCodes(r))
	}
}

func TestProfileKeepsUnknownKeys(t *testing.T) {
	p, err := Parse([]byte("mode: rule\nfuture_feature: {a: 1}\nrules: [\"MATCH,DIRECT\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := p.Marshal()
	if !strings.Contains(string(b), "future_feature:") {
		t.Fatalf("unknown key dropped:\n%s", b)
	}
	if c := p.Clone(); c.Extra["future_feature"] == nil {
		t.Fatal("Clone dropped the unknown key")
	}
}

func TestRuleKey(t *testing.T) {
	same := [][2]string{
		{"domain-suffix, Example.com ,DIRECT", "DOMAIN-SUFFIX,Example.com,DIRECT"},
		{"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve", "ip-cidr,10.0.0.0/8,DIRECT, No-Resolve"},
		{"GEOIP,CN,DIRECT", "geoip,cn,DIRECT"},
	}
	for _, c := range same {
		if RuleKey(c[0]) != RuleKey(c[1]) {
			t.Errorf("%q and %q differ: %q %q", c[0], c[1], RuleKey(c[0]), RuleKey(c[1]))
		}
	}
	if RuleKey("DOMAIN,a.example,DIRECT") == RuleKey("DOMAIN,a.example,REJECT") {
		t.Error("policy ignored")
	}
}

// A subscription that starts shipping a node by the name an override adds
// does not break the profile: the added node is left out, with a warning.
func TestOverrideAddedNodeNameTaken(t *testing.T) {
	r := mustResolve(t, `
overrides:
  - {name: A, scope: subscription:sky, nodes: {add: [{name: HK 01, type: trojan, server: x.example, port: 1, password: p}]}}
  - {name: B, scope: all, nodes: {add: [{name: JP 01, type: trojan, server: y.example, port: 1, password: p}]}}
`)
	if n, _ := r.Node("HK 01"); n.Server != "hk.air.example" {
		t.Fatalf("HK 01 is %+v", n)
	}
	if n, _ := r.Node("JP 01"); n.Server != "jp.air.example" {
		t.Fatalf("JP 01 is %+v", n)
	}
	w := warnCodes(r)
	if !strings.Contains(w, OverrideNameTaken+":A:HK 01") || !strings.Contains(w, OverrideNameTaken+":B:JP 01") {
		t.Fatalf("warnings: %s", w)
	}
}

// A patch's via goes with the node it patched, also when that node is
// renamed <subscription>/<name> because the profile has a node by its name.
func TestOverrideViaFollowsNamespacedNode(t *testing.T) {
	p, err := Parse([]byte(`
proxies:
  - {name: HK 01, type: trojan, server: own.example.com, port: 443, password: own}
  - {name: Relay, type: trojan, server: relay.example.com, port: 443, password: r}
subscriptions:
  - {name: air, url: "https://air.example.com/sub"}
groups:
  - {name: Proxy, type: select, proxies: [HK 01, Relay]}
rules: ["MATCH,Proxy"]
overrides:
  - {name: A, scope: subscription:air, nodes: {patch: [{match: "^HK 01$", via: Relay}]}}
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(overrideSubs)
	if err != nil {
		t.Fatal(err)
	}
	if r.Chains["air/HK 01"] != "Relay" || r.Chains["HK 01"] != "" {
		t.Fatalf("chains: %v", r.Chains)
	}
}

func TestOverrideRuleOrigin(t *testing.T) {
	p, _ := Parse([]byte(overrideBase + `
overrides:
  - name: M
    scope: all
    rules:
      prepend: ["DOMAIN,a.example,DIRECT"]
      delete: ["DOMAIN-SUFFIX,ads.example,REJECT"]
      append: ["DOMAIN,z.example,DIRECT"]
`))
	cp, owner, _ := p.WithOverrideRoutes()
	// device, prepend, old.example (was 2), append, MATCH (was 3)
	if fmt.Sprint(owner.Origin) != "[0 -1 2 -1 3]" || len(cp.Rules) != 5 {
		t.Fatalf("origin %v rules %v", owner.Origin, cp.Rules)
	}
	if owner.Rules[1] != "M" || owner.Rules[3] != "M" {
		t.Fatalf("owners %v", owner.Rules)
	}
}

func TestOverrideMainGroupMembers(t *testing.T) {
	// Changing the main group's members is allowed; deleting it is not.
	r := mustResolve(t, "overrides: [{name: A, scope: all, groups: {members: {Proxy: {append: [JP 01]}}}}]\n")
	if r.MainGroup() != "Proxy" {
		t.Fatalf("main %s", r.MainGroup())
	}
}

func TestImportLocalKeepsOverrides(t *testing.T) {
	cur, _ := Parse([]byte(overrideBase + "overrides: [{name: A, scope: all, rules: {prepend: [\"DOMAIN,a.example,DIRECT\"]}}]\nnewer_key: 1\n"))
	imp, _ := Parse([]byte("groups: [{name: G, type: select, proxies: [DIRECT]}]\nrules: [\"MATCH,G\"]\n"))
	got, _ := ImportLocal(cur, imp, nil)
	if len(got.Overrides) != 1 || got.Overrides[0].Name != "A" || got.Extra["newer_key"] == nil {
		t.Fatalf("kept: overrides %+v extra %v", got.Overrides, got.Extra)
	}
	got.Overrides[0].Name = "changed"
	if cur.Overrides[0].Name != "A" {
		t.Fatal("the import shares the current profile's overrides")
	}
}

// A patch that sends a node with credentials sent in the clear (SOCKS,
// HTTP without TLS) via another node says so; others do not.
func TestOverrideViaPlaintextWarning(t *testing.T) {
	p, err := Parse([]byte(`
proxies:
  - {name: Socks, type: socks, server: s.example.com, port: 1080, username: u, password: sp}
  - {name: Web, type: http, server: h.example.com, port: 8080, username: u, password: hp}
  - {name: WebTLS, type: http, server: t.example.com, port: 443, username: u, password: tp, tls: {enabled: true}}
  - {name: Open, type: socks, server: o.example.com, port: 1080}
  - {name: Relay, type: trojan, server: relay.example.com, port: 443, password: r}
groups:
  - {name: Proxy, type: select, proxies: [Socks, Web, WebTLS, Open, Relay]}
rules: ["MATCH,Proxy"]
overrides:
  - {name: A, scope: all, nodes: {patch: [{match: "^(Socks|Web|WebTLS|Open)$", via: Relay}]}}
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(overrideSubs)
	if err != nil {
		t.Fatal(err)
	}
	var warned []string
	for _, w := range r.OverrideWarnings {
		if w.Code == OverrideViaPlaintext {
			warned = append(warned, w.Node)
			if !strings.Contains(w.Text, "Relay") || strings.Contains(w.Text, "sp") && strings.Contains(w.Text, "hp") {
				t.Fatalf("text %q", w.Text)
			}
		}
	}
	if strings.Join(warned, ",") != "Socks,Web" {
		t.Fatalf("warned %v", warned)
	}
}

// NodeMarks say which overrides added a node and which changed it, with
// the fields they changed.
func TestOverrideNodeMarks(t *testing.T) {
	r := mustResolve(t, `
overrides:
  - name: Air fixes
    scope: subscription:air
    nodes:
      patch:
        - {match: "HK|JP", set: {tls.sni: cdn.example.com}}
        - {match: "^JP", set: {tls.sni: cdn.example.com, tls.insecure: true}, via: Mine}
        - {match: "hy2", set: {congestion: bbr}}
        - {match: "^HK", set: {tls.sni: cdn.example.com}}
      add:
        - {name: Air backup, type: trojan, server: b.air.example, port: 443, password: secret-b, tls: {enabled: true}}
  - name: Everywhere
    scope: all
    nodes:
      patch:
        - {match: "^JP", set: {tls.fingerprint: chrome}}
        - {match: "^Mine$", set: {tls.sni: mine.example.com}}
      add:
        - {name: Extra, type: trojan, server: e.example.com, port: 443, password: secret-e}
`)
	mark := func(name string) string {
		m, ok := r.NodeMarks[name]
		if !ok {
			return "-"
		}
		var parts []string
		for _, c := range m.Changed {
			parts = append(parts, c.Override+"="+strings.Join(c.Fields, ","))
		}
		return m.Added + "|" + strings.Join(parts, ";")
	}
	for name, want := range map[string]string{
		// One entry per override, fields once each; "via" when it sends
		// the node via another.
		"JP 01": "|Air fixes=tls.insecure,tls.sni,via;Everywhere=tls.fingerprint",
		// A second patch setting the value it already has changes nothing.
		"HK 01": "|Air fixes=tls.sni",
		// congestion is TUIC's: skipped, so nothing changed.
		"US hy2":     "-",
		"Air backup": "Air fixes|",
		"Extra":      "Everywhere|",
		// Setting the SNI the node already has is no change.
		"Mine":  "-",
		"SG 01": "-",
	} {
		if got := mark(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

// Removed says which override deleted each of the profile's own rules.
func TestOverrideRemovedRules(t *testing.T) {
	p, _ := Parse([]byte(overrideBase + `
overrides:
  - name: A
    scope: all
    rules:
      delete: ["DOMAIN-SUFFIX,ads.example,REJECT"]
  - name: B
    scope: all
    rules:
      delete: ["domain-suffix, ads.example, REJECT", "DOMAIN-SUFFIX,old.example,Old"]
`))
	_, owner, _ := p.WithOverrideRoutes()
	if fmt.Sprint(owner.Removed) != "map[1:A 2:B]" {
		t.Fatalf("removed %v", owner.Removed)
	}
}

// A patch may set a VMess node's cipher (#356); other protocols skip it.
func TestOverrideVMessSecurity(t *testing.T) {
	p, err := Parse([]byte(overrideBase + `
overrides:
  - name: Cipher
    scope: all
    nodes:
      patch:
        - {match: ".", set: {security: aes-128-gcm}}
`))
	if err != nil {
		t.Fatal(err)
	}
	vm := node.Node{Name: "LA ws", Type: node.TypeVMess, Server: "la.air.example", Port: 443, UUID: "b831381d-6324-4d53-ad4f-8cda48b30811",
		Security: "auto", TLS: &node.TLS{Enabled: true, SNI: "la.air.example"}, Transport: &node.Transport{Type: "ws", Path: "/html"}}
	r, err := p.Resolve(func(name string) []node.Node {
		if name == "air" {
			return append(overrideSubs("air"), vm)
		}
		return overrideSubs(name)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := r.Node("LA ws")
	if got.Security != "aes-128-gcm" {
		t.Fatalf("vmess security: %q", got.Security)
	}
	hk, _ := r.Node("HK 01")
	if hk.Security != "" {
		t.Fatalf("trojan got a cipher: %q", hk.Security)
	}
	if w := warnCodes(r); !strings.Contains(w, OverrideFieldUnsupported+":Cipher:HK 01") {
		t.Fatalf("warnings: %s", w)
	}
	if !slices.Contains(PatchFields(), "security") {
		t.Fatalf("PatchFields: %v", PatchFields())
	}
}

package profile

import (
	"maps"
	"strings"
	"testing"
)

// A Clash relay group goes through its proxies in order, the first one
// first (mihomo). Linker has no relay group: relay [A, B, C] imports as a
// chain, C via B and B via A, and the group as a select group of C, so
// rules naming the group still work (V2EX #118).
func TestClashRelayImportsAsChain(t *testing.T) {
	const nodes = `proxies:
  - {name: A, type: ss, server: a.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: B, type: ss, server: b.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: C, type: ss, server: c.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: D, type: ss, server: d.example.com, port: 8388, cipher: aes-128-gcm, password: pw, dialer-proxy: A}
`
	imp := func(t *testing.T, groups string) (*Profile, string) {
		t.Helper()
		p, warns, err := FromClash([]byte(nodes + "proxy-groups:\n" + groups + "rules:\n  - DOMAIN-SUFFIX,example.org,Chain\n  - MATCH,DIRECT\n"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Resolve(nil); err != nil {
			t.Fatalf("resolve: %v", err)
		}
		var text []string
		for _, w := range warns {
			text = append(text, w.Item+": "+w.Reason)
		}
		return p, strings.Join(text, "\n")
	}
	group := func(p *Profile, name string) Group {
		for _, g := range p.Groups {
			if g.Name == name {
				return g
			}
		}
		t.Fatalf("no group %s: %+v", name, p.Groups)
		return Group{}
	}

	t.Run("chain", func(t *testing.T) {
		p, warns := imp(t, "  - {name: Chain, type: relay, proxies: [A, B, C], url: \"https://cp.example.com/generate_204\", interval: 300}\n")
		want := map[string]string{"B": "A", "C": "B", "D": "A"} // D: its own dialer-proxy
		if !maps.Equal(p.Via, want) {
			t.Fatalf("via %v, want %v", p.Via, want)
		}
		g := group(p, "Chain")
		if g.Type != GroupSelect || len(g.Proxies) != 1 || g.Proxies[0] != "C" || g.URL != "" || g.Interval != "" {
			t.Fatalf("group %+v, want a select group of C", g)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Chains["C"] != "B" || r.Chains["B"] != "A" || r.Chains["A"] != "" {
			t.Fatalf("resolved chains %v", r.Chains)
		}
		if !strings.Contains(warns, `group Chain: relay imported as a chain: "A" → "B" → "C", then the site; "C" connects this way wherever it is used`) {
			t.Fatalf("no chain note in:\n%s", warns)
		}
		if strings.Contains(warns, "imported as select") {
			t.Fatalf("a chained relay reported as select:\n%s", warns)
		}
	})

	// What cannot be a chain stays as before: a select group of the
	// members, with the warning, now saying why.
	for _, c := range []struct{ name, groups, why string }{
		{"a group member", "  - {name: Pick, type: select, proxies: [A, B]}\n  - {name: Chain, type: relay, proxies: [Pick, C]}\n", `"Pick" is not a proxy`},
		{"DIRECT", "  - {name: Chain, type: relay, proxies: [DIRECT, C]}\n", `"DIRECT" is not a proxy`},
		{"a member with a dialer-proxy", "  - {name: Chain, type: relay, proxies: [D, C]}\n", `"D" already connects through "A"`},
		{"a member twice (a loop)", "  - {name: Chain, type: relay, proxies: [A, B, A]}\n", `"A" is in it twice`},
		{"one member", "  - {name: Chain, type: relay, proxies: [A]}\n", "it has fewer than two proxies"},
		{"a member another relay chains", "  - {name: First, type: relay, proxies: [A, B]}\n  - {name: Chain, type: relay, proxies: [B, A]}\n", `"B" already connects through "A"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, warns := imp(t, c.groups)
			want := `group Chain: type "relay" imported as select; it is not imported as a chain: ` + c.why
			if !strings.Contains(warns, want) {
				t.Fatalf("no warning %q in:\n%s", want, warns)
			}
			if g := group(p, "Chain"); g.Type != GroupSelect || len(g.Proxies) < 1 {
				t.Fatalf("fallback group %+v", g)
			}
			if p.Via["C"] != "" || p.Via["A"] != "" {
				t.Fatalf("via changed by a relay left as select: %v", p.Via)
			}
		})
	}
}

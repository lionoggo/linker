package profile

import (
	"strings"
	"testing"
)

const chainBase = `
proxies:
  - uri: "trojan://pw@a.example.com:443#A"
  - uri: "trojan://pw@b.example.com:443#B"
  - uri: "trojan://pw@c.example.com:443#C"
`

func TestLoadBalanceAndVia(t *testing.T) {
	p, err := Parse([]byte(chainBase + `
groups:
  - {name: LB, type: load-balance, strategy: consistent-hashing, proxies: [A, B]}
  - {name: RR, type: load-balance, proxies: [A, B]}
via:
  C: LB
  Gone: A
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Chains["C"] != "LB" || len(r.Chains) != 1 {
		t.Fatalf("chains %v (a missing node's entry is kept in the profile, not chained)", r.Chains)
	}
	if g, _ := r.Group("LB"); g.Type != GroupLoadBalance || g.Strategy != StrategyConsistentHashing {
		t.Fatalf("group %+v", g)
	}
}

func TestChainErrors(t *testing.T) {
	cases := map[string]struct{ y, want string }{
		"node loop":          {"via: {A: B, B: A}", "cycle"},
		"via group holding":  {"groups: [{name: G, type: select, proxies: [A, B]}]\nvia: {A: G}", "cycle: "},
		"long loop":          {"groups: [{name: G, type: url-test, proxies: [C]}]\nvia: {A: B, B: G, C: A}", "cycle"},
		"self":               {"via: {A: A}", "itself"},
		"direct":             {"via: {A: DIRECT}", "not a proxy"},
		"group key":          {"groups: [{name: G, type: select, proxies: [A]}]\nvia: {G: B}", "only nodes"},
		"bad strategy":       {"groups: [{name: G, type: load-balance, strategy: random, proxies: [A]}]", "strategy"},
		"strategy on select": {"groups: [{name: G, type: select, strategy: round-robin, proxies: [A]}]", "strategy is for"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := Parse([]byte(chainBase + c.y))
			if err != nil {
				t.Fatal(err)
			}
			_, err = p.Resolve(nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestClashLoadBalanceAndDialerProxy(t *testing.T) {
	y := []byte(`
proxies:
  - {name: a, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: x}
  - {name: b, type: ss, server: 1.2.3.5, port: 8388, cipher: aes-128-gcm, password: x, dialer-proxy: Relay}
  - {name: c, type: ss, server: 1.2.3.6, port: 8388, cipher: aes-128-gcm, password: x, dialer-proxy: Missing}
proxy-groups:
  - {name: Relay, type: load-balance, strategy: round-robin, proxies: [a], url: "http://t.example/204", interval: 300}
  - {name: Hash, type: load-balance, proxies: [a, b]}
  - {name: Sticky, type: load-balance, strategy: sticky-sessions, proxies: [a, b]}
rules:
  - MATCH,Hash
`)
	p, warns, err := FromClash(y)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Relay": StrategyRoundRobin, "Hash": StrategyConsistentHashing, "Sticky": StrategyConsistentHashing}
	for _, g := range p.Groups {
		if g.Type != GroupLoadBalance || g.Strategy != want[g.Name] {
			t.Fatalf("group %+v", g)
		}
	}
	if p.Groups[0].Interval != "300s" || p.Groups[0].URL == "" {
		t.Fatalf("health check not kept: %+v", p.Groups[0])
	}
	if len(p.Via) != 1 || p.Via["b"] != "Relay" {
		t.Fatalf("via %v", p.Via)
	}
	var reasons []string
	for _, w := range warns {
		reasons = append(reasons, w.Item+": "+w.Reason)
	}
	all := strings.Join(reasons, "\n")
	if !strings.Contains(all, "proxy c: dialer-proxy") || !strings.Contains(all, "group Sticky: sticky-sessions") || len(warns) != 2 {
		t.Fatalf("warnings:\n%s", all)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

package profile

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

// goneBase has a subscription S whose lines come from goneSubs, and every
// place that can name a line: rules, a sub-rule table, global, a
// listener's policy, a group's members, via and a network policy's pick.
const goneBase = `mode: rule
listen: 127.0.0.1:7890
subscriptions:
  - {name: S, url: "https://sub.example/s"}
groups:
  - {name: Proxy, type: select, use: [S]}
  - {name: Pick, type: select, proxies: [B, A]}
  - {name: Only, type: select, proxies: [B]}
global: B
via: {A: B}
listeners:
  - {name: game, type: socks, listen: "127.0.0.1:7901", policy: B}
sub_rules:
  work: ["DOMAIN,work.example,B", "MATCH,DIRECT"]
network_policies:
  - {name: Home, match: {type: [wifi]}, select: {Pick: B}}
rules:
  - SRC-IP-CIDR,192.168.1.50/32,B
  - SUB-RULE,(NETWORK,tcp),work
  - MATCH,DIRECT
`

func goneSubs(lines ...string) SubscriptionNodes {
	return func(string) []node.Node {
		var out []node.Node
		for _, n := range lines {
			out = append(out, node.Node{Name: n, Type: "socks", Server: strings.ToLower(n) + ".example", Port: 1080})
		}
		return out
	}
}

// A subscription drops line B, which every place names: the profile still
// resolves, each place uses the main group (Proxy, which still has A) or
// goes without B, and says so in Gone. With B back, nothing is gone.
func TestResolveGoneLine(t *testing.T) {
	p, err := Parse([]byte(goneBase))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(goneSubs("A", "B"))
	if err != nil || len(r.Gone) != 0 {
		t.Fatalf("with B: %v %+v", err, r.Gone)
	}
	if r.Rules[0].Policy != "B" || r.Chains["A"] != "B" || r.GlobalPolicy() != "B" {
		t.Fatalf("with B: rules %+v chains %v global %s", r.Rules, r.Chains, r.GlobalPolicy())
	}

	r, err = p.Resolve(goneSubs("A"))
	if err != nil {
		t.Fatalf("B gone: %v", err)
	}
	got := map[string]GoneRef{}
	for _, g := range r.Gone {
		got[g.Where+" "+g.Name] = g
		if g.Policy != "B" {
			t.Errorf("gone %+v: policy %q, want B", g, g.Policy)
		}
	}
	want := map[string]string{ // where name -> using
		"rules ": "Proxy", "sub_rules.work ": "Proxy", "global ": "Proxy", "listener game": "Proxy",
		"group Pick": "", "group Only": "", "via A": PolicyReject, "network_policy Home": "",
	}
	for k, use := range want {
		g, ok := got[k]
		if !ok {
			t.Errorf("not reported gone: %s (%+v)", k, r.Gone)
			continue
		}
		if g.Using != use {
			t.Errorf("%s: using %q, want %q", k, g.Using, use)
		}
		if g.Text() == "" || !strings.Contains(g.Text(), `"B"`) {
			t.Errorf("%s: text %q", k, g.Text())
		}
	}
	if len(r.Gone) != len(want) {
		t.Errorf("gone %d, want %d: %+v", len(r.Gone), len(want), r.Gone)
	}
	// The rule keeps its line as written; its traffic goes to Proxy.
	if r.Rules[0].Line != "SRC-IP-CIDR,192.168.1.50/32,B" || r.Rules[0].Policy != "Proxy" {
		t.Errorf("rule: %+v", r.Rules[0])
	}
	if g, ok := r.GoneAt("rules", 0); !ok || g.Using != "Proxy" {
		t.Errorf("GoneAt rules[0]: %+v %v", g, ok)
	}
	if r.SubRules["work"][0].Policy != "Proxy" || r.GlobalPolicy() != "Proxy" || r.ListenerPolicy["game"] != "Proxy" {
		t.Errorf("sub rule %+v, global %s, listener %v", r.SubRules["work"][0], r.GlobalPolicy(), r.ListenerPolicy)
	}
	// Groups go without B; one left with nothing rejects, never DIRECT.
	pick, _ := r.Group("Pick")
	only, _ := r.Group("Only")
	if !slices.Equal(pick.Members, []string{"A"}) || !slices.Equal(only.Members, []string{PolicyReject}) {
		t.Errorf("Pick %v, Only %v", pick.Members, only.Members)
	}
	// A does not connect without its hop.
	if r.Chains["A"] != PolicyReject {
		t.Errorf("A connects without its gone hop B: %v", r.Chains)
	}
	// The profile itself is unchanged.
	if p.Rules[0] != "SRC-IP-CIDR,192.168.1.50/32,B" || p.Global != "B" {
		t.Errorf("profile changed: %v %s", p.Rules, p.Global)
	}
}

// When the main group has no line left (the subscription is empty, or the
// group holds only DIRECT), what names a gone line is rejected, never sent
// out directly.
func TestResolveGoneLineMainGroupEmpty(t *testing.T) {
	for name, y := range map[string]string{
		"empty subscription": "groups:\n  - {name: Proxy, type: select, use: [S]}\n",
		"only DIRECT":        "groups:\n  - {name: Proxy, type: select, proxies: [DIRECT], use: [S]}\n",
		"no main group":      "groups:\n  - {name: Auto, type: url-test, use: [S]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Parse([]byte("mode: rule\nlisten: 127.0.0.1:7890\nsubscriptions:\n  - {name: S, url: \"https://sub.example/s\"}\n" + y +
				"rules:\n  - SRC-IP-CIDR,192.168.1.50/32,B\n  - MATCH,DIRECT\n"))
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Resolve(goneSubs())
			if err != nil {
				t.Fatal(err)
			}
			if r.Rules[0].Policy != PolicyReject || len(r.Gone) != 1 || r.Gone[0].Using != PolicyReject {
				t.Fatalf("rule %+v gone %+v", r.Rules[0], r.Gone)
			}
		})
	}
}

// A group naming a line twice, in its own list and through the
// subscription it uses, lists it once: the core refuses a group with a
// member twice ("duplicate tag").
func TestResolveGroupListsMemberOnce(t *testing.T) {
	p, err := Parse([]byte("mode: rule\nlisten: 127.0.0.1:7890\nsubscriptions:\n  - {name: S, url: \"https://sub.example/s\"}\n" +
		"groups:\n  - {name: G, type: select, proxies: [B, DIRECT, B, A, DIRECT], use: [S]}\nrules:\n  - MATCH,G\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.ResolveWith(goneSubs("A", "B", "C"), nil)
	if err != nil {
		t.Fatal(err)
	}
	g, _ := r.Group("G")
	if want := []string{"B", PolicyDirect, "A", "C"}; !slices.Equal(g.Members, want) {
		t.Errorf("members = %q, want %q", g.Members, want)
	}
}

// A subscription drops the line a named resolver asks through: the profile
// still resolves and the resolver fails closed (REJECT), never over the
// main group or directly, and says so. With the line back it is used again.
func TestResolveGoneDNSVia(t *testing.T) {
	p, err := Parse([]byte(strings.Replace(goneBase, "global: B\n", `global: B
dns:
  servers:
    - {name: work, url: "https://192.0.2.1/secret-path", via: B}
    - {name: other, url: "https://192.0.2.2/dns-query", via: Only}
  policy:
    - {match: corp.example, resolver: work}
`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(goneSubs("A", "B"))
	if err != nil || len(r.Gone) != 0 || r.DNSServerVia(r.DNS.Servers[0]) != "B" {
		t.Fatalf("with B: %v %+v", err, r)
	}
	r, err = p.Resolve(goneSubs("A"))
	if err != nil {
		t.Fatalf("B gone: %v", err)
	}
	if via := r.DNSServerVia(r.DNS.Servers[0]); via != PolicyReject {
		t.Errorf("work asks through %s", via)
	}
	if policies := r.DNSDetourPolicies(); !policies[PolicyReject] || policies[PolicyDirect] || policies["Proxy"] {
		t.Errorf("detours reach %v", policies)
	}
	i := slices.IndexFunc(r.Gone, func(g GoneRef) bool { return g.Where == GoneDNSServer })
	if i < 0 {
		t.Fatalf("not reported: %+v", r.Gone)
	}
	g := r.Gone[i]
	if g.Name != "work" || g.Policy != "B" || g.Using != PolicyReject {
		t.Errorf("gone %+v", g)
	}
	for _, text := range []string{g.Text(), g.Unknown()} {
		if !strings.Contains(text, `"B"`) || strings.Contains(text, "secret-path") {
			t.Errorf("text %q", text)
		}
	}
	if p.DNS.Servers[0].Via != "B" {
		t.Error("the profile was changed")
	}
}

// What names the tailnet while the built-in Tailscale is off is refused: it
// never falls back to the main group, where it would leave through a line.
func TestResolveTailnetIsNeverGone(t *testing.T) {
	for name, edit := range map[string][2]string{
		"rule":           {"SRC-IP-CIDR,192.168.1.50/32,B", "IP-CIDR,10.9.0.0/16,TAILNET"},
		"sub-rule":       {"DOMAIN,work.example,B", "DOMAIN,work.example,TAILNET"},
		"global":         {"global: B", "global: TAILNET"},
		"listener":       {"policy: B", "policy: TAILNET"},
		"group":          {"proxies: [B, A]", "proxies: [B, TAILNET]"},
		"via":            {"via: {A: B}", "via: {A: TAILNET}"},
		"network policy": {"select: {Pick: B}", "select: {Pick: TAILNET}"},
	} {
		t.Run(name, func(t *testing.T) {
			y := strings.Replace(goneBase, edit[0], edit[1], 1)
			if y == goneBase {
				t.Fatal("nothing replaced")
			}
			p, err := Parse([]byte(y))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Resolve(goneSubs("A", "B")); err == nil || !strings.Contains(err.Error(), "TAILNET") {
				t.Fatalf("accepted: %v", err)
			}
		})
	}
	// With the tailnet on, a rule may name it.
	p, err := Parse([]byte(strings.Replace(goneBase, "SRC-IP-CIDR,192.168.1.50/32,B", "IP-CIDR,10.9.0.0/16,TAILNET", 1) + "tailscale: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(goneSubs("A"))
	if err != nil || r.Rules[0].Policy != "TAILNET" {
		t.Fatalf("tailnet on: %v", err)
	}
}

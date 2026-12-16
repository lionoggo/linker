package profile

import (
	"errors"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

const tailnetBase = `
proxies:
  - uri: "trojan://pw@a.example.com:443#A"
tailscale: {}
`

func resolveTailnet(t *testing.T, y string, subs SubscriptionNodes) (*Resolved, error) {
	t.Helper()
	p, err := Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	return p.ResolveWith(subs, nil)
}

func TestTailscaleRoundTrip(t *testing.T) {
	p, err := Parse([]byte(`
tailscale:
  name: Home
  control_url: https://hs.example.com
  hostname: linker-mac
  ephemeral: true
  accept_routes: true
  accept_search_domain: true
  exit_node: nas
  exit_node_allow_lan_access: true
  advertise_routes: [192.168.1.0/24, "fd00::/64"]
  advertise_tags: ["tag:linker"]
  allow_local_ports: [8080]
  taildrop_dir: ~/Downloads/Taildrop
`))
	if err != nil {
		t.Fatal(err)
	}
	ts := p.Tailscale
	if ts == nil || ts.PolicyName() != "Home" || ts.ControlURL != "https://hs.example.com" || !ts.AcceptRoutes ||
		ts.ExitNode != "nas" || len(ts.AdvertiseRoutes) != 2 || ts.AllowLocalPorts[0] != 8080 || ts.TaildropDir != "~/Downloads/Taildrop" {
		t.Fatalf("parsed %+v", ts)
	}
	if errs := p.CheckTailscale(); errs != nil {
		t.Fatalf("valid block refused: %v", errs)
	}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	q, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if q.Tailscale.Hostname != "linker-mac" || !q.Tailscale.Ephemeral || !q.Tailscale.ExitNodeAllowLANAccess || q.Tailscale.AdvertiseTags[0] != "tag:linker" {
		t.Fatalf("round trip lost fields: %+v", q.Tailscale)
	}
	if len(q.Extra) != 0 {
		t.Fatalf("tailscale kept as an unknown key: %v", q.Extra)
	}
	if (&Profile{}).TailnetPolicy() != "" || Default().Tailscale != nil {
		t.Fatal("no tailnet unless the profile has one")
	}
}

func TestTailnetPolicyUses(t *testing.T) {
	r, err := resolveTailnet(t, tailnetBase+`
mode: global
global: TAILNET
groups:
  - {name: Pick, type: select, proxies: [A, TAILNET]}
via:
  A: TAILNET
dns:
  servers:
    - {name: corp, url: "https://100.100.1.1/dns-query", via: TAILNET}
rules:
  - IP-CIDR,10.0.0.0/8,TAILNET
  - MATCH,Pick
`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Chains["A"] != "TAILNET" {
		t.Fatalf("via TAILNET: chains %v", r.Chains)
	}
	if r.Rules[0].Policy != "TAILNET" || r.GlobalPolicy() != "TAILNET" {
		t.Fatalf("rules %v global %q", r.Rules, r.GlobalPolicy())
	}
	if g, _ := r.Group("Pick"); len(g.Members) != 2 || g.Members[1] != "TAILNET" {
		t.Fatalf("group %+v", g)
	}
}

func TestTailnetNameUnknownWithoutBlock(t *testing.T) {
	_, err := resolveTailnet(t, `
proxies:
  - uri: "trojan://pw@a.example.com:443#A"
rules:
  - IP-CIDR,100.64.0.0/10,TAILNET
`, nil)
	if err == nil || !strings.Contains(err.Error(), `unknown policy "TAILNET"`) {
		t.Fatalf("got %v", err)
	}
}

func TestTailnetNameClaims(t *testing.T) {
	cases := map[string]struct{ y, want string }{
		"proxy":    {"proxies:\n  - uri: \"trojan://pw@a.example.com:443#TAILNET\"\ntailscale: {}\n", `proxy "TAILNET": name already used by tailscale`},
		"group":    {tailnetBase + "groups: [{name: TAILNET, type: select, proxies: [A]}]\n", `group "TAILNET": name already used by tailscale`},
		"custom":   {"proxies:\n  - uri: \"trojan://pw@a.example.com:443#A\"\ntailscale: {name: A}\n", `proxy "A": name already used by tailscale`},
		"via key":  {tailnetBase + "via: {TAILNET: A}\n", "only nodes can go via"},
		"url-test": {tailnetBase + "groups: [{name: G, type: url-test, proxies: [A, TAILNET]}]\n", "only be in select groups"},
		"pick":     {tailnetBase + "groups: [{name: G, type: select, pick: speed, proxies: [A, TAILNET]}]\n", "only be in select groups"},
		"smart":    {tailnetBase + "groups: [{name: G, type: smart, proxies: [A, TAILNET]}]\n", "only be in select groups"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := resolveTailnet(t, c.y, nil)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

func TestTailnetSubscriptionNodeNamespaced(t *testing.T) {
	subs := func(name string) []node.Node {
		return []node.Node{{Name: "TAILNET", Type: node.TypeTrojan, Server: "s.example.com", Port: 443, Password: "pw"}}
	}
	r, err := resolveTailnet(t, tailnetBase+`
subscriptions:
  - {name: sub, url: "https://sub.example.com/x"}
`, subs)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Node("sub/TAILNET"); !ok {
		t.Fatalf("subscription node not namespaced: %v", r.Nodes)
	}
}

func TestCheckTailscaleRefuses(t *testing.T) {
	cases := map[string]struct {
		y           string
		field, code string
	}{
		"external mode":  {"tun_preserve_tailscale: true\ntailscale: {}", "tun_preserve_tailscale", TailscaleExternalMode},
		"name comma":     {"tailscale: {name: 'A,B'}", "name", TailscaleNameInvalid},
		"control scheme": {"tailscale: {control_url: 'ftp://hs.example.com'}", "control_url", TailscaleControlURL},
		"control user":   {"tailscale: {control_url: 'https://u:p@hs.example.com'}", "control_url", TailscaleControlURL},
		"hostname":       {"tailscale: {hostname: 'my mac'}", "hostname", TailscaleHostname},
		"exit both":      {"tailscale: {exit_node: nas, advertise_exit_node: true}", "exit_node", TailscaleExitConflict},
		"route":          {"tailscale: {advertise_routes: ['192.168.1.1/24']}", "advertise_routes", TailscaleRoute},
		"route junk":     {"tailscale: {advertise_routes: ['lan']}", "advertise_routes", TailscaleRoute},
		"default v4":     {"tailscale: {advertise_routes: ['0.0.0.0/0']}", "advertise_routes", TailscaleDefaultRoute},
		"default v6":     {"tailscale: {advertise_routes: ['::/0']}", "advertise_routes", TailscaleDefaultRoute},
		"tag":            {"tailscale: {advertise_tags: [linker]}", "advertise_tags", TailscaleTag},
		"port range":     {"tailscale: {allow_local_ports: [70000]}", "allow_local_ports", TailscalePort},
		"port twice":     {"tailscale: {allow_local_ports: [80, 80]}", "allow_local_ports", TailscalePort},
		"proxy port":     {"listen: 127.0.0.1:7890\ntailscale: {allow_local_ports: [7890]}", "allow_local_ports", TailscalePortReserved},
		"browser port":   {"tailscale: {allow_local_ports: [7891]}", "allow_local_ports", TailscalePortReserved},
		"taildrop":       {"tailscale: {taildrop_dir: Downloads}", "taildrop_dir", TailscaleTaildropDir},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, err := Parse([]byte(c.y))
			if err != nil {
				t.Fatal(err)
			}
			errs := p.CheckTailscale()
			if len(errs) != 1 || errs[0].Field != c.field || errs[0].Code != c.code {
				t.Fatalf("got %v, want one %s/%s", errs, c.field, c.code)
			}
			if _, err := p.Resolve(nil); err == nil {
				t.Fatal("Resolve accepted it")
			} else {
				var te *TailscaleError
				if !errors.As(err, &te) || te.Code != c.code {
					t.Fatalf("Resolve error %v does not carry the TailscaleError", err)
				}
			}
		})
	}
}

func TestNetworkPolicyPicksTailnetExitNode(t *testing.T) {
	y := `
tailscale: {}
network_policies:
  - name: office
    match: {ssid: [Office]}
    select: {TAILNET: exit-a}
`
	p, err := Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatalf("a network policy may pick the tailnet's exit node: %v", err)
	}
	p.Tailscale = nil
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), `no group "TAILNET"`) {
		t.Fatalf("without a tailnet: %v", err)
	}
}

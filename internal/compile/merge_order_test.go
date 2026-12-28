package compile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// The route rules start in a fixed order: who may use the open proxy
// ports, what tailnet peers may reach, public IPv6 refused, named
// resolvers, sniffing and the DNS hijack (core/singbox needs those two
// right after the resolvers); then the tailnet's own routes, Linker's own
// downloads and the profile's rules.
func TestRouteRuleOrder(t *testing.T) {
	opt := tailnetOptions()
	opt.Fetch = &FetchPort{Listen: "127.0.0.1:19998", Password: "pw"}
	opt.Self = []string{"/Applications/Linker.app/Contents/MacOS/Linker"}
	m := build(t, base+`tun: true
listen: 127.0.0.1:7890
allow_lan: true
ipv6: false
ipv6_allow_ula: true
tailscale: {}
listeners: [{name: game, type: socks, listen: "127.0.0.1:7901", policy: DIRECT}]
dns:
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: REJECT}]
  policy: [{match: "WILDCARD:*.work.test", resolver: work}]
rules: ["DOMAIN-SUFFIX,cn,DIRECT", "MATCH,Proxy"]
`, opt)
	rs := rules(m)
	steps := []struct {
		name string
		is   func(r map[string]any) bool
	}{
		{"LAN sources", func(r map[string]any) bool {
			return r["action"] == "reject" && strings.Contains(fmt.Sprint(r["rules"]), "source_ip_cidr")
		}},
		{"tailnet guard", func(r map[string]any) bool { return strings.Contains(fmt.Sprint(r["inbound"]), "TAILNET") }},
		{"IPv6 refusal", func(r map[string]any) bool { _, ok := isIPv6Reject(r); return ok }},
		{"named resolver", func(r map[string]any) bool {
			return r["action"] == "resolve" && r["server"] == TagDNSResolver+"work"
		}},
		{"sniff", func(r map[string]any) bool { return r["action"] == "sniff" }},
		{"DNS hijack", func(r map[string]any) bool { return r["action"] == "hijack-dns" }},
		{"tailnet names", func(r map[string]any) bool { return r["preferred_by"] != nil }},
		{"fetch port", func(r map[string]any) bool { return r["inbound"] == TagFetchIn }},
		{"listener", func(r map[string]any) bool {
			return strings.Contains(fmt.Sprint(r["inbound"]), profile.ListenerTag("game"))
		}},
		{"profile rule", func(r map[string]any) bool { return r["domain_suffix"] == "cn" }},
	}
	last := -1
	at := map[string]int{}
	for _, s := range steps {
		i := indexOf(rs, s.is)
		if i <= last {
			t.Fatalf("%s at %d, after the step before it at %d:\n%s", s.name, i, last, mustJSON(t, rs))
		}
		at[s.name], last = i, i
	}
	if at["LAN sources"] != 0 || at["DNS hijack"] != at["sniff"]+1 {
		t.Fatalf("order %v", at)
	}
	if r := rs[at["sniff"]-1]; r["action"] != "resolve" {
		t.Fatalf("sniffing does not follow the named resolver: %v", r)
	}
	// Peers of the tailnet reach none of Linker's own ports, the
	// listeners' and the download port included.
	own := mustJSON(t, rs[at["tailnet guard"]]["port"])
	for _, port := range []string{"7890", "7901", "19998"} {
		if !strings.Contains(own, port) {
			t.Errorf("tailnet peers may reach port %s: %s", port, own)
		}
	}
}

// The core knows ipv6_allow_ula by the refusal's first two conditions
// (core/singbox ula_dns.go), whatever else enhanced mode or a gateway adds.
func TestIPv6RefusalStartsWithItsTwoConditions(t *testing.T) {
	for name, y := range map[string]string{
		"enhanced mode": "tun: true\n",
		"gateway":       "gateway: {enabled: true, interfaces: [br-lan], exclude_mac: [\"aa:bb:cc:dd:ee:ff\"]}\n",
		"proxy only":    "",
	} {
		t.Run(name, func(t *testing.T) {
			m := build(t, base+y+"ipv6: false\nipv6_allow_ula: true\nrules: [\"MATCH,Proxy\"]\n",
				Options{Self: []string{"/usr/bin/linker"}, TUNDNS: "127.0.0.1:53"})
			if s := m["dns"].(map[string]any)["strategy"]; s != "prefer_ipv4" {
				t.Fatalf("strategy %v", s)
			}
			n := 0
			for _, r := range rules(m) {
				if !strings.Contains(fmt.Sprint(r["rules"]), "ip_is_private") {
					continue
				}
				n++
				subs := r["rules"].([]any)
				if r["type"] != "logical" || r["mode"] != "and" || r["action"] != "reject" || r["invert"] != nil ||
					mustJSON(t, subs[0]) != `{"ip_version":6}` || mustJSON(t, subs[1]) != `{"invert":true,"ip_is_private":true}` {
					t.Errorf("refusal %v", r)
				}
			}
			if n != 2 {
				t.Fatalf("%d refusals, want 2", n)
			}
		})
	}
}

// When the system refuses the interface its IPv6 address, ipv6_allow_ula
// becomes plain IPv6 off, as TUNIPv4Only builds it.
func TestWithoutTUNIPv6DropsULA(t *testing.T) {
	for _, tc := range []struct {
		name, y, strategy string
	}{
		{"ULA allowed", "ipv6: false\nipv6_allow_ula: true\n", "ipv4_only"},
		{"IPv6 on", "", "prefer_ipv4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := profile.Parse([]byte(base + "tun: true\n" + tc.y + "rules: [\"MATCH,Proxy\"]\n"))
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := SingBox(r, Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, ok, err := WithoutTUNIPv6(res.JSON())
			if err != nil || !ok {
				t.Fatalf("%v %v", ok, err)
			}
			if !strings.Contains(string(got), `"strategy":"`+tc.strategy+`"`) || strings.Contains(string(got), "reverse_mapping") {
				t.Fatalf("want %s: %s", tc.strategy, got)
			}
		})
	}
}

// With the built-in Tailscale a line on the tailnet dials through that
// node: no external Tailscale outbound, no unbound socket, and nothing left
// out of the TUN. A line behind another line stays behind it.
func TestTailnetLinesUseTheBuiltInTailscale(t *testing.T) {
	for _, platform := range []string{PlatformDarwin, PlatformWindows, PlatformLinux} {
		t.Run(platform, func(t *testing.T) {
			opt := tailnetOptions()
			// An old Helper's limits on external Tailscale do not matter here.
			opt.Platform, opt.NoUnboundDial = platform, true
			m := build(t, tailnetLineProfile+"tun: true\ntailscale: {name: corp}\n", opt)
			for _, line := range []string{"TS4", "TS6", "WG"} {
				d := dialer(t, m, line)
				if d["detour"] != "corp" || d["inet4_bind_address"] != nil || d["inet6_bind_address"] != nil {
					t.Errorf("%s: %v", line, d)
				}
			}
			if d := dialer(t, m, "HK"); d["detour"] != nil {
				t.Errorf("HK: %v", d)
			}
			if d := dialer(t, m, "Behind"); d["detour"] != "HK" {
				t.Errorf("Behind: %v", d)
			}
			if ex := tunInbound(t, m)["route_exclude_address"]; ex != nil {
				t.Errorf("left out of the TUN: %v", ex)
			}
			for _, o := range m["outbounds"].([]any) {
				if o.(map[string]any)["type"] == TypeTailscaleDirect {
					t.Errorf("an outbound for the Tailscale app: %v", o)
				}
			}
			// No detour comes back to where it started: the tailnet node
			// itself dials directly.
			next := map[string]string{}
			for _, key := range []string{"outbounds", "endpoints"} {
				for _, o := range m[key].([]any) {
					o := o.(map[string]any)
					via, _ := o["detour"].(string)
					next[o["tag"].(string)] = via
				}
			}
			if next["corp"] != "" {
				t.Errorf("the tailnet dials through %s", next["corp"])
			}
			for tag := range next {
				at := next[tag]
				for hops := 0; at != ""; hops++ {
					if at == tag || hops > len(next) {
						t.Fatalf("detour loop at %s: %v", tag, next)
					}
					at = next[at]
				}
			}
		})
	}
	// A WireGuard line with a peer off the tailnet cannot take the tailnet
	// for all of them: it dials directly, and says so.
	res, err := compileTailnet(t, strings.Replace(tailnetLineProfile, "peers: [{public_key: p}]",
		"peers: [{public_key: p}, {public_key: q, server: 203.0.113.9, port: 51820}]", 1)+"tailscale: {}\n", tailnetOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), `line "WG" has peers both on the tailnet and off it`) {
		t.Fatalf("no warning: %v", res.Warnings)
	}
}

// A named resolver whose line is gone from its subscription has REJECT as
// its detour: the config still builds, and its queries fail.
func TestGoneDNSViaCompilesToReject(t *testing.T) {
	p, err := profile.Parse([]byte(`subscriptions: [{name: S, url: "https://sub.example/s"}]
groups: [{name: Proxy, type: select, use: [S]}]
dns:
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: B}]
  policy: [{match: work.test, resolver: work}]
rules: ["MATCH,Proxy"]
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lines []string
		via   string
	}{{[]string{"A", "B"}, "B"}, {[]string{"A"}, profile.PolicyReject}} {
		r, err := p.Resolve(func(string) []node.Node {
			var out []node.Node
			for _, n := range tc.lines {
				out = append(out, node.Node{Name: n, Type: "socks", Server: "192.0.2.9", Port: 1080})
			}
			return out
		})
		if err != nil {
			t.Fatal(err)
		}
		res, err := SingBox(r, Options{})
		if err != nil {
			t.Fatal(err)
		}
		cfg := string(res.JSON())
		if !strings.Contains(cfg, `"detour": "`+tc.via+`"`) {
			t.Errorf("lines %v: no detour %s: %s", tc.lines, tc.via, cfg)
		}
		if block := strings.Contains(cfg, `"tag": "REJECT"`); block != (tc.via == profile.PolicyReject) {
			t.Errorf("lines %v: REJECT outbound %v", tc.lines, block)
		}
	}
}

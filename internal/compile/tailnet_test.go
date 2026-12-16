package compile

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func tailnetOptions() Options {
	return Options{Controller: "127.0.0.1:19190", Secret: "s",
		Tailnet: TailnetOptions{StateDir: "/state/tailnet", TaildropDir: "/home/me/Taildrop", ReservedPorts: []int{19090}}}
}

func compileTailnet(t *testing.T, y string, opt Options) (*Result, error) {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return SingBox(r, opt)
}

func endpointByType(m map[string]any, typ string) map[string]any {
	es, _ := m["endpoints"].([]any)
	for _, e := range es {
		if e.(map[string]any)["type"] == typ {
			return e.(map[string]any)
		}
	}
	return nil
}

// strs is toStrings that also takes a missing field.
func strs(v any) []string {
	if v == nil {
		return nil
	}
	return toStrings(v)
}

func indexOf(rs []map[string]any, match func(map[string]any) bool) int {
	return slices.IndexFunc(rs, match)
}

func TestTailnetEndpoint(t *testing.T) {
	opt := tailnetOptions()
	opt.Tailnet.AuthKey = "tskey-auth-x"
	m := build(t, base+`
tailscale:
  name: Home
  control_url: https://hs.example.com
  hostname: mac
  ephemeral: true
  accept_routes: true
  exit_node: nas
  exit_node_allow_lan_access: true
  advertise_routes: [192.168.7.0/24]
  advertise_tags: ["tag:a"]
`, opt)
	e := endpointByType(m, "tailscale")
	if e == nil {
		t.Fatalf("no tailscale endpoint: %v", m["endpoints"])
	}
	want := map[string]any{"tag": "Home", "state_directory": "/state/tailnet", "taildrop_directory": "/home/me/Taildrop",
		"auth_key": "tskey-auth-x", "control_url": "https://hs.example.com", "hostname": "mac", "ephemeral": true,
		"accept_routes": true, "exit_node": "nas", "exit_node_allow_lan_access": true}
	for k, v := range want {
		if e[k] != v {
			t.Errorf("%s = %v, want %v", k, e[k], v)
		}
	}
	if strs(e["advertise_routes"])[0] != "192.168.7.0/24" || strs(e["advertise_tags"])[0] != "tag:a" {
		t.Errorf("advertise: %v", e)
	}
	for _, k := range []string{"ssh_server", "system_interface", "relay_server_port", "listen_port", "detour"} {
		if _, ok := e[k]; ok {
			t.Errorf("unexpected field %s", k)
		}
	}

	// The live exit node choice replaces the profile's default; "" clears it.
	none := ""
	opt.Tailnet.ExitNode = &none
	m = build(t, base+"tailscale: {exit_node: nas, exit_node_allow_lan_access: true}\n", opt)
	if e := endpointByType(m, "tailscale"); e["exit_node"] != nil || e["exit_node_allow_lan_access"] != nil {
		t.Fatalf("cleared exit node still set: %v", e)
	}
}

func TestTailnetNeedsRuntimeFoldersAndDesktop(t *testing.T) {
	if _, err := compileTailnet(t, base+"tailscale: {}\n", Options{}); err == nil || !strings.Contains(err.Error(), "no state or Taildrop folder") {
		t.Fatalf("without folders: %v", err)
	}
	for _, platform := range []string{PlatformIOS, PlatformAndroid} {
		opt := tailnetOptions()
		opt.Platform = platform
		if _, err := compileTailnet(t, base+"tailscale: {}\n", opt); err == nil || !strings.Contains(err.Error(), "not available on phones") {
			t.Fatalf("%s: %v", platform, err)
		}
	}
	m := build(t, base, Options{})
	if endpointByType(m, "tailscale") != nil {
		t.Fatal("endpoint without a tailscale block")
	}
}

func TestTailnetGuardComesFirst(t *testing.T) {
	m := build(t, base+`
listen: 127.0.0.1:7890
browser_listen: 127.0.0.1:7891
socks_listen: 127.0.0.1:7892
tailscale: {allow_local_ports: [8080, 9000]}
rules: ["MATCH,Proxy"]
`, tailnetOptions())
	rs := rules(m)
	sniff := indexOf(rs, func(r map[string]any) bool { return r["action"] == "sniff" })
	if sniff != 4 {
		t.Fatalf("want four guard rules before sniffing, sniff at %d: %v", sniff, rs)
	}
	allow, loop, own := rs[0], rs[1], rs[2]
	if strs(allow["inbound"])[0] != "TAILNET" || allow["outbound"] != "DIRECT" || mustJSON(t, allow["port"]) != "[8080,9000]" ||
		!slices.Contains(strs(allow["ip_cidr"]), "127.0.0.0/8") {
		t.Fatalf("allowed ports rule %v", allow)
	}
	if loop["action"] != "reject" || !slices.Contains(strs(loop["ip_cidr"]), "::1/128") || loop["port"] != nil {
		t.Fatalf("loopback rule %v", loop)
	}
	if own["action"] != "reject" || mustJSON(t, own["port"]) != "[7890,7891,7892,19090,19190]" {
		t.Fatalf("own ports rule %v", own)
	}
	// Without advertising, nothing else from peers gets in.
	last := build(t, base+"tailscale: {}\n", tailnetOptions())
	rs = rules(last)
	sniff = indexOf(rs, func(r map[string]any) bool { return r["action"] == "sniff" })
	if r := rs[sniff-1]; r["action"] != "reject" || r["ip_cidr"] != nil || r["port"] != nil || strs(r["inbound"])[0] != "TAILNET" {
		t.Fatalf("catch-all guard %v", r)
	}
}

func TestTailnetAllowLocalPortsSkipsOwnPorts(t *testing.T) {
	// 19190 is the controller and 19090 a daemon port: the profile check
	// sees neither.
	res, err := compileTailnet(t, base+"tailscale: {allow_local_ports: [8080, 19190, 19090]}\n", tailnetOptions())
	if err != nil {
		t.Fatal(err)
	}
	allow := rules(res.Config)[0]
	if allow["action"] != "route" || mustJSON(t, allow["port"]) != "[8080]" {
		t.Fatalf("allowed ports rule %v", allow)
	}
	if w := strings.Join(res.Warnings, "\n"); !strings.Contains(w, "19190") || !strings.Contains(w, "19090") {
		t.Fatalf("warnings %q", w)
	}
}

func TestTailnetGuardWhenAdvertising(t *testing.T) {
	m := build(t, base+"tailscale: {advertise_routes: [192.168.7.0/24]}\n", tailnetOptions())
	rs := rules(m)
	sniff := indexOf(rs, func(r map[string]any) bool { return r["action"] == "sniff" })
	r := rs[sniff-1]
	if r["action"] != "reject" || r["invert"] != true || strs(r["ip_cidr"])[0] != "192.168.7.0/24" {
		t.Fatalf("subnet router guard %v", r)
	}
	m = build(t, base+"tailscale: {advertise_exit_node: true}\n", tailnetOptions())
	rs = rules(m)
	sniff = indexOf(rs, func(r map[string]any) bool { return r["action"] == "sniff" })
	for _, r := range rs[:sniff] {
		if r["ip_cidr"] == nil && r["port"] == nil {
			t.Fatalf("an exit node must let peers' other traffic through to the rules: %v", r)
		}
	}
}

func TestTailnetRoutesInEveryMode(t *testing.T) {
	for _, mode := range []string{"rule", "global", "direct"} {
		t.Run(mode, func(t *testing.T) {
			m := build(t, base+"mode: "+mode+"\ntailscale: {}\nrules: [\"DOMAIN-SUFFIX,example.com,Proxy\", \"MATCH,Proxy\"]\n", tailnetOptions())
			rs := rules(m)
			pref := indexOf(rs, func(r map[string]any) bool { return r["preferred_by"] != nil })
			cidr := indexOf(rs, func(r map[string]any) bool {
				return slices.Equal(strs(r["ip_cidr"]), TailnetRanges) && r["outbound"] == "TAILNET"
			})
			hijack := indexOf(rs, func(r map[string]any) bool { return r["action"] == "hijack-dns" })
			if pref < 0 || cidr < 0 || pref < hijack || rs[pref]["outbound"] != "TAILNET" || strs(rs[pref]["preferred_by"])[0] != "TAILNET" {
				t.Fatalf("tailnet rules missing or misplaced: %v", rs)
			}
			if mode == "rule" {
				user := indexOf(rs, func(r map[string]any) bool { return r["domain_suffix"] != nil })
				if user < cidr {
					t.Fatalf("tailnet rules must precede the profile's rules: %v", rs)
				}
			}
		})
	}
}

func TestTailnetDNS(t *testing.T) {
	opt := tailnetOptions()
	opt.Platform = PlatformDarwin
	opt.TUNDNS = "127.0.0.1:53"
	m := build(t, base+`
tun: true
dns:
  remote: ["https://dns.google/dns-query"]
  hosts: {router.lan: 192.168.1.1}
tailscale: {accept_search_domain: true}
`, opt)
	dns := m["dns"].(map[string]any)
	var server map[string]any
	for _, s := range dns["servers"].([]any) {
		if s.(map[string]any)["tag"] == TagDNSTailnet {
			server = s.(map[string]any)
		}
	}
	if server == nil || server["type"] != "tailscale" || server["endpoint"] != "TAILNET" || server["accept_search_domain"] != true || server["accept_default_resolvers"] != false {
		t.Fatalf("tailnet DNS server %v", server)
	}
	var rs []map[string]any
	for _, r := range dns["rules"].([]any) {
		rs = append(rs, r.(map[string]any))
	}
	hosts := indexOf(rs, func(r map[string]any) bool { return r["domain"] != nil })
	pref := indexOf(rs, func(r map[string]any) bool { return r["preferred_by"] != nil })
	peers := indexOf(rs, func(r map[string]any) bool { return r["inbound"] != nil })
	fake := indexOf(rs, func(r map[string]any) bool { return r["server"] == TagDNSFake && r["domain"] == nil })
	if pref < 0 || strs(rs[pref]["preferred_by"])[0] != TagDNSTailnet || rs[pref]["server"] != TagDNSTailnet || pref < hosts || pref > fake {
		t.Fatalf("MagicDNS rule must follow hosts and come before fake IPs: %v", rs)
	}
	if peers < 0 || peers != fake-1 || rs[peers]["server"] != TagDNSRemote || strs(rs[peers]["inbound"])[0] != "TAILNET" {
		t.Fatalf("peers' queries must get real answers right before fake IPs: %v", rs)
	}
	for _, r := range rs {
		if slices.Contains(strs(r["domain_suffix"]), "ts.net") && r["server"] == TagDNSTailnet {
			t.Fatal("all of ts.net must not go to this tailnet's resolver")
		}
	}
}

func TestTailnetViaAndGroups(t *testing.T) {
	m := build(t, `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Pick, type: select, proxies: [HK, TAILNET]}
via: {HK: TAILNET}
dns:
  servers:
    - {name: corp, url: "https://100.100.1.1/dns-query", via: TAILNET}
tailscale: {}
rules: ["MATCH,Pick"]
`, tailnetOptions())
	var hk, pick map[string]any
	for _, o := range m["outbounds"].([]any) {
		switch o.(map[string]any)["tag"] {
		case "HK":
			hk = o.(map[string]any)
		case "Pick":
			pick = o.(map[string]any)
		}
	}
	if hk["detour"] != "TAILNET" || !slices.Contains(strs(pick["outbounds"]), "TAILNET") {
		t.Fatalf("via/group: %v %v", hk, pick)
	}
	for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
		if s.(map[string]any)["tag"] == TagDNSResolver+"corp" && s.(map[string]any)["detour"] != "TAILNET" {
			t.Fatalf("resolver via tailnet: %v", s)
		}
	}
}

func TestTailnetWarnings(t *testing.T) {
	cases := map[string]struct{ y, want string }{
		"global":     {"mode: global\nglobal: TAILNET\ntailscale: {}\n", "no exit node"},
		"final":      {"tailscale: {}\nrules: [\"MATCH,TAILNET\"]\n", "no exit node"},
		"quad100":    {"tailscale: {}\ndns: {policy: [{match: ts.net, server: 100.100.100.100}]}\n", "100.100.100.100"},
		"ts.net":     {"tailscale: {}\nrules: [\"DOMAIN-SUFFIX,ts.net,DIRECT\", \"MATCH,DIRECT\"]\n", "other tailnets"},
		"no exit ok": {"mode: global\nglobal: TAILNET\ntailscale: {exit_node: nas}\n", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := compileTailnet(t, c.y, tailnetOptions())
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(res.Warnings, "\n")
			if c.want == "" && strings.Contains(joined, "exit node") || c.want != "" && !strings.Contains(joined, c.want) {
				t.Fatalf("warnings %q, want %q", res.Warnings, c.want)
			}
		})
	}
}

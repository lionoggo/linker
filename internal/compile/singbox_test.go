package compile

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func build(t *testing.T, y string, opt Options) map[string]any {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	// Round-trip through JSON so assertions see what sing-box will see.
	var m map[string]any
	if err := json.Unmarshal(res.JSON(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

const base = `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
`

func rules(m map[string]any) []map[string]any {
	var out []map[string]any
	for _, r := range m["route"].(map[string]any)["rules"].([]any) {
		out = append(out, r.(map[string]any))
	}
	return out
}

func TestResolveInsertedBeforeFirstIPRule(t *testing.T) {
	m := build(t, base+`rules:
  - DOMAIN-SUFFIX,a.com,Proxy
  - IP-CIDR,1.0.0.0/8,DIRECT,no-resolve
  - GEOIP,cn,DIRECT
  - IP-CIDR,2.0.0.0/8,Proxy
  - MATCH,Proxy
`, Options{})
	rs := rules(m)
	var actions []string
	for _, r := range rs {
		actions = append(actions, r["action"].(string))
	}
	got := strings.Join(actions, ",")
	want := "sniff,hijack-dns,route,route,resolve,route,route"
	if got != want {
		t.Fatalf("actions = %s, want %s", got, want)
	}
	if m["route"].(map[string]any)["final"] != "Proxy" {
		t.Fatal("final should be Proxy")
	}
}

func TestRejectAndFinalReject(t *testing.T) {
	m := build(t, base+`rules:
  - DOMAIN,ads.example.com,REJECT
  - MATCH,REJECT
`, Options{})
	rs := rules(m)
	if rs[2]["action"] != "reject" || rs[3]["action"] != "reject" {
		t.Fatalf("rules = %v", rs)
	}
	if m["route"].(map[string]any)["final"] != "DIRECT" {
		t.Fatal("final reject must compile to a trailing reject rule")
	}
}

func TestBrowserInboundOnlyWithInUserRules(t *testing.T) {
	m := build(t, base+"rules: [\"MATCH,Proxy\"]\n", Options{})
	if n := len(m["inbounds"].([]any)); n != 1 {
		t.Fatalf("inbounds = %d", n)
	}
	m = build(t, base+"rules: [\"IN-USER,work,Proxy\", \"IN-USER,home,DIRECT\", \"MATCH,DIRECT\"]\n", Options{})
	ins := m["inbounds"].([]any)
	if len(ins) != 2 {
		t.Fatalf("inbounds = %d", len(ins))
	}
	users := ins[1].(map[string]any)["users"].([]any)
	if len(users) != 2 {
		t.Fatalf("users = %v", users)
	}
}

func TestSelectedDefault(t *testing.T) {
	m := build(t, base+"rules: [\"MATCH,Proxy\"]\n", Options{Selected: map[string]string{"Proxy": "DIRECT"}})
	for _, o := range m["outbounds"].([]any) {
		ob := o.(map[string]any)
		if ob["tag"] == "Proxy" && ob["default"] != "DIRECT" {
			t.Fatalf("selector = %v", ob)
		}
	}
	// A stale selection (member no longer exists) is ignored.
	m = build(t, base+"rules: [\"MATCH,Proxy\"]\n", Options{Selected: map[string]string{"Proxy": "Gone"}})
	for _, o := range m["outbounds"].([]any) {
		ob := o.(map[string]any)
		if ob["tag"] == "Proxy" && ob["default"] != nil {
			t.Fatalf("stale default kept: %v", ob)
		}
	}
}

func TestDNSRemoteDetourAndDirectRules(t *testing.T) {
	m := build(t, base+`dns: {remote: ["https://dns.google/dns-query"], direct: ["223.5.5.5"]}
rules:
  - DOMAIN-SUFFIX,cn,DIRECT
  - MATCH,Proxy
`, Options{})
	dns := m["dns"].(map[string]any)
	servers := dns["servers"].([]any)
	remote := servers[1].(map[string]any)
	if remote["detour"] != "Proxy" || remote["domain_resolver"] != TagDNSDirect || remote["type"] != "https" {
		t.Fatalf("remote dns = %v", remote)
	}
	if dns["rules"].([]any)[0].(map[string]any)["domain_suffix"] != "cn" {
		t.Fatalf("dns rules = %v", dns["rules"])
	}
}

func TestModes(t *testing.T) {
	m := build(t, "mode: global\n"+base+"rules: [\"MATCH,DIRECT\"]\n", Options{})
	if m["route"].(map[string]any)["final"] != "Proxy" {
		t.Fatal("global mode should send everything to the first group")
	}
	m = build(t, "mode: direct\n"+base+"rules: [\"MATCH,Proxy\"]\n", Options{})
	if m["route"].(map[string]any)["final"] != "DIRECT" {
		t.Fatal("direct mode should end at DIRECT")
	}
	if len(m["dns"].(map[string]any)["servers"].([]any)) != 1 {
		t.Fatal("direct mode should not use remote DNS")
	}
}

// Fallback groups compile to Linker's own outbound, with their health
// check settings; with NoLinkerGroups (an old Helper) to url-test.
func TestFallbackGroups(t *testing.T) {
	y := `test_url: https://check.example.com/204
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
  - {name: F, type: fallback, proxies: [HK, DIRECT], interval: 1h, timeout: 2500}
  - {name: S, type: smart, proxies: [HK, DIRECT], interval: 1h, timeout: 2500}
rules: ["DOMAIN,s.example.com,S", "MATCH,F"]
`
	findTag := func(m map[string]any, tag string) map[string]any {
		for _, o := range m["outbounds"].([]any) {
			if o.(map[string]any)["tag"] == tag {
				return o.(map[string]any)
			}
		}
		t.Fatal("no " + tag)
		return nil
	}
	find := func(m map[string]any) map[string]any { return findTag(m, "F") }
	sm := findTag(build(t, y, Options{}), "S")
	if sm["type"] != TypeSmart || sm["url"] != "https://check.example.com/204" || sm["interval"] != "1h" || sm["timeout"] != "2500ms" ||
		fmt.Sprint(sm["outbounds"]) != "[HK DIRECT]" {
		t.Fatalf("smart: %v", sm)
	}
	if sm = findTag(build(t, y, Options{NoLinkerGroups: true}), "S"); sm["type"] != "urltest" || sm["idle_timeout"] != "1h" {
		t.Fatalf("smart for an old Helper: %v", sm)
	}
	f := find(build(t, y, Options{}))
	if f["type"] != TypeFallback || f["url"] != "https://check.example.com/204" || f["interval"] != "1h" || f["timeout"] != "2500ms" ||
		fmt.Sprint(f["outbounds"]) != "[HK DIRECT]" {
		t.Fatalf("fallback: %v", f)
	}
	f = find(build(t, y, Options{NoLinkerGroups: true}))
	if f["type"] != "urltest" || f["idle_timeout"] != "1h" {
		t.Fatalf("fallback for an old Helper: %v", f)
	}
}

func TestDNSServerForms(t *testing.T) {
	cases := map[string]string{
		"system":                     "local",
		"1.1.1.1":                    "udp",
		"tls://1.1.1.1":              "tls",
		"https://1.1.1.1/dns-query":  "https",
		"quic://dns.adguard-dns.com": "quic",
		"h3://dns.google/dns-query":  "h3",
		"tcp://8.8.8.8:5353":         "tcp",
	}
	for in, typ := range cases {
		s, err := dnsServer("t", in)
		if err != nil || s["type"] != typ {
			t.Errorf("%s: %v %v", in, s, err)
		}
	}
	if _, err := dnsServer("t", "sdns://abc"); err == nil {
		t.Error("expected error for unsupported scheme")
	}
}

func TestFakeIPInEnhancedMode(t *testing.T) {
	y := base + `tun: true
dns: {remote: ["https://dns.google/dns-query"], direct: ["223.5.5.5"]}
rules:
  - DOMAIN-SUFFIX,cn,DIRECT
  - MATCH,Proxy
`
	m := build(t, y, Options{CacheFile: "/tmp/c.db"})
	dns := m["dns"].(map[string]any)
	var fake map[string]any
	for _, s := range dns["servers"].([]any) {
		if s.(map[string]any)["type"] == "fakeip" {
			fake = s.(map[string]any)
		}
	}
	if fake == nil || fake["inet4_range"] != FakeIPv4 || fake["inet6_range"] != FakeIPv6 {
		t.Fatalf("fakeip server: %v", dns["servers"])
	}
	rs := dns["rules"].([]any)
	first, last := rs[0].(map[string]any), rs[len(rs)-1].(map[string]any)
	if first["server"] != TagDNSDirect || !strings.Contains(strings.Join(toStrings(first["domain_suffix"]), ","), "ts.net") {
		t.Fatalf("local names should come first and stay real: %v", first)
	}
	if rs[1].(map[string]any)["domain_suffix"] != "cn" {
		t.Fatalf("direct domains keep real answers before the fake rule: %v", rs)
	}
	if last["server"] != TagDNSFake || last["rewrite_ttl"] != float64(fakeIPTTL) {
		t.Fatalf("fake rule last: %v", last)
	}
	if m["experimental"].(map[string]any)["cache_file"].(map[string]any)["store_fakeip"] != true {
		t.Fatal("fake-IP mappings should be stored")
	}
	// IPv4-only systems get an IPv4 range only.
	m = build(t, y, Options{TUNIPv4Only: true})
	for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
		if s.(map[string]any)["type"] == "fakeip" && s.(map[string]any)["inet6_range"] != nil {
			t.Fatal("no IPv6 fake range without IPv6")
		}
	}
	// Off when asked, outside enhanced mode, and in direct mode.
	for name, y2 := range map[string]string{
		"fake_ip false": strings.Replace(y, "tun: true", "tun: true\nfake_ip: false", 1),
		"no tun":        strings.Replace(y, "tun: true\n", "", 1),
		"direct mode":   "mode: direct\n" + y,
	} {
		m := build(t, y2, Options{})
		if strings.Contains(mustJSON(t, m["dns"]), "fakeip") {
			t.Errorf("%s: fakeip present", name)
		}
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLogicalRulesCompile(t *testing.T) {
	p := profile.Default()
	p.Rules = []string{
		"AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT",
		"NOT,((OR,((PROCESS-NAME,curl),(IP-CIDR,10.0.0.0/8)))),DIRECT",
		"MATCH,DIRECT",
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := SingBox(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(out.Config["route"])
	s := string(b)
	for _, want := range []string{
		`{"action":"reject","mode":"and","rules":[{"domain_suffix":"example.com"},{"network":"udp"}],"type":"logical"}`,
		`"invert":true,"mode":"or","outbound":"DIRECT","rules":[{"process_name":"curl"},{"ip_cidr":"10.0.0.0/8"}]`,
		`{"action":"resolve"}`,
		`"find_process":true`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("route lacks %s:\n%s", want, s)
		}
	}
}

func TestTailscaleBypassIsExplicitAndTUNScoped(t *testing.T) {
	for _, mode := range []string{"rule", "global", "direct"} {
		m := build(t, base+"tun: true\ntun_preserve_tailscale: true\nmode: "+mode+"\nrules:\n  - MATCH,Proxy\n", Options{})
		found := false
		for _, v := range m["inbounds"].([]any) {
			in := v.(map[string]any)
			if in["type"] == "tun" {
				if !strings.Contains(fmt.Sprint(in["route_exclude_address"]), "100.64.0.0/10") {
					t.Fatal(in)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("missing TUN")
		}
		matched := false
		for _, r := range rules(m) {
			if _, ok := r["process_name"]; ok {
				if r["inbound"] != "tun-in" || r["outbound"] != "DIRECT" {
					t.Fatal(r)
				}
				matched = true
			}
		}
		if !matched {
			t.Fatal("no Tailscale underlay bypass")
		}
	}
	for _, extra := range []string{"tun: true\n", "tun_preserve_tailscale: true\n"} {
		m := build(t, base+extra, Options{})
		b, _ := json.Marshal(m)
		if strings.Contains(string(b), "route_exclude_address") || strings.Contains(string(b), "IPNExtension") {
			t.Fatal("bypass escaped explicit enhanced-mode opt-in")
		}
	}
}

// With Fake IP, IP rules decide by the direct resolver's answer in DNS,
// and the route has no resolve step (it would hand the proxy the local,
// possibly poisoned, address instead of the name).
func TestFakeIPWithIPRules(t *testing.T) {
	y := base + `tun: true
rules:
  - DOMAIN-SUFFIX,cn,DIRECT
  - GEOIP,CN,DIRECT
  - IP-CIDR,10.0.0.0/8,DIRECT
  - IP-CIDR,203.0.113.0/24,Proxy,no-resolve
  - MATCH,Proxy
`
	m := build(t, y, Options{})
	b, _ := json.Marshal(m["dns"])
	s := string(b)
	for _, want := range []string{
		`{"action":"evaluate","query_type":["A","AAAA"],"server":"dns-direct"}`,
		`{"action":"respond","match_response":true,"rule_set":"geoip-cn"}`,
		`{"action":"respond","ip_cidr":"10.0.0.0/8","match_response":true}`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("dns lacks %s:\n%s", want, s)
		}
	}
	if strings.Contains(s, "203.0.113.0/24") {
		t.Error("a no-resolve IP rule needs no DNS check")
	}
	if r, _ := json.Marshal(m["route"]); strings.Contains(string(r), `"action":"resolve"`) {
		t.Errorf("route resolves domains in Fake IP mode:\n%s", r)
	}
	// Without Fake IP the Surge-style resolve step stays.
	m = build(t, strings.Replace(y, "tun: true", "tun: true\nfake_ip: false", 1), Options{})
	if r, _ := json.Marshal(m["route"]); !strings.Contains(string(r), `"action":"resolve"`) {
		t.Errorf("no resolve step without Fake IP:\n%s", r)
	}
}

func TestLoadBalanceAndChains(t *testing.T) {
	y := `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - uri: "trojan://pw@jp.example.com:443#JP"
  - {name: Home, type: socks, server: 10.0.0.1, port: 1080}
groups:
  - {name: LB, type: load-balance, strategy: consistent-hashing, proxies: [HK, JP], interval: 5m}
  - {name: RR, type: load-balance, proxies: [HK, JP]}
via:
  Home: LB
rules:
  - MATCH,RR
`
	obs := func(m map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for _, o := range m["outbounds"].([]any) {
			ob := o.(map[string]any)
			out[ob["tag"].(string)] = ob
		}
		return out
	}
	o := obs(build(t, y, Options{}))
	if o["LB"]["type"] != TypeLoadBalance || o["LB"]["strategy"] != StrategyConsistentHashing || o["LB"]["interval"] != "5m" || o["LB"]["url"] == nil {
		t.Fatalf("LB %v", o["LB"])
	}
	if o["RR"]["strategy"] != StrategyRoundRobin {
		t.Fatalf("RR %v", o["RR"])
	}
	if o["Home"]["detour"] != "LB" || o["HK"]["detour"] != nil {
		t.Fatalf("detour: Home %v, HK %v", o["Home"]["detour"], o["HK"]["detour"])
	}
	o = obs(build(t, y, Options{NoLinkerGroups: true}))
	if o["LB"]["type"] != "urltest" || o["LB"]["strategy"] != nil {
		t.Fatalf("old helper: %v", o["LB"])
	}
}

func TestGatewayInbounds(t *testing.T) {
	m := build(t, base+`gateway: {enabled: true, interfaces: [br-lan, wlan0], exclude_mac: ["aa:bb:cc:dd:ee:ff"], dns_listen: "0.0.0.0:1053"}
dns: {direct: [system], remote: ["https://1.1.1.1/dns-query"]}
rules:
  - MATCH,Proxy
`, Options{})
	var tun, dnsIn map[string]any
	for _, in := range m["inbounds"].([]any) {
		in := in.(map[string]any)
		switch in["tag"] {
		case TagTUNIn:
			tun = in
		case TagDNSIn:
			dnsIn = in
		}
	}
	if tun == nil || tun["auto_redirect"] != true || tun["stack"] != "system" || tun["strict_route"] != nil {
		t.Fatalf("tun %v", tun)
	}
	if fmt.Sprint(tun["include_interface"]) != "[br-lan wlan0]" {
		t.Fatalf("tun interfaces %v", tun)
	}
	if m["route"].(map[string]any)["find_neighbor"] != true {
		t.Fatal("find_neighbor off")
	}
	if dnsIn == nil || dnsIn["listen"] != "0.0.0.0" || dnsIn["listen_port"] != float64(1053) {
		t.Fatalf("dns inbound %v", dnsIn)
	}
	hijack, excluded := false, false
	for _, r := range rules(m) {
		if r["inbound"] == TagDNSIn && r["action"] == "hijack-dns" {
			hijack = true
		}
		if fmt.Sprint(r["source_mac_address"]) == "[aa:bb:cc:dd:ee:ff]" && r["outbound"] == "DIRECT" {
			excluded = true
		}
	}
	if !excluded {
		t.Fatal("exclude_mac is not a DIRECT rule")
	}
	if !hijack {
		t.Fatal("no hijack-dns for the LAN DNS listener")
	}
	dns := m["dns"].(map[string]any)
	servers := map[string]string{}
	for _, s := range dns["servers"].([]any) {
		s := s.(map[string]any)
		servers[s["tag"].(string)] = s["type"].(string)
	}
	// The router's own resolver is dnsmasq, which forwards to Linker:
	// asking "system" would loop.
	if servers[TagDNSDirect] != "dhcp" || servers[TagDNSFake] != "fakeip" {
		t.Fatalf("dns servers %v", servers)
	}
}

// GeoIP / GeoSite rule sets come from Linker's copy when it has one (the
// core reloads the file in place), else the core downloads them; either
// way the result lists them so the daemon can keep copies.
func TestGeoRuleSetsLocalCopy(t *testing.T) {
	y := "mode: rule\nlisten: 127.0.0.1:7890\nrules:\n  - GEOIP,CN,DIRECT\n  - MATCH,DIRECT\n"
	p, err := profile.Parse([]byte(y))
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
	if len(res.GeoSets) == 0 || res.GeoSets[0].Tag != "geoip-cn" || !strings.HasSuffix(res.GeoSets[0].URL, "geoip-cn.srs") {
		t.Fatalf("geo sets: %+v", res.GeoSets)
	}
	if js := string(res.JSON()); !strings.Contains(js, `"tag": "geoip-cn"`) || !strings.Contains(js, `"type": "remote"`) {
		t.Fatalf("without a copy the core downloads it:\n%s", js)
	}
	res, err = SingBox(r, Options{RuleSetFiles: map[string]LocalRuleSet{profile.GeoRuleSetName("geoip-cn"): {Path: "/data/geoip-cn.srs", Format: "binary"}}})
	if err != nil {
		t.Fatal(err)
	}
	js := string(res.JSON())
	if !strings.Contains(js, `"path": "/data/geoip-cn.srs"`) || strings.Contains(js, "sing-geoip/rule-set/geoip-cn.srs") {
		t.Fatalf("with a copy the core loads it:\n%s", js)
	}
	if len(res.GeoSets) == 0 || res.GeoSets[0].Tag != "geoip-cn" {
		t.Fatalf("geo sets with a copy: %+v", res.GeoSets)
	}
}

// Extra SOCKS-only and HTTP-only ports: their own inbounds, open to the
// LAN with allow_lan like the main one; no two ports share a number.
func TestExtraProxyPorts(t *testing.T) {
	inbound := func(m map[string]any, tag string) map[string]any {
		for _, in := range m["inbounds"].([]any) {
			if in := in.(map[string]any); in["tag"] == tag {
				return in
			}
		}
		return nil
	}
	m := build(t, base+"socks_listen: 127.0.0.1:7892\nhttp_listen: 127.0.0.1:7893\nrules: [\"MATCH,Proxy\"]\n", Options{})
	socks, h := inbound(m, TagSOCKSIn), inbound(m, TagHTTPIn)
	if socks == nil || socks["type"] != "socks" || socks["listen"] != "127.0.0.1" || socks["listen_port"] != float64(7892) {
		t.Fatalf("socks %v", socks)
	}
	if h == nil || h["type"] != "http" || h["listen_port"] != float64(7893) {
		t.Fatalf("http %v", h)
	}
	m = build(t, base+"http_listen: \":7893\"\nrules: [\"MATCH,Proxy\"]\n", Options{})
	if in := inbound(m, TagHTTPIn); in["listen"] != "127.0.0.1" {
		t.Fatalf("empty host: %v", in)
	}
	m = build(t, base+"allow_lan: true\nsocks_listen: 0.0.0.0:7892\nrules: [\"MATCH,Proxy\"]\n", Options{})
	if in := inbound(m, TagSOCKSIn); in["listen"] != "::" {
		t.Fatalf("allow_lan: %v", in)
	}
	// A phone has no local ports.
	m = build(t, base+"socks_listen: 127.0.0.1:7892\nhttp_listen: 127.0.0.1:7893\nrules: [\"MATCH,Proxy\"]\n", Options{Platform: PlatformIOS})
	if inbound(m, TagSOCKSIn) != nil || inbound(m, TagHTTPIn) != nil {
		t.Fatal("ports on a phone")
	}
	for _, y := range []string{
		"listen: 127.0.0.1:7890\nsocks_listen: 0.0.0.0:7890\n",
		"socks_listen: 127.0.0.1:7892\nhttp_listen: 127.0.0.1:7892\n",
		"http_listen: 7893\n",
		"socks_listen: 0.0.0.0:7892\n",
		"http_listen: 192.168.1.5:7893\n",
		"socks_listen: 127.0.0.1:7892\nbrowser_listen: 127.0.0.1:7892\nrules: [\"IN-USER,work,Proxy\", \"MATCH,Proxy\"]\n",
	} {
		p, err := profile.Parse([]byte(base + y))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SingBox(r, Options{}); err == nil {
			t.Errorf("accepted:\n%s", y)
		}
	}
}

func tunInbound(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	for _, in := range m["inbounds"].([]any) {
		if in := in.(map[string]any); in["tag"] == TagTUNIn {
			return in
		}
	}
	t.Fatal("no tun inbound")
	return nil
}

// isIPv6Reject: the rule refusing public IPv6 (IPv6 off).
func isIPv6Reject(r map[string]any) bool {
	sub, _ := r["rules"].([]any)
	return r["type"] == "logical" && r["mode"] == "and" && r["action"] == "reject" && len(sub) == 2 &&
		sub[0].(map[string]any)["ip_version"] == float64(6) &&
		sub[1].(map[string]any)["ip_is_private"] == true && sub[1].(map[string]any)["invert"] == true
}

// IPv6 off: names resolve to IPv4 only; connections to public IPv6 are
// refused right after DNS hijacking (and the gateway's devices left
// alone), ahead of every other rule: never sent direct. Private and ULA
// IPv6 go by the rules. Enhanced mode keeps its IPv6 address so IPv6
// cannot go around the interface; fake IPs have no IPv6 range. Phones
// have no IPv6 switch: the setting does not apply there.
func TestIPv6Off(t *testing.T) {
	for _, c := range []struct {
		name string
		y    string
		opt  Options
	}{
		{"desktop", "", Options{}},
		{"tun", "tun: true\n", Options{TUNDNS: "127.0.0.1:53"}},
		{"gateway", "gateway: {enabled: true, interfaces: [br-lan], exclude_mac: [\"aa:bb:cc:dd:ee:ff\"]}\n", Options{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := build(t, base+c.y+"ipv6: false\nrules: [\"DOMAIN-SUFFIX,cn,DIRECT\", \"MATCH,Proxy\"]\n", c.opt)
			if s := m["dns"].(map[string]any)["strategy"]; s != "ipv4_only" {
				t.Fatalf("strategy %v", s)
			}
			rs := rules(m)
			at := -1
			for i, r := range rs {
				if r["ip_version"] != nil {
					t.Fatalf("a plain ip_version rule refuses private IPv6 too: %v", r)
				}
				if isIPv6Reject(r) {
					at = i
					break
				}
			}
			if at < 0 {
				t.Fatal("no IPv6 reject rule")
			}
			for _, r := range rs[:at] {
				if r["action"] != "sniff" && r["action"] != "hijack-dns" && r["source_mac_address"] == nil {
					t.Fatalf("rule before the IPv6 reject: %v", r)
				}
			}
			if c.name == "gateway" && rs[at-1]["source_mac_address"] == nil {
				t.Fatalf("the devices left alone come after the IPv6 reject: %v", rs[:at+1])
			}
			if c.name != "desktop" {
				tun := tunInbound(t, m)
				if !strings.Contains(fmt.Sprint(tun["address"]), "fdfe:") && c.name == "tun" {
					t.Fatalf("the TUN lost its IPv6 address: %v", tun["address"])
				}
				for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
					if s := s.(map[string]any); s["type"] == "fakeip" && s["inet6_range"] != nil {
						t.Fatalf("fake IPv6 range: %v", s)
					}
				}
			}
		})
	}
	// ipv6: true as before; and on a phone ipv6: false does nothing.
	for _, c := range []struct {
		y   string
		opt Options
	}{{"ipv6: true\n", Options{}}, {"ipv6: false\n", Options{Platform: PlatformIOS}}, {"ipv6: false\n", Options{Platform: PlatformAndroid}}} {
		m := build(t, base+c.y+"rules: [\"MATCH,Proxy\"]\n", c.opt)
		if m["dns"].(map[string]any)["strategy"] != "prefer_ipv4" {
			t.Fatalf("%q %s: strategy changed", c.y, c.opt.Platform)
		}
		for _, r := range rules(m) {
			if isIPv6Reject(r) {
				t.Fatalf("%q %s: IPv6 refused", c.y, c.opt.Platform)
			}
		}
	}
}

// IPv6AllowULA keeps non-public IPv6 while IPv6 stays off: DNS asks for
// both families (the core filters public AAAA answers), the public IPv6
// reject rule stays, the TUN keeps its IPv6 address and exclusions, and
// Fake IPv6 is off so AAAA answers stay real (a fake IPv6 would hide a
// direct or ULA destination from IP rules, and fc00::/18 overlaps ULA).
func TestIPv6AllowULA(t *testing.T) {
	y := base + `tun: true
tun_preserve_tailscale: true
ipv6: false
ipv6_allow_ula: true
rules:
  - DOMAIN-SUFFIX,cn,DIRECT
  - MATCH,Proxy
`
	m := build(t, y, Options{})
	dns := m["dns"].(map[string]any)
	if dns["strategy"] != "prefer_ipv4" {
		t.Fatalf("strategy %v", dns["strategy"])
	}
	if dns["reverse_mapping"] != true {
		t.Fatal("domain rules would not apply to connections to a real ULA")
	}
	reject := false
	for _, r := range rules(m) {
		if isIPv6Reject(r) {
			reject = true
			break
		}
	}
	if !reject {
		t.Fatal("public IPv6 reject rule is missing")
	}
	tun := tunInbound(t, m)
	if got := fmt.Sprint(tun["route_exclude_address"]); got != "[100.64.0.0/10 fd7a:115c:a1e0::/48]" {
		t.Fatalf("TUN exclusions changed: %v", tun["route_exclude_address"])
	}
	if !strings.Contains(fmt.Sprint(tun["address"]), "fdfe:") {
		t.Fatalf("the TUN lost its IPv6 address: %v", tun["address"])
	}
	var fake map[string]any
	for _, s := range dns["servers"].([]any) {
		if s := s.(map[string]any); s["type"] == "fakeip" {
			fake = s
		}
	}
	if fake == nil || fake["inet6_range"] != nil {
		t.Fatalf("Fake IPv6 must be off with ipv6_allow_ula: %v", dns["servers"])
	}
	rs := dns["rules"].([]any)
	last := rs[len(rs)-1].(map[string]any)
	if last["server"] != TagDNSFake || fmt.Sprint(last["query_type"]) != "[A]" {
		t.Fatalf("the fake rule should answer A only: %v", last)
	}

	// A proxy-only desktop (no TUN) with IPv6 off on the system compiles:
	// only enhanced mode needs an IPv6 address on its interface.
	m = build(t, strings.Replace(y, "tun: true\n", "", 1), Options{TUNIPv4Only: true})
	if m["dns"].(map[string]any)["strategy"] != "prefer_ipv4" {
		t.Fatal("proxy-only strategy changed")
	}

	// IPv6 on: the switch has no extra effect (and changes nothing).
	m = build(t, strings.Replace(y, "ipv6: false", "ipv6: true", 1), Options{})
	if m["dns"].(map[string]any)["strategy"] != "prefer_ipv4" {
		t.Fatal("strategy changed with IPv6 on")
	}
	for _, r := range rules(m) {
		if isIPv6Reject(r) {
			t.Fatal("public IPv6 refused with IPv6 on")
		}
	}

	// IPv6 off without the switch keeps the old strict IPv4-only behavior.
	m = build(t, strings.Replace(y, "ipv6_allow_ula: true", "ipv6_allow_ula: false", 1), Options{})
	if m["dns"].(map[string]any)["strategy"] != "ipv4_only" {
		t.Fatal("strict IPv4-only changed")
	}
	if m["dns"].(map[string]any)["reverse_mapping"] != nil {
		t.Fatal("reverse mapping without ipv6_allow_ula")
	}
	for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
		if s := s.(map[string]any); s["type"] == "fakeip" && s["inet6_range"] != nil {
			t.Fatal("fake IPv6 range with the switch off")
		}
	}

	// Phones have no IPv6 switch: the field does nothing there.
	m = build(t, y, Options{Platform: PlatformIOS})
	if m["dns"].(map[string]any)["strategy"] != "prefer_ipv4" {
		t.Fatal("phone strategy changed")
	}
	for _, r := range rules(m) {
		if isIPv6Reject(r) {
			t.Fatal("phone refuses public IPv6")
		}
	}

	// Without IPv6 on the enhanced-mode interface there is none to allow:
	// the core still starts, as with plain IPv6 off, and says so.
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{TUNIPv4Only: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "ipv6_allow_ula has no effect") {
		t.Fatalf("no warning: %v", res.Warnings)
	}
	d := build(t, y, Options{TUNIPv4Only: true})["dns"].(map[string]any)
	if d["strategy"] != "ipv4_only" || d["reverse_mapping"] != nil {
		t.Fatalf("not plain IPv6 off without IPv6 on the TUN: %v", d)
	}
}

// Enhanced mode's stack, MTU and strict route; phones and the gateway
// keep their own; bad values are refused.
func TestTUNOptions(t *testing.T) {
	m := build(t, base+"tun: true\ntun_stack: gvisor\ntun_mtu: 1500\ntun_strict_route: false\nrules: [\"MATCH,Proxy\"]\n", Options{})
	tun := tunInbound(t, m)
	if tun["stack"] != "gvisor" || tun["mtu"] != float64(1500) || tun["strict_route"] != false {
		t.Fatalf("tun %v", tun)
	}
	m = build(t, base+"tun_stack: system\ntun_mtu: 1500\nrules: [\"MATCH,Proxy\"]\n", Options{Platform: PlatformAndroid})
	if tun := tunInbound(t, m); tun["stack"] != "mixed" || tun["mtu"] != nil {
		t.Fatalf("phone tun %v", tun)
	}
	m = build(t, base+"tun_stack: gvisor\ntun_mtu: 1500\ngateway: {enabled: true, interfaces: [br-lan]}\nrules: [\"MATCH,Proxy\"]\n", Options{})
	if tun := tunInbound(t, m); tun["stack"] != "system" || tun["mtu"] != nil {
		t.Fatalf("gateway tun %v", tun)
	}
	for _, y := range []string{"tun_stack: lwip\n", "tun_mtu: 1000\n", "tun_mtu: 9001\n"} {
		p, err := profile.Parse([]byte(base + "tun: true\n" + y))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SingBox(r, Options{}); err == nil {
			t.Errorf("accepted %s", y)
		}
	}
}

// publicIPv4 lists exactly the public IPv4 space.
func TestPublicIPv4Ranges(t *testing.T) {
	var ps []netip.Prefix
	for _, s := range publicIPv4 {
		ps = append(ps, netip.MustParsePrefix(s).Masked())
		if ps[len(ps)-1].String() != s {
			t.Errorf("%s is not a network address", s)
		}
	}
	for a := 1; a < 240; a++ {
		for b := 0; b < 256; b++ {
			// 172.16.0.0/12 and 100.64.0.0/10 are the finest edges: a /16
			// step sees them all.
			ip := netip.AddrFrom4([4]byte{byte(a), byte(b), 1, 1})
			want := profile.IsPublicIPv4(ip)
			n := 0
			for _, p := range ps {
				if p.Contains(ip) {
					n++
				}
			}
			if (n == 1) != want || n > 1 {
				t.Fatalf("%s is in %d ranges, public %v", ip, n, want)
			}
		}
	}
}

// A name with a public IPv4 address and a ULA loses the ULA right after every
// lookup, before any rule sees its addresses, whatever the rules are; only
// with ipv6_allow_ula.
func TestDropMixedULA(t *testing.T) {
	const on = "ipv6: false\nipv6_allow_ula: true\n"
	const hosts = "dns:\n  hosts: {nas.test: [203.0.113.10, \"fd12::1\"]}\n"
	const named = "dns:\n  servers: [{name: work, url: \"https://192.0.2.1/dns-query\", via: REJECT}]\n  policy: [{match: work.test, resolver: work}]\n"
	const tail = "rules:\n  - GEOIP,private,DIRECT\n  - MATCH,Proxy\n"
	for _, tc := range []struct {
		name, y string
		want    int
	}{
		{"IP rule", on + tail, 1},
		{"hosts", on + hosts + tail, 2},
		{"named resolver", on + named + tail, 2},
		{"named resolver, Fake IP", "tun: true\n" + on + named + tail, 1},
		{"no lookup", on + "rules:\n  - DOMAIN-SUFFIX,cn,DIRECT\n  - MATCH,Proxy\n", 0},
		{"strict", "ipv6: false\n" + hosts + tail, 0},
		{"IPv6 on", "ipv6_allow_ula: true\n" + hosts + tail, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := rules(build(t, base+tc.y, Options{}))
			n := 0
			for i, r := range rs {
				if r["strategy"] != "ipv4_only" {
					continue
				}
				n++
				if prev := rs[i-1]; prev["action"] != "resolve" || prev["server"] != r["server"] {
					t.Errorf("rule %d does not follow its lookup: %v after %v", i, r, prev)
				}
			}
			if n != tc.want {
				t.Errorf("%d IPv4-only lookups, want %d: %s", n, tc.want, mustJSON(t, rs))
			}
		})
	}
}

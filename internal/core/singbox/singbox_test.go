package singbox

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/chenhg5/linker/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helper"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
	"github.com/chenhg5/linker/internal/ruleset"
	"net/netip"
)

func freePort(t *testing.T) int { return testutil.FreePort(t) }

func compileProfile(t *testing.T, y string, opt compile.Options) []byte {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	return res.JSON()
}

// TestCheckDefaultAndRichProfiles makes sure every construct the compiler
// emits is accepted by the embedded sing-box version.
func TestCheckDefaultAndRichProfiles(t *testing.T) {
	helperHome := t.TempDir()
	c := New()
	checkHelper := func(config []byte) {
		t.Helper()
		filtered, err := helper.Sanitize(config, helperHome, t.TempDir())
		if err != nil {
			t.Fatal("compiler output rejected by Helper policy:", err)
		}
		if err := c.Check(filtered); err != nil {
			t.Fatal("Helper-filtered compiler output rejected by core:", err)
		}
	}
	for _, r := range region.All {
		def, err := profile.DefaultFor(r.ID).Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := compile.SingBox(def, compile.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Check(res.JSON()); err != nil {
			t.Fatalf("default profile for %s: %v\n%s", r.ID, err, res.JSON())
		}
		checkHelper(res.JSON())
	}
	rich := `
mode: rule
listen: 127.0.0.1:17890
browser_listen: 127.0.0.1:17891
socks_listen: 127.0.0.1:17892
http_listen: 127.0.0.1:17893
dns:
  remote: ["https://dns.google/dns-query"]
  proxy_server: ["tls://223.5.5.5"]
  direct: ["223.5.5.5"]
  hosts:
    router.lan: 192.168.1.1
    "*.dev.test": [127.0.0.1, "::1"]
    "+.both.test": 10.0.0.9
    v6.test: "fd00::6"
    old.example.com: new.example.com
    chain.test: router.lan
  servers:
    - {name: test-doh, url: "https://192.0.2.25/dns-query", via: DNS Selector}
    - {name: test-dot, url: "tls://192.0.2.25", via: DNS Selector}
    - {name: test-doq, url: "quic://192.0.2.25", via: DNS Selector}
    - {name: test-h3, url: "h3://192.0.2.25", via: DNS Selector}
    - {name: test-udp, url: "udp://192.0.2.25", via: DNS Selector}
    - {name: test-tcp, url: "tcp://192.0.2.25", via: DNS Selector}
    - {name: test-direct, url: "https://192.0.2.25", via: DIRECT}
  policy:
    - {match: doh.example, resolver: test-doh}
    - {match: dot.example, resolver: test-dot}
    - {match: doq.example, resolver: test-doq}
    - {match: h3.example, resolver: test-h3}
    - {match: udp.example, resolver: test-udp}
    - {match: tcp.example, resolver: test-tcp}
    - {match: direct.example, resolver: test-direct}
    - {match: corp.example.com, server: "10.0.0.53"}
    - {match: "RULE-SET:openai", server: "tls://1.0.0.1"}
    - {match: "RULE-SET:later", server: remote}
    - {match: "GEOSITE:apple", server: "https://dns.alidns.com/dns-query"}
    - {match: lan.example, server: system}
    - {match: cn, server: direct}
proxies:
  - uri: "ss://` + "YWVzLTEyOC1nY206cHc" + `@1.2.3.4:8388#SS"
  - {name: Restored, type: trojan, server: restored.example.com, port: 443, missing_credentials: true, missing_fields: [password]}
  - {name: Restored SOCKS, type: socks, server: 10.0.0.3, port: 1080, missing_credentials: true, missing_fields: [password, username]}
  - uri: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@us.example.com:443?flow=xtls-rprx-vision&security=reality&sni=www.apple.com&fp=chrome&pbk=0WOx43KCPMbdN4RKzO7dRrfqT0Q3ZCnZ3vOv3fGyO0A&sid=6ba85179&type=tcp#VLESS"
  - uri: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@g.example.com:443?security=tls&type=grpc&serviceName=gun#GRPC"
  - uri: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@ru.example.com:443?security=reality&sni=www.apple.com&fp=firefox&pbk=0WOx43KCPMbdN4RKzO7dRrfqT0Q3ZCnZ3vOv3fGyO0A&sid=6ba85179&type=xhttp&path=%2Fxh&mode=packet-up&flow=xtls-rprx-vision&extra=%7B%22xPaddingBytes%22%3A%22100-1000%22%2C%22xmux%22%3A%7B%22maxConcurrency%22%3A%2216-32%22%7D%2C%22headers%22%3A%7B%22User-Agent%22%3A%22ua%22%7D%7D#XHTTP"
  - {name: XHTTP TLS, type: vless, server: 5.6.7.8, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, tls: {enabled: true, sni: cdn.example.com, alpn: [h2]}, transport: {type: xhttp, host: cdn.example.com, path: /x, mode: stream-one, extra: {noGRPCHeader: true, scMaxEachPostBytes: "500000-1000000"}}}
  - uri: "trojan://pw@t.example.com:443?type=ws&path=%2Fws%3Fed%3D2048&host=t.example.com#TROJAN"
  - uri: "hy2://pw@h.example.com:443?obfs=salamander&obfs-password=x&sni=h.example.com#HY2"
  - uri: "tuic://b831381d-6324-4d53-ad4f-8cda48b30811:pw@tu.example.com:443?congestion_control=bbr&alpn=h3#TUIC"
  - {name: VMESS, type: vmess, server: v.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, security: auto, transport: {type: httpupgrade, path: /up, host: v.example.com}, tls: {enabled: true}}
  - {name: SOCKS, type: socks, server: 10.0.0.1, port: 1080}
  - {name: HTTP, type: http, server: 10.0.0.2, port: 8080, username: u, password: p, tls: {enabled: true, sni: proxy.example.com}}
  - {name: REMOVED BY OVERRIDE, type: socks, server: 10.9.9.9, port: 1080}
subscriptions:
  - {name: none yet, url: "https://example.com/sub"}
rule_sets:
  - {name: ads, url: "https://example.com/ads.srs"}
  - {name: openai, url: "https://example.com/OpenAI.list", format: list, interval: 12h}
  - {name: later, url: "https://example.com/later.list", format: list}
groups:
  - {name: Proxy, type: select, proxies: [Auto, SS, VLESS, DIRECT, REJECT]}
  - {name: Auto, type: url-test, proxies: [SS, VLESS, GRPC, TROJAN, HY2, TUIC, VMESS, XHTTP, XHTTP TLS], interval: 10m, tolerance: 80}
  - {name: Backup, type: fallback, proxies: [SOCKS, HTTP], interval: 1h, timeout: 3000}
  - {name: DNS Fallback, type: fallback, proxies: [SOCKS, SS]}
  - {name: DNS Selector, type: select, proxies: [DNS Fallback, SS, REJECT]}
  - {name: Smart, type: smart, proxies: [SOCKS, HTTP], interval: 1h, timeout: 3000}
  - {name: Everything, type: url-test, include_all: true}
  - {name: Fastest, type: select, include_all: true, pick: speed}
  - {name: "App: Slack", type: select, include_all: true, proxies: [DIRECT, Proxy, Fastest, Auto all, Auto JP]}
  - {name: Auto US, type: url-test, country: US}
  - {name: Auto all, type: smart, include_all: true}
  - {name: Auto JP, type: smart, country: JP}
  - {name: Spread, type: load-balance, proxies: [SS, TROJAN, Auto]}
  - {name: Sticky, type: load-balance, strategy: consistent-hashing, proxies: [VLESS, GRPC], url: "https://cp.cloudflare.com", interval: 3m}
  - {name: Deleted by override, type: select, proxies: [DIRECT]}
via:
  SOCKS: TROJAN
  HTTP: Sticky
  Restored: SS # a block outbound takes no detour
  XHTTP TLS: SS # an XHTTP line dials its server through another line
listeners:
  - {name: work, type: mixed, listen: 127.0.0.1:17894, rules: work, limit: {down: 20, up: 0.5}}
  - {name: game, type: socks, listen: 0.0.0.0:17895, policy: Auto, users: [{username: u, password: p}]}
  - {name: plain, type: http, listen: "[::1]:17896"}
sub_rules:
  work:
    - DOMAIN-SUFFIX,corp.example.com,DIRECT
    - GEOIP,cn,DIRECT
    - SUB-RULE,(NETWORK,udp),inner
    - IN-USER,work,Proxy
    - MATCH,Backup
  inner:
    - IP-CIDR,10.1.0.0/16,DIRECT,no-resolve
    - RULE-SET,openai,Proxy
rules:
  - SUB-RULE,(AND,((DOMAIN-SUFFIX,example.io),(NETWORK,tcp))),inner
  - IN-NAME,plain,Spread
  - IN-PORT,17890-17893,Auto
  - IN-TYPE,socks,Proxy
  - DOMAIN-SUFFIX,example.net,Spread
  - DOMAIN-SUFFIX,example.edu,HTTP
  - PROCESS-NAME,ChatGPT,Auto US
  - PROCESS-NAME,ChatGPT Helper,Everything
  - "PROCESS-NAME,Slack,App: Slack"
  - DOMAIN,example.org,DIRECT
  - DOMAIN-SUFFIX,openai.com,Auto
  - DOMAIN-KEYWORD,google,Proxy
  - DOMAIN-REGEX,^ads\.,REJECT
  - PROCESS-NAME,Telegram,Proxy
  - PROCESS-PATH,/usr/bin/curl,Backup
  - PROCESS-PATH,/usr/bin/wget,Smart
  - IN-USER,work,Auto
  - DST-PORT,6881-6889,DIRECT
  - SRC-PORT,50000,DIRECT
  - SRC-PORT,50001-51000,DIRECT
  - PROTOCOL,HTTP,DIRECT
  - PROTOCOL,HTTPS,DIRECT
  - PROTOCOL,TCP,DIRECT
  - PROTOCOL,UDP,DIRECT
  - PROTOCOL,QUIC,DIRECT
  - IP-ASN,13335,Proxy
  - SUBNET,192.168.1.0/24,DIRECT
  - SUBNET,ROUTER:192.168.1.1,DIRECT
  - SUBNET,SSID:Office-*,DIRECT
  - SUBNET,TYPE:WIRED,DIRECT
  - AND,((IP-ASN,13335,no-resolve),(SRC-PORT,50000),(PROTOCOL,HTTPS),(SUBNET,TYPE:WIFI)),Proxy
  - OR,((SUBNET,10.0.0.0/8),(PROTOCOL,QUIC)),DIRECT
  - NOT,((SUBNET,ROUTER:192.168.2.1)),DIRECT
  - AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT
  - OR,((IP-CIDR,203.0.113.0/24),(AND,((PROCESS-NAME,curl),(DST-PORT,8443)))),Proxy
  - NOT,((DOMAIN-SUFFIX,cn)),Proxy
  - NOT,((OR,((GEOSITE,cn),(GEOIP,cn,no-resolve)))),Proxy
  - NETWORK,udp,Proxy
  - SRC-IP-CIDR,192.168.1.0/24,DIRECT
  - SRC-MAC,02:00:00:00:00:01,DIRECT
  - RULE-SET,ads,REJECT
  - RULE-SET,openai,Proxy
  - RULE-SET,later,DIRECT
  - GEOSITE,category-ai-!cn,Proxy
  - IP-CIDR,91.108.0.0/16,Proxy,no-resolve
  - GEOSITE,cn,DIRECT
  - IP-CIDR,10.0.0.0/8,DIRECT,no-resolve
  - GEOIP,cn,DIRECT
  - GEOIP,private,DIRECT
  - MATCH,Proxy
overrides:
  - name: Every override kind
    scope: all
    nodes:
      remove: ["^REMOVED BY OVERRIDE$"]
      patch:
        - {match: "^HTTP$", set: {tls.sni: other.example.com, tls.alpn: [h2], tls.insecure: true}}
        - {match: "^TROJAN$", set: {transport.host: cdn.example.com, transport.path: /alt, tls.fingerprint: chrome}}
        - {match: "^HY2$", set: {up_mbps: 20, down_mbps: 100}}
        - {match: "^TUIC$", set: {congestion: cubic, udp_relay_mode: quic, heartbeat: 10s}}
        - {match: "^VMESS$", via: SOCKS}
      add:
        - {name: Added, type: trojan, server: added.example.com, port: 443, password: pw, tls: {enabled: true}}
    groups:
      delete: [Deleted by override]
      prepend: [{name: Override first, type: url-test, proxies: [Added, SS]}]
      append: [{name: Override last, type: select, proxies: [Added, Override first]}]
      members:
        Proxy: {append: [Override last], delete: [REJECT]}
    rules:
      prepend: ["DOMAIN-SUFFIX,override.example,Override last"]
      append: ["DOMAIN-SUFFIX,late.example,Override first"]
      delete: ["DOMAIN,example.org,DIRECT"]
  - name: One subscription
    scope: subscription:none yet
    nodes:
      add: [{name: Added for the subscription, type: socks, server: 10.8.8.8, port: 1080}]
    rules:
      prepend: ["DOMAIN-SUFFIX,sub-scoped.example,Added for the subscription"]
`
	rich = strings.Replace(rich, "proxies:\n", "proxies:\n"+protocolProxies(t), 1)
	rich = strings.Replace(rich, "  - {name: Proxy, type: select, proxies: [Auto, SS, VLESS, DIRECT, REJECT]}",
		"  - {name: Proxy, type: select, proxies: [Auto, SS, VLESS, DIRECT, REJECT]}\n"+
			"  - {name: More, type: select, proxies: [SS2022, SS-STLS, VLESS-WS, VMESS-H2, TROJAN-GRPC, HY2-HOP, HY1, TUIC5, ANYTLS, ANYTLS-PIN, WG, WG-MULTI, AWG2, AWG3, SSH, SNELL4, SNELL5, SNELL6, ECH-DNS, ECH-CFG]}", 1)
	rich = strings.Replace(rich, "  - MATCH,Proxy", "  - DOMAIN,wg.example,WG\n  - MATCH,Proxy", 1)
	// A downloaded, converted list is loaded from disk; one not yet
	// downloaded ("later") stands in as an empty inline rule set.
	list, err := ruleset.Convert([]byte("DOMAIN-SUFFIX,openai.com\nIP-CIDR,1.2.3.0/24\nPROCESS-NAME,ChatGPT\nDST-PORT,443\n"))
	if err != nil {
		t.Fatal(err)
	}
	listPath := filepath.Join(helperHome, "openai.json")
	if err := os.WriteFile(listPath, list.Data, 0o600); err != nil {
		t.Fatal(err)
	}
	// Linker's copies of GeoIP / GeoSite data (.srs) replace the core's
	// own download of them.
	geoBin, err := ruleset.CompileBinary(ruleset.Set{Rules: []ruleset.SetRule{{Port: []uint16{1}}}})
	if err != nil {
		t.Fatal(err)
	}
	geoPath := filepath.Join(helperHome, "geosite-cn.srs")
	if err := os.WriteFile(geoPath, geoBin, 0o600); err != nil {
		t.Fatal(err)
	}
	asnPath := filepath.Join(helperHome, "asn.json")
	if err := os.WriteFile(asnPath, []byte(`{"version":2,"rules":[{"ip_cidr":["1.1.1.0/24","2606:4700::/32"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	network := &netinfo.Snapshot{Interface: "en0", Type: "wifi", SSID: "Office-Test", Gateway: netip.MustParseAddr("192.168.1.1"), Addrs: []netip.Prefix{netip.MustParsePrefix("192.168.1.22/24")}}
	b := compileProfile(t, rich, compile.Options{Network: network, Selected: map[string]string{"Proxy": "VLESS"}, CacheFile: filepath.Join(t.TempDir(), "cache.db"), Controller: "127.0.0.1:19999", Secret: "s", Fetch: &compile.FetchPort{Listen: "127.0.0.1:19998", Password: "f"},
		RuleSetFiles: map[string]compile.LocalRuleSet{"openai": {Path: listPath, Format: list.Format}, profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"},
			profile.GeoRuleSetName("geosite-cn"): {Path: geoPath, Format: "binary"}}})
	if err := c.Check(b); err != nil {
		t.Fatalf("rich profile: %v\n%s", err, b)
	}
	var limits struct {
		L map[string]core.Limit `json:"linker_limits"`
	}
	if err := json.Unmarshal(b, &limits); err != nil || len(limits.L) != 1 || limits.L["listener:work"] != (core.Limit{Down: 2_500_000, Up: 62_500}) {
		t.Fatalf("rich profile: speed limits %+v (%v)", limits.L, err)
	}
	checkHelper(b)
	if geoJSON, _ := json.Marshal(geoPath); !strings.Contains(string(b), `"path": `+string(geoJSON)) {
		t.Fatalf("rich profile: the GeoSite copy is not used:\n%s", b)
	}
	// The overrides reached the core's configuration.
	for _, want := range []string{`"added.example.com"`, `"Override first"`, `"Override last"`, `"override.example"`, `"late.example"`, `"cdn.example.com"`,
		`"server_name": "other.example.com"`, `"udp_relay_mode": "quic"`, `"10.8.8.8"`, `"sub-scoped.example"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("rich profile: override result %s missing", want)
		}
	}
	for _, gone := range []string{`"10.9.9.9"`, `"Deleted by override"`, `"example.org"`} {
		if strings.Contains(string(b), gone) {
			t.Fatalf("rich profile: %s should have been removed by an override", gone)
		}
	}
	// Enhanced mode: the TUN inbound, and DHCP for the "system" resolver.
	tun := strings.Replace(rich, "mode: rule", "mode: rule\ntun: true", 1)
	tun = strings.Replace(tun, `direct: ["223.5.5.5"]`, `direct: [system]`, 1)
	tb := compileProfile(t, tun, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
	if !strings.Contains(string(tb), `"type": "dhcp"`) || !strings.Contains(string(tb), `"type": "tun"`) || !strings.Contains(string(tb), `"tag": "dns-in"`) {
		t.Fatalf("tun profile: no dhcp DNS or tun inbound:\n%s", tb)
	}
	// dns.remote_detour direct (#412): a remote resolver on this computer
	// without a detour, in enhanced mode, through the real core.
	local := strings.Replace(tun, `remote: ["https://dns.google/dns-query"]`, "remote: [\"udp://127.0.0.1:5335\"]\n  remote_detour: direct", 1)
	lb := compileProfile(t, local, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
	if err := c.Check(lb); err != nil {
		t.Fatalf("direct remote DNS: %v\n%s", err, lb)
	}
	if !strings.Contains(string(lb), `"server_port": 5335`) {
		t.Fatalf("direct remote DNS not compiled:\n%s", lb)
	}
	// The DHCP server has public fallbacks (#290), here for the direct
	// server and dns.policy's "system" entry, through the real core.
	if strings.Count(string(tb), `"type": "`+compile.TypeDNSFallback+`"`) < 2 {
		t.Fatalf("tun profile: DHCP DNS without fallback:\n%s", tb)
	}
	if err := c.Check(tb); err != nil {
		t.Fatalf("tun profile: %v\n%s", err, tb)
	}
	// Advanced enhanced-mode options and IPv6 off, through the real core,
	// for each stack.
	for _, stack := range []string{"system", "gvisor", "mixed"} {
		y := strings.Replace(tun, "mode: rule", "mode: rule\nipv6: false\ntun_stack: "+stack+"\ntun_mtu: 1500\ntun_strict_route: false\n"+`fake_ip_filter: ["+.corp.example", ".sub.example", "time.apple.com", "*.printers.example", "geosite:apple", "rule-set:openai"]`, 1)
		ab := compileProfile(t, y, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}, Self: []string{"/Applications/Linker.app/Contents/MacOS/Linker"}})
		if !strings.Contains(string(ab), `"ip_version": 6`) || !strings.Contains(string(ab), `"process_path"`) || !strings.Contains(string(ab), `"stack": "`+stack+`"`) || !strings.Contains(string(ab), `"mtu": 1500`) {
			t.Fatalf("advanced tun profile (%s):\n%s", stack, ab)
		}
		if err := c.Check(ab); err != nil {
			t.Fatalf("advanced tun profile (%s): %v\n%s", stack, err, ab)
		}
	}
	checkHelper(tb)
	// Lines on the tailnet (V2EX #247): unbound dials elsewhere, the bound
	// Tailscale outbound as detour on macOS, the servers out of the TUN.
	tailnet := `
proxies:
  - {name: TS4, type: trojan, server: 100.101.102.103, port: 443, password: pw}
  - {name: TS6, type: trojan, server: "fd7a:115c:a1e0::1", port: 443, password: pw}
  - {name: WG, type: wireguard, server: 100.64.0.9, port: 51820, wireguard: {private_key: kM5nC0r4Qzm9vH8b2Wd7Z1fX6pL3sT0yJ4gN8aE2uQo=, local_address: [10.0.0.2/32], peers: [{public_key: kM5nC0r4Qzm9vH8b2Wd7Z1fX6pL3sT0yJ4gN8aE2uQo=}]}}
groups:
  - {name: Proxy, type: select, proxies: [TS4, TS6, WG, DIRECT]}
rules: ["MATCH,Proxy"]
tun: true
`
	for _, platform := range []string{compile.PlatformLinux, compile.PlatformWindows, compile.PlatformDarwin} {
		b := compileProfile(t, tailnet, compile.Options{Platform: platform, Network: network})
		if !strings.Contains(string(b), `"route_exclude_address"`) {
			t.Fatalf("tailnet lines (%s): servers left in the TUN:\n%s", platform, b)
		}
		if err := c.Check(b); err != nil {
			t.Fatalf("tailnet lines (%s): %v\n%s", platform, err, b)
		}
		checkHelper(b)
	}
	// The desktop gateway: LAN DNS listeners, the private-source gate and a
	// named TUN interface, through the core and the Helper's policy (both
	// as compiled and with the LAN DNS taken out, port 53 being busy).
	gwOpt := compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}},
		LANGateway: &compile.LANGateway{DNS: []netip.Addr{netip.MustParseAddr("192.168.77.1"), netip.MustParseAddr("10.9.8.7")}, TUNName: "linker-test"}}
	gb := compileProfile(t, tun, gwOpt)
	if !compile.HasLANGateway(gb) {
		t.Fatalf("no LAN gateway:\n%s", gb)
	}
	if err := c.Check(gb); err != nil {
		t.Fatalf("LAN gateway: %v\n%s", err, gb)
	}
	checkHelper(gb)
	nb, err := compile.WithoutLANDNS(gb)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Check(nb); err != nil {
		t.Fatalf("LAN gateway without its DNS: %v\n%s", err, nb)
	}
	checkHelper(nb)
	for _, mode := range []string{"rule", "global", "direct"} {
		y := strings.Replace(tun, "mode: rule", "mode: "+mode+"\ntun_preserve_tailscale: true", 1)
		if err := c.Check(compileProfile(t, y, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})); err != nil {
			t.Fatalf("Tailscale bypass %s: %v", mode, err)
		}
	}
	// Apps blocked when Linker is off: Direct mode refuses their
	// connections but to the local network; the TUN gets a name (Windows).
	for _, y := range []string{tun, rich} {
		y = strings.Replace(y, "mode: rule", "mode: direct\napp_block:\n  - {name: Discord, path: 'C:\\Users\\a\\AppData\\Local\\Discord\\app-1.0.9\\Discord.exe'}", 1)
		cfg := compileProfile(t, y, compile.Options{Platform: compile.PlatformWindows, Network: network, TUNName: "Linker", TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
		if !strings.Contains(string(cfg), `"process_path_regex"`) || !strings.Contains(string(cfg), `"action": "reject"`) ||
			strings.Contains(y, "tun: true") != strings.Contains(string(cfg), `"interface_name": "Linker"`) {
			t.Fatalf("app block in Direct mode:\n%s", cfg)
		}
		if err := c.Check(cfg); err != nil {
			t.Fatalf("app block in Direct mode: %v\n%s", err, cfg)
		}
	}
	// iOS: the Packet Tunnel's TUN inbound only, local DNS kept, process
	// rules as never-true conditions; all three modes.
	for _, mode := range []string{"rule", "global", "direct"} {
		y := strings.Replace(rich, "mode: rule", "mode: "+mode+"\ntun_preserve_tailscale: true", 1)
		y = strings.Replace(y, `direct: ["223.5.5.5"]`, `direct: [system]`, 1)
		ib := compileProfile(t, y, compile.Options{Platform: compile.PlatformIOS, Network: network, Selected: map[string]string{"Proxy": "VLESS"}, CacheFile: filepath.Join(t.TempDir(), "cache.db"),
			RuleSetFiles: map[string]compile.LocalRuleSet{"openai": {Path: listPath, Format: list.Format}, profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
		if strings.Contains(string(ib), `"type": "mixed"`) || strings.Contains(string(ib), "process_name") || !strings.Contains(string(ib), `"type": "tun"`) {
			t.Fatalf("iOS %s profile:\n%s", mode, ib)
		}
		if err := c.Check(ib); err != nil {
			t.Fatalf("iOS %s profile: %v\n%s", mode, err, ib)
		}
	}
	// Android: like iOS, plus package_name rules, find_process and the
	// per-app VPN's package lists on the TUN inbound.
	for _, perApp := range []string{"include", "exclude"} {
		y := strings.Replace(rich, "mode: rule", "mode: rule\nandroid: {per_app: "+perApp+", apps: [org.telegram.messenger, com.android.chrome]}", 1)
		y = strings.Replace(y, "\nrules:\n", "\nrules:\n  - PROCESS-NAME,org.telegram.messenger,Proxy\n", 1)
		y = strings.Replace(y, `direct: ["223.5.5.5"]`, `direct: [system]`, 1)
		ab := compileProfile(t, y, compile.Options{Platform: compile.PlatformAndroid, SelfUID: 10123, Network: network, CacheFile: filepath.Join(t.TempDir(), "cache.db"),
			RuleSetFiles: map[string]compile.LocalRuleSet{"openai": {Path: listPath, Format: list.Format}, profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
		// The plain WireGuard lines run on the AmneziaWG endpoint, every
		// setting off (compile.unbatchedWireGuard).
		if !strings.Contains(string(ab), `"package_name"`) || !strings.Contains(string(ab), `"`+perApp+`_package"`) || strings.Contains(string(ab), `"type": "mixed"`) || !strings.Contains(string(ab), `"amnezia": {}`) {
			t.Fatalf("Android %s profile:\n%s", perApp, ab)
		}
		if err := c.Check(ab); err != nil {
			t.Fatalf("Android %s profile: %v\n%s", perApp, err, ab)
		}
		// The app checks of each connection on the TUN (bindOwnerRules).
		opts, err := parse(c.baseContext(), ab)
		if err != nil {
			t.Fatal(err)
		}
		marker, include := ownerRules(opts)
		if wantInclude := map[string]int{"include": 1, "exclude": 0}[perApp]; len(marker) != 1 || len(include) != wantInclude {
			t.Fatalf("Android %s profile: owner rules %v and %v", perApp, marker, include)
		}
	}
	// A router's LAN capture (profile gateway). sing-box accepts
	// auto_redirect on Linux only, and gateway is for Linux routers (the
	// daemon refuses it elsewhere); internal/compile checks its JSON on
	// every platform.
	if runtime.GOOS == "linux" {
		gw := strings.Replace(rich, "mode: rule", "mode: rule\ngateway: {enabled: true, interfaces: [br-lan], exclude_mac: [\"aa:bb:cc:dd:ee:ff\"]}", 1)
		if err := c.Check(compileProfile(t, gw, compile.Options{})); err != nil {
			t.Fatalf("gateway: %v", err)
		}
	}
	// LAN sharing without a password: the ports refuse sources outside
	// the local networks (the private ranges and this computer's own
	// prefixes), first of all, with IPv6 off as well.
	open := strings.Replace(rich, "mode: rule", "mode: rule\nallow_lan: true\nipv6: false", 1)
	lo := compileProfile(t, open, compile.Options{Network: network, LANSources: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64"), netip.MustParsePrefix("203.0.113.0/24")},
		RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
	if err := c.Check(lo); err != nil {
		t.Fatalf("LAN sharing: %v\n%s", err, lo)
	}
	checkHelper(lo)
	if opts, err := parse(c.baseContext(), lo); err != nil || len(lanSourceRules(opts)) != 1 {
		t.Fatalf("LAN sharing: the source rule is not found (%v)", err)
	}
	// A LAN password (#426): the proxy ports on loopback without one, on
	// each LAN address with it; IN-PORT and IN-TYPE take those inbounds
	// too.
	lan := strings.Replace(rich, "mode: rule", "mode: rule\nallow_lan: true\nlan_auth: {username: phone, password: \"p:w\"}", 1)
	lb2 := compileProfile(t, lan, compile.Options{Network: network, LANAddrs: []netip.Addr{netip.MustParseAddr("192.168.1.22"), netip.MustParseAddr("10.0.0.22")},
		RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
	if err := c.Check(lb2); err != nil {
		t.Fatalf("LAN password: %v\n%s", err, lb2)
	}
	checkHelper(lb2)
	for _, want := range []string{`"tag": "mixed-in-lan-1"`, `"tag": "socks-in-lan-0"`, `"tag": "http-in-lan-1"`, `"listen": "10.0.0.22"`, `"mixed-in-lan-0"`} {
		if !strings.Contains(string(lb2), want) {
			t.Fatalf("LAN password: %s missing:\n%s", want, lb2)
		}
	}
	var lanCfg struct {
		Route struct {
			Rules []struct {
				Inbound []string `json:"inbound"`
			} `json:"rules"`
		} `json:"route"`
	}
	json.Unmarshal(lb2, &lanCfg)
	inPort := false
	for _, r := range lanCfg.Route.Rules {
		inPort = inPort || (slices.Contains(r.Inbound, "mixed-in") && slices.Contains(r.Inbound, "mixed-in-lan-1") && slices.Contains(r.Inbound, "http-in-lan-0"))
	}
	if !inPort {
		t.Fatalf("LAN password: IN-PORT does not take the LAN inbounds:\n%s", lb2)
	}
	for _, mode := range []string{"global", "direct"} {
		y := strings.Replace(rich, "mode: rule", "mode: "+mode, 1)
		if err := c.Check(compileProfile(t, y, compile.Options{})); err != nil {
			t.Fatalf("%s mode: %v", mode, err)
		}
	}
}

// startServer runs a separate sing-box with a Shadowsocks inbound.
func startServer(t *testing.T, port int, password string) *Core {
	t.Helper()
	s, err := tryServer(port, password)
	if err != nil {
		t.Fatalf("server: %v", err)
	}
	t.Cleanup(func() { _ = s.Stop() })
	return s
}

func tryServer(port int, password string) (*Core, error) {
	cfg := fmt.Sprintf(`{
  "log": {"level": "error"},
  "inbounds": [{"type": "shadowsocks", "listen": "127.0.0.1", "listen_port": %d, "method": "aes-128-gcm", "password": %q}],
  "outbounds": [{"type": "direct"}]
}`, port, password)
	s := New()
	return s, s.Start([]byte(cfg))
}

// serverOnFreePort starts a Shadowsocks server on a free port and returns
// the port. Test packages run at the same time, so a port FreePort found
// can be taken before the server binds it: then it tries another.
func serverOnFreePort(t *testing.T, password string) (int, *Core) {
	t.Helper()
	for try := 0; ; try++ {
		port := freePort(t)
		s, err := tryServer(port, password)
		if err == nil {
			t.Cleanup(func() { _ = s.Stop() })
			return port, s
		}
		if try >= 3 || !portBusy(err) {
			t.Fatalf("server: %v", err)
		}
	}
}

// portBusy reports a listen that failed because the port was taken
// (Unix and Windows wording).
func portBusy(err error) bool {
	m := err.Error()
	return strings.Contains(m, "address already in use") || strings.Contains(m, "Only one usage of each socket address")
}

func get(t *testing.T, proxyPort int, target string) (string, error) {
	t.Helper()
	pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", proxyPort))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 5 * time.Second}
	resp, err := client.Get(target)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("status %s", resp.Status)
	}
	return string(b), err
}

func TestEndToEndShadowsocks(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "hello from backend")
	}))
	defer backend.Close()

	ssPort, _ := serverOnFreePort(t, "e2e-secret")
	mixed := freePort(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
proxies:
  - {name: Local SS, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
  - {name: Broken SS, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: wrong}
groups:
  - {name: Proxy, type: select, proxies: [Local SS, Broken SS, DIRECT]}
rules:
  - DOMAIN,blocked.test,REJECT
  - MATCH,Proxy
`, mixed, ssPort, ssPort)
	c := New()
	cfg := compileProfile(t, y, compile.Options{})
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start: %v\n%s", err, cfg)
	}
	defer c.Stop()

	body, err := get(t, mixed, backend.URL)
	if err != nil || body != "hello from backend" {
		t.Fatalf("through Local SS: %q, %v", body, err)
	}

	groups, err := c.Groups()
	if err != nil || len(groups) != 1 || groups[0].Selected != "Local SS" || groups[0].Type != "select" {
		t.Fatalf("groups = %+v, %v", groups, err)
	}

	delays, err := c.Test(context.Background(), []string{"Local SS", "Broken SS", "Ghost"}, backend.URL+"/generate_204", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if delays[0].Error != "" || delays[0].MS < 1 || delays[1].Error == "" || delays[2].Error != "not found" {
		t.Fatalf("delays = %+v", delays)
	}

	// Switching to the broken node must break traffic; switching back must fix it.
	if err := c.Select("Proxy", "Broken SS"); err != nil {
		t.Fatal(err)
	}
	if _, err := get(t, mixed, backend.URL); err == nil {
		t.Fatal("expected failure through Broken SS")
	}
	if err := c.Select("Proxy", "Nope"); err == nil {
		t.Fatal("expected error selecting unknown member")
	}
	if err := c.Select("Proxy", "Local SS"); err != nil {
		t.Fatal(err)
	}
	if body, err := get(t, mixed, backend.URL); err != nil || body != "hello from backend" {
		t.Fatalf("after switch back: %q, %v", body, err)
	}

	// Restart with a new config on the same port (reload path).
	cfg2 := compileProfile(t, strings.Replace(y, "mode: rule", "mode: direct", 1), compile.Options{})
	if err := c.Start(cfg2); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if body, err := get(t, mixed, backend.URL); err != nil || body != "hello from backend" {
		t.Fatalf("direct mode: %q, %v", body, err)
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Groups(); err == nil {
		t.Fatal("expected ErrNotRunning")
	}
}

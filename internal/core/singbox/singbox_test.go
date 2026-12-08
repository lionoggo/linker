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
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/helper"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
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
	def, err := profile.Default().Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(def, compile.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Check(res.JSON()); err != nil {
		t.Fatalf("default profile: %v\n%s", err, res.JSON())
	}

	checkHelper(res.JSON())
	rich := `
mode: rule
listen: 127.0.0.1:17890
browser_listen: 127.0.0.1:17891
socks_listen: 127.0.0.1:17892
http_listen: 127.0.0.1:17893
dns:
  remote: ["https://dns.google/dns-query"]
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
  - {name: Auto, type: url-test, proxies: [SS, VLESS, GRPC, TROJAN, HY2, TUIC, VMESS], interval: 10m, tolerance: 80}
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
rules:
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
			"  - {name: More, type: select, proxies: [SS2022, SS-STLS, VLESS-WS, VMESS-H2, TROJAN-GRPC, HY2-HOP, HY1, TUIC5, ANYTLS, WG, WG-MULTI, SSH, SNELL4, SNELL5, SNELL6, ECH-DNS, ECH-CFG]}", 1)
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
	b := compileProfile(t, rich, compile.Options{Network: network, Selected: map[string]string{"Proxy": "VLESS"}, CacheFile: filepath.Join(t.TempDir(), "cache.db"), Controller: "127.0.0.1:19999", Secret: "s",
		RuleSetFiles: map[string]compile.LocalRuleSet{"openai": {Path: listPath, Format: list.Format}, profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"},
			profile.GeoRuleSetName("geosite-cn"): {Path: geoPath, Format: "binary"}}})
	if err := c.Check(b); err != nil {
		t.Fatalf("rich profile: %v\n%s", err, b)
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
	if err := c.Check(tb); err != nil {
		t.Fatalf("tun profile: %v\n%s", err, tb)
	}
	// Advanced enhanced-mode options and IPv6 off, through the real core,
	// for each stack.
	for _, stack := range []string{"system", "gvisor", "mixed"} {
		y := strings.Replace(tun, "mode: rule", "mode: rule\nipv6: false\ntun_stack: "+stack+"\ntun_mtu: 1500\ntun_strict_route: false\n"+`fake_ip_filter: ["+.corp.example", ".sub.example", "time.apple.com", "*.printers.example", "geosite:apple", "rule-set:openai"]`, 1)
		ab := compileProfile(t, y, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
		if !strings.Contains(string(ab), `"ip_version": 6`) || !strings.Contains(string(ab), `"stack": "`+stack+`"`) || !strings.Contains(string(ab), `"mtu": 1500`) {
			t.Fatalf("advanced tun profile (%s):\n%s", stack, ab)
		}
		if err := c.Check(ab); err != nil {
			t.Fatalf("advanced tun profile (%s): %v\n%s", stack, err, ab)
		}
	}
	checkHelper(tb)
	for _, mode := range []string{"rule", "global", "direct"} {
		y := strings.Replace(tun, "mode: rule", "mode: "+mode+"\ntun_preserve_tailscale: true", 1)
		if err := c.Check(compileProfile(t, y, compile.Options{Network: network, TUNDNS: "127.0.0.1:53", RuleSetFiles: map[string]compile.LocalRuleSet{profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})); err != nil {
			t.Fatalf("Tailscale bypass %s: %v", mode, err)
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
		y = strings.Replace(y, "rules:\n", "rules:\n  - PROCESS-NAME,org.telegram.messenger,Proxy\n", 1)
		y = strings.Replace(y, `direct: ["223.5.5.5"]`, `direct: [system]`, 1)
		ab := compileProfile(t, y, compile.Options{Platform: compile.PlatformAndroid, Network: network, CacheFile: filepath.Join(t.TempDir(), "cache.db"),
			RuleSetFiles: map[string]compile.LocalRuleSet{"openai": {Path: listPath, Format: list.Format}, profile.ASNRuleSetName("13335"): {Path: asnPath, Format: "source"}}})
		if !strings.Contains(string(ab), `"package_name"`) || !strings.Contains(string(ab), `"`+perApp+`_package"`) || strings.Contains(string(ab), `"type": "mixed"`) {
			t.Fatalf("Android %s profile:\n%s", perApp, ab)
		}
		if err := c.Check(ab); err != nil {
			t.Fatalf("Android %s profile: %v\n%s", perApp, err, ab)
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

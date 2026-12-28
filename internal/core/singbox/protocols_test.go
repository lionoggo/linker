package singbox

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	stls "github.com/sagernet/sing-box/common/tls"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/export"
	"github.com/chenhg5/linker/internal/profile"
)

// wgKey returns a fresh WireGuard (X25519) key pair, base64.
func wgKey(t *testing.T) (priv, pub string) {
	t.Helper()
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(k.Bytes()), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes())
}

// echConfig returns a fresh ECHConfigList as bare base64, as Clash and
// share links carry it.
func echConfig(t *testing.T) string {
	t.Helper()
	cfg, _, err := stls.ECHKeygenDefault("public.example.com")
	if err != nil {
		t.Fatal(err)
	}
	var b64 []string
	for _, line := range strings.Split(strings.TrimSpace(cfg), "\n") {
		if !strings.HasPrefix(line, "-----") {
			b64 = append(b64, strings.TrimSpace(line))
		}
	}
	return strings.Join(b64, "")
}

// protocolProxies are profile entries for every protocol and option the
// compiler handles beyond the basics; all made up.
func protocolProxies(t *testing.T) string {
	priv, _ := wgKey(t)
	_, peer1 := wgKey(t)
	_, peer2 := wgKey(t)
	psk := base64.StdEncoding.EncodeToString(make([]byte, 32))
	key16 := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	return fmt.Sprintf(`  - {name: SS2022, type: shadowsocks, server: s.example.com, port: 8388, method: 2022-blake3-aes-128-gcm, password: "%[4]s:%[4]s"}
  - {name: SS-STLS, type: shadowsocks, server: stls.example.com, port: 443, method: 2022-blake3-aes-128-gcm, password: "%[4]s", shadow_tls: {version: 3, password: pw, sni: www.apple.com, fingerprint: chrome}}
  - {name: VLESS-WS, type: vless, server: v.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, transport: {type: ws, path: /ws, host: v.example.com, headers: {User-Agent: x}, max_early_data: 2048, early_data_header: Sec-WebSocket-Protocol}, tls: {enabled: true, fingerprint: firefox}}
  - {name: VMESS-H2, type: vmess, server: v.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, alter_id: 0, global_padding: true, authenticated_length: true, transport: {type: http, path: /h2, host: v.example.com}, tls: {enabled: true}}
  - {name: TROJAN-GRPC, type: trojan, server: t.example.com, port: 443, password: pw, transport: {type: grpc, service_name: gun}, tls: {enabled: true, alpn: [h2]}}
  - {name: HY2-HOP, type: hysteria2, server: h.example.com, port: 443, password: pw, ports: ["20000-30000", "443"], hop_interval: 30s, obfs: salamander, obfs_password: o, up_mbps: 50, down_mbps: 200, tls: {enabled: true, sni: h.example.com}}
  - {name: HY1, type: hysteria, server: h1.example.com, port: 443, password: auth, obfs_password: x, up_mbps: 20, down_mbps: 100, ports: ["40000-41000"], hop_interval: 20s, tls: {enabled: true, insecure: true}}
  - {name: TUIC5, type: tuic, server: tu.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, password: pw, congestion: bbr, udp_relay_mode: quic, zero_rtt: true, heartbeat: 10s, tls: {enabled: true, alpn: [h3]}}
  - {name: ANYTLS, type: anytls, server: a.example.com, port: 443, password: pw, idle_session_check_interval: 30s, idle_session_timeout: 30s, min_idle_session: 2, tls: {enabled: true, fingerprint: chrome}}
  - {name: ANYTLS-PIN, type: anytls, server: 203.0.113.7, port: 443, password: pw, tls: {enabled: true, sni: addons.mozilla.org, fingerprint: chrome, certificate_sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef}}
  - {name: WG, type: wireguard, server: 162.159.192.1, port: 2408, wireguard: {private_key: "%[1]s", local_address: [172.16.0.2, "2606:4700:110::2/128"], mtu: 1280, peers: [{public_key: "%[2]s", reserved: [1, 2, 3]}]}}
  - {name: WG-MULTI, type: wireguard, server: wg1.example.com, port: 51820, wireguard: {private_key: "%[1]s", local_address: [10.0.0.2/32], peers: [{server: wg1.example.com, port: 51820, public_key: "%[2]s", pre_shared_key: "%[5]s", allowed_ips: [10.0.0.0/24]}, {server: wg2.example.com, port: 51820, public_key: "%[3]s", allowed_ips: [0.0.0.0/0]}]}}
  - {name: AWG2, type: wireguard, server: awg.example.com, port: 51820, wireguard: {private_key: "%[1]s", local_address: [10.0.0.2/32], peers: [{public_key: "%[2]s"}], amnezia: {jc: 4, jmin: 40, jmax: 70, s1: 15, s2: 68, s3: 20, s4: 10, h1: "1020-1040", h2: "2020-2040", h3: "3020-3040", h4: "4020-4040", i1: "<b 0xc200><r 16><t>"}}}
  - {name: AWG3, type: wireguard, server: 203.0.113.9, port: 51820, wireguard: {private_key: "%[1]s", local_address: [10.0.0.2/32], peers: [{public_key: "%[2]s", pre_shared_key: "%[5]s"}], amnezia: {s1: 24, s2: 24, s3: 24, s4: 24, h1: "100-200", h2: "300-400", h3: "500-600", h4: "700-800", header_protection_key: "%[5]s", content_padding_addition: "0-32", rekey_timeout: "4-6", random_trailers: true, disable_cookies: true}}}
  - {name: SSH, type: ssh, server: ssh.example.com, port: 22, username: root, password: pw, host_key: ["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGb0h5/AKd29lzBk8Jkn/+lLVSn4Ft4TU3SFXmUZ6dTS"], host_key_algorithms: [ssh-ed25519]}
  - {name: SNELL4, type: snell, server: sn.example.com, port: 443, password: psk, version: 4, obfs: tls, obfs_host: www.bing.com}
  - {name: SNELL5, type: snell, server: sn.example.com, port: 443, password: psk, version: 5, obfs: http}
  - {name: SNELL6, type: snell, server: sn.example.com, port: 443, password: psk, version: 6}
  - {name: ECH-DNS, type: trojan, server: e.example.com, port: 443, password: pw, tls: {enabled: true, sni: e.example.com, ech: {enabled: true, query_server_name: public.example.com}}}
  - {name: ECH-CFG, type: vless, server: e.example.com, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, tls: {enabled: true, sni: e.example.com, ech: {enabled: true, config: "%[6]s"}}}
`, priv, peer1, peer2, key16, psk, echConfig(t))
}

// TestProtocolObjects checks the compiled form of each protocol option and
// that the real core accepts it.
func TestProtocolObjects(t *testing.T) {
	cfg := string(compileProfile(t, "mode: rule\nproxies:\n"+protocolProxies(t)+"via:\n  WG: SS2022\n  SS-STLS: TROJAN-GRPC\ngroups:\n  - {name: P, type: select, proxies: [WG, SS-STLS, HY2-HOP]}\nrules:\n  - MATCH,P\n", compile.Options{}))
	for _, want := range []string{`"endpoints"`, `"type": "wireguard"`, `"type": "shadowtls"`, `"detour": "SS-STLS/shadow-tls"`, `"server_ports"`, `"20000:30000"`, `"type": "hysteria"`, `"type": "anytls"`, `"type": "snell"`, `"type": "ssh"`, `"zero_rtt_handshake": true`, `BEGIN ECH CONFIGS`, `"reserved"`, `"global_padding": true`, `"max_early_data": 2048`, `"detour": "TROJAN-GRPC"`, `"detour": "SS2022"`,
		`"type": "linker-amneziawg"`, `"h1": "1020-1040"`, `"s4": 10`, `"random_trailers": true`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("missing %s", want)
		}
	}
	if err := New().Check([]byte(cfg)); err != nil {
		t.Fatal(err)
	}
}

// TestCheckReleasesWireGuard: checking a config builds each WireGuard
// endpoint's network stack; the check must tear it down again (sing-box
// only cleans up endpoints it started), or every profile change leaks
// one stack and its goroutines.
func TestCheckReleasesWireGuard(t *testing.T) {
	priv, pub := wgKey(t)
	cfg := compileProfile(t, fmt.Sprintf("mode: rule\nproxies:\n  - {name: WG, type: wireguard, server: 127.0.0.1, port: 51820, wireguard: {private_key: %q, local_address: [10.0.0.2/32], peers: [{public_key: %q}]}}\ngroups:\n  - {name: P, type: select, proxies: [WG]}\nrules:\n  - MATCH,P\n", priv, pub), compile.Options{})
	c := New()
	if err := c.Check(cfg); err != nil { // warm up lazily started runtime goroutines
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	for i := 0; i < 5; i++ {
		if err := c.Check(cfg); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines grew from %d to %d over 5 checks", before, after)
	}
}

// TestSingBoxExportChecks: the sing-box export of every protocol, with
// secrets, is a config the core accepts once given a direct outbound.
func TestSingBoxExportChecks(t *testing.T) {
	p, err := profile.Parse([]byte("proxies:\n" + protocolProxies(t)))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var items []export.Item
	for _, n := range r.Nodes {
		items = append(items, export.Item{Node: n})
	}
	res, err := export.Export(items, export.FormatSingBox, true)
	// AmneziaWG lines are Linker's own endpoint type, not exported.
	if err != nil || len(res.Skipped) != 2 || len(res.Nodes) != len(items)-2 || !strings.HasPrefix(res.Skipped[0].Name, "AWG") {
		t.Fatalf("export: %v %+v", err, res)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(res.Content), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["outbounds"] = append(cfg["outbounds"].([]any), map[string]any{"type": "direct", "tag": "direct"})
	b, _ := json.Marshal(cfg)
	if err := New().Check(b); err != nil {
		t.Fatalf("core rejects the export: %v\n%s", err, res.Content)
	}
}

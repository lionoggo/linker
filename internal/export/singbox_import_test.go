package export

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

// roundTripNodes has one node per type and the settings the sing-box
// export writes, each in the form the import gives back (all made up).
func roundTripNodes() []node.Node {
	tls := func(sni string) *node.TLS { return &node.TLS{Enabled: true, SNI: sni} }
	return []node.Node{
		{Name: "SS", Type: node.TypeShadowsocks, Server: "ss.example.com", Port: 8388, Method: "aes-256-gcm", Password: "ss-secret",
			Plugin: "obfs-local", PluginOp: "obfs=http;obfs-host=www.bing.com", UDPOverTCP: true},
		{Name: "SS+ShadowTLS", Type: node.TypeShadowsocks, Server: "st.example.com", Port: 443, Method: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg==",
			ShadowTLS: &node.ShadowTLS{Version: 3, Password: "stls-secret", SNI: "www.apple.com", Fingerprint: "chrome"}},
		{Name: "VMess WS", Type: node.TypeVMess, Server: "203.0.113.9", Port: 443, UUID: uuid, Security: "aes-128-gcm", AlterID: 1, GlobalPadding: true, AuthenticatedLength: true,
			TLS:       &node.TLS{Enabled: true, SNI: "cdn.example.com", ALPN: []string{"http/1.1"}, Fingerprint: "firefox"},
			Transport: &node.Transport{Type: "ws", Path: "/ws", Host: "cdn.example.com", Headers: map[string]string{"X-Token": "t"}, MaxEarlyData: 2048, EarlyDataHeader: "Sec-WebSocket-Protocol"}},
		{Name: "VMess gRPC", Type: node.TypeVMess, Server: "vm.example.com", Port: 8443, UUID: uuid, Security: "auto",
			Transport: &node.Transport{Type: "grpc", ServiceName: "svc"}},
		{Name: "VLESS Reality", Type: node.TypeVLESS, Server: "v.example.com", Port: 443, UUID: uuid, Flow: "xtls-rprx-vision",
			TLS: &node.TLS{Enabled: true, SNI: "www.apple.com", Fingerprint: "chrome", Reality: &node.Reality{PublicKey: "PUBKEY", ShortID: "6ba8"}}},
		{Name: "VLESS H2", Type: node.TypeVLESS, Server: "h2.example.com", Port: 443, UUID: uuid, TLS: tls(""),
			Transport: &node.Transport{Type: "http", Host: "h2.example.com", Path: "/h2"}},
		{Name: "VLESS Upgrade ECH", Type: node.TypeVLESS, Server: "u.example.com", Port: 443, UUID: uuid,
			TLS:       &node.TLS{Enabled: true, ECH: &node.ECH{Enabled: true, Config: "AEX+DQBBAQAgACBhc2RmYXNkZmFzZGZhc2RmYXNkZg==", QueryServerName: "public.example.com"}},
			Transport: &node.Transport{Type: "httpupgrade", Host: "u.example.com", Path: "/up"}},
		{Name: "Trojan", Type: node.TypeTrojan, Server: "t.example.com", Port: 443, Password: "trojan-secret", TLS: &node.TLS{Enabled: true, SNI: "front.example.com", Insecure: true}},
		{Name: "HY2", Type: node.TypeHysteria2, Server: "h.example.com", Port: 443, Password: "hy-secret", UpMbps: 50, DownMbps: 200,
			Obfs: "salamander", ObfsPassword: "obfs-secret", Ports: []string{"443", "20000-30000"}, HopInterval: "30s", TLS: tls("")},
		{Name: "Hysteria", Type: node.TypeHysteria, Server: "hy1.example.com", Port: 443, Password: "auth-secret", UpMbps: 20, DownMbps: 100, ObfsPassword: "xplus", TLS: tls("")},
		{Name: "TUIC", Type: node.TypeTUIC, Server: "tu.example.com", Port: 443, UUID: uuid, Password: "tuic-secret", Congestion: "bbr", UDPRelayMode: "native",
			ZeroRTT: true, Heartbeat: "10s", TLS: &node.TLS{Enabled: true, ALPN: []string{"h3"}}},
		{Name: "AnyTLS", Type: node.TypeAnyTLS, Server: "a.example.com", Port: 443, Password: "anytls-secret", IdleSessionCheckInterval: "30s", IdleSessionTimeout: "30s", MinIdleSession: 1, TLS: tls("")},
		{Name: "AnyTLS pinned", Type: node.TypeAnyTLS, Server: "203.0.113.7", Port: 443, Password: "anytls-secret",
			TLS: &node.TLS{Enabled: true, SNI: "addons.mozilla.org", Fingerprint: "chrome", CertSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},
		{Name: "Snell", Type: node.TypeSnell, Server: "sn.example.com", Port: 443, Password: "snell-secret", Version: 4, Obfs: "tls", ObfsHost: "www.bing.com"},
		{Name: "SSH", Type: node.TypeSSH, Server: "ssh.example.com", Port: 2222, Username: "root", PrivateKey: "-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----",
			PrivateKeyPassphrase: "pass-secret", HostKey: []string{"ssh-ed25519 AAAAC3"}, HostKeyAlgorithms: []string{"ssh-ed25519"}},
		{Name: "SOCKS", Type: node.TypeSOCKS, Server: "192.0.2.10", Port: 1080, Username: "u", Password: "socks-secret"},
		{Name: "HTTPS", Type: node.TypeHTTP, Server: "p.example.com", Port: 443, Username: "u", Password: "http-secret", TLS: tls("")},
		{Name: "WG", Type: node.TypeWireGuard, Server: "198.51.100.4", Port: 51820, WireGuard: &node.WireGuard{PrivateKey: "wg-private-secret", MTU: 1280,
			LocalAddress: []string{"10.0.0.2/32", "fd00::2/128"},
			Peers: []node.WireGuardPeer{{Server: "198.51.100.4", Port: 51820, PublicKey: "pub1", PreSharedKey: "psk-secret", AllowedIPs: []string{"0.0.0.0/0", "::/0"}, Reserved: []int{1, 2, 3}},
				{Server: "198.51.100.5", Port: 51821, PublicKey: "pub2", AllowedIPs: []string{"10.0.0.0/8"}}}}},
	}
}

// The sing-box export read back gives the same nodes (#V2EX: sing-box
// subscriptions).
func TestSingBoxExportImportRoundTrip(t *testing.T) {
	want := roundTripNodes()
	var items []Item
	for _, n := range want {
		items = append(items, Item{Node: n})
	}
	res, err := Export(items, FormatSingBox, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) > 0 {
		t.Fatalf("export skipped %v", res.Skipped)
	}
	got, err := node.ParseSubscription([]byte(res.Content))
	if err != nil {
		t.Fatal(err)
	}
	if got.Format != node.FormatSingBox || len(got.Skipped) > 0 {
		t.Fatalf("format %q, skipped %v", got.Format, got.Skipped)
	}
	if len(got.Nodes) != len(want) {
		t.Fatalf("got %d nodes, want %d", len(got.Nodes), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(got.Nodes[i], want[i]) {
			g, _ := json.Marshal(got.Nodes[i])
			w, _ := json.Marshal(want[i])
			t.Errorf("node %q:\n got %s\nwant %s", want[i].Name, g, w)
		}
	}
}

// Nodes in other forms (a server name as SNI, auto VMess over TLS, a
// peer without its own address) may come back written differently, but
// exporting the import again gives the same sing-box config.
func TestSingBoxImportIsAFixedPoint(t *testing.T) {
	items := append(Items(), Item{Node: node.Node{Name: "VMess auto", Type: node.TypeVMess, Server: "va.example.com", Port: 443, UUID: uuid,
		TLS: &node.TLS{Enabled: true}, Transport: &node.Transport{Type: "ws", Path: "/ws?ed=2048"}}},
		Item{Node: node.Node{Name: "WG one", Type: node.TypeWireGuard, Server: "198.51.100.9", Port: 51820, WireGuard: &node.WireGuard{PrivateKey: "k",
			LocalAddress: []string{"10.0.0.3"}, Peers: []node.WireGuardPeer{{PublicKey: "p"}}}}})
	first, err := Export(items, FormatSingBox, true)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := node.ParseSubscription([]byte(first.Content))
	if err != nil {
		t.Fatal(err)
	}
	var again []Item
	for _, n := range parsed.Nodes {
		again = append(again, Item{Node: n})
	}
	second, err := Export(again, FormatSingBox, true)
	if err != nil {
		t.Fatal(err)
	}
	if first.Content != second.Content {
		t.Fatalf("re-export differs:\n%s\n---\n%s", first.Content, second.Content)
	}
}

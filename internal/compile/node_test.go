package compile

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

func TestNodeConfigNewProtocols(t *testing.T) {
	wg := node.Node{Name: "WG", Type: node.TypeWireGuard, Server: "1.2.3.4", Port: 2408, WireGuard: &node.WireGuard{
		PrivateKey: "priv", LocalAddress: []string{"172.16.0.2", "2606:4700::2"},
		Peers: []node.WireGuardPeer{{PublicKey: "pub", Reserved: []int{1, 2, 3}}, {Server: "wg2.example.com", Port: 51820, PublicKey: "pub2", AllowedIPs: []string{"10.0.0.0/8"}}},
	}}
	nc, err := NodeConfig(wg)
	if err != nil {
		t.Fatal(err)
	}
	e := nc.Endpoint
	peers := e["peers"].([]any)
	p1, p2 := peers[0].(obj), peers[1].(obj)
	if len(nc.Outbounds) != 0 || e["type"] != "wireguard" || e["tag"] != "WG" ||
		strings.Join(e["address"].([]string), ",") != "172.16.0.2/32,2606:4700::2/128" ||
		p1["address"] != "1.2.3.4" || p1["port"] != 2408 || strings.Join(p1["allowed_ips"].([]string), ",") != "0.0.0.0/0,::/0" ||
		p2["address"] != "wg2.example.com" || p2["allowed_ips"].([]string)[0] != "10.0.0.0/8" || p2["reserved"] != nil {
		t.Fatalf("wireguard endpoint: %v", e)
	}

	ss := node.Node{Name: "S", Type: node.TypeShadowsocks, Server: "s.example.com", Port: 443, Method: "2022-blake3-aes-128-gcm", Password: "k",
		ShadowTLS: &node.ShadowTLS{Version: 3, Password: "st", SNI: "www.apple.com", Fingerprint: "nope"}}
	nc, err = NodeConfig(ss)
	if err != nil {
		t.Fatal(err)
	}
	st := nc.Outbounds[1]
	if nc.Outbounds[0]["detour"] != "S/shadow-tls" || st["type"] != "shadowtls" || st["tag"] != "S/shadow-tls" || st["server"] != "s.example.com" ||
		st["tls"].(obj)["utls"].(obj)["fingerprint"] != "chrome" {
		t.Fatalf("shadowtls: %v", nc.Outbounds)
	}

	sn := node.Node{Name: "N", Type: node.TypeSnell, Server: "n.example.com", Port: 443, Password: "psk", Version: 5, Obfs: "http", ObfsHost: "h"}
	nc, _ = NodeConfig(sn)
	if o := nc.Outbounds[0]; o["version"] != 4 || o["obfs_mode"] != "http" || len(nc.Warnings) != 1 {
		t.Fatalf("snell v5: %v %v", o, nc.Warnings)
	}
	sn.Version, sn.Obfs = 6, ""
	nc, _ = NodeConfig(sn)
	if o := nc.Outbounds[0]; o["version"] != 6 || o["obfs_mode"] != nil {
		t.Fatalf("snell v6: %v", o)
	}

	hy := node.Node{Name: "H", Type: node.TypeHysteria2, Server: "h.example.com", Port: 443, Password: "pw", Ports: []string{"20000-30000", "443"}, HopInterval: "30s", TLS: &node.TLS{Enabled: true, Fingerprint: "weird"}}
	nc, _ = NodeConfig(hy)
	o := nc.Outbounds[0]
	if strings.Join(o["server_ports"].([]string), ",") != "20000:30000,443:443" || o["hop_interval"] != "30s" || len(nc.Warnings) != 1 || !strings.Contains(nc.Warnings[0], "weird") {
		t.Fatalf("hy2 hop: %v %v", o, nc.Warnings)
	}
	h1 := node.Node{Name: "H1", Type: node.TypeHysteria, Server: "h.example.com", Port: 443, Password: "a", UpMbps: 1, DownMbps: 2, TLS: &node.TLS{Enabled: true, ECH: &node.ECH{Enabled: true, Config: "QUJD"}}}
	nc, _ = NodeConfig(h1)
	tls := nc.Outbounds[0]["tls"].(obj)
	if tls["alpn"].([]string)[0] != "hysteria" || strings.Join(tls["ech"].(obj)["config"].([]string), "|") != "-----BEGIN ECH CONFIGS-----|QUJD|-----END ECH CONFIGS-----" {
		t.Fatalf("hysteria tls: %v", tls)
	}
}

// A proxy chain detours what dials the server: the ShadowTLS layer of a
// wrapped node, the endpoint of a WireGuard node.
func TestChainsOnShadowTLSAndWireGuard(t *testing.T) {
	m := build(t, `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - {name: S, type: shadowsocks, server: s.example.com, port: 443, method: 2022-blake3-aes-128-gcm, password: k, shadow_tls: {version: 3, password: st, sni: www.apple.com}}
  - {name: W, type: wireguard, server: 1.2.3.4, port: 51820, wireguard: {private_key: k, local_address: [10.0.0.2/32], peers: [{public_key: p}]}}
via:
  S: HK
  W: HK
groups:
  - {name: Proxy, type: select, proxies: [S, W, HK]}
rules: ["MATCH,Proxy"]
`, Options{})
	var ss, st map[string]any
	for _, o := range m["outbounds"].([]any) {
		switch o := o.(map[string]any); o["tag"] {
		case "S":
			ss = o
		case "S/shadow-tls":
			st = o
		}
	}
	wg := m["endpoints"].([]any)[0].(map[string]any)
	if ss["detour"] != "S/shadow-tls" || st["detour"] != "HK" || wg["detour"] != "HK" {
		t.Fatalf("ss %v\nshadowtls %v\nwireguard %v", ss, st, wg)
	}
}

// "auto" over TLS is sent as aes-128-gcm: sing-box would turn it into
// "zero", which Xray-family servers refuse (#356). Explicit ciphers, and
// auto without TLS, stay as given.
func TestVMessSecurity(t *testing.T) {
	tls := &node.TLS{Enabled: true, SNI: "v.example.com"}
	reality := &node.TLS{Enabled: true, SNI: "v.example.com", Reality: &node.Reality{PublicKey: "pk"}}
	ws := &node.Transport{Type: "ws", Path: "/html"}
	for _, c := range []struct {
		name, security string
		tls            *node.TLS
		transport      *node.Transport
		want           string
	}{
		{"auto tls", "auto", tls, nil, "aes-128-gcm"},
		{"auto tls ws", "auto", tls, ws, "aes-128-gcm"},
		{"AUTO tls", "AUTO", tls, ws, "aes-128-gcm"},
		{"empty tls", "", tls, nil, "aes-128-gcm"},
		{"auto reality", "auto", reality, nil, "aes-128-gcm"},
		{"auto tls off", "auto", &node.TLS{Enabled: false}, ws, "auto"},
		{"auto plain", "auto", nil, ws, "auto"},
		{"empty plain", "", nil, nil, "auto"},
		{"zero tls", "zero", tls, ws, "zero"},
		{"none tls", "none", tls, nil, "none"},
		{"gcm tls", "aes-128-gcm", tls, nil, "aes-128-gcm"},
		{"chacha tls", "chacha20-poly1305", tls, ws, "chacha20-poly1305"},
		{"chacha plain", "chacha20-poly1305", nil, nil, "chacha20-poly1305"},
		{"cfb plain", "aes-128-cfb", nil, nil, "aes-128-cfb"},
	} {
		n := node.Node{Name: "V", Type: node.TypeVMess, Server: "v.example.com", Port: 443, UUID: "b831381d-6324-4d53-ad4f-8cda48b30811",
			Security: c.security, TLS: c.tls, Transport: c.transport}
		o, err := Outbound(n)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if o["security"] != c.want {
			t.Errorf("%s: security %v, want %s", c.name, o["security"], c.want)
		}
		if n.Security != c.security {
			t.Errorf("%s: node changed to %q", c.name, n.Security)
		}
	}
}

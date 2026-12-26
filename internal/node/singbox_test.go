package node

import (
	"strings"
	"testing"
)

// A provider's "sing-box" subscription: a whole config, as the official
// sing-box apps take (all made up).
const providerSingBox = `{
  "log": {"level": "warn"},
  "dns": {"servers": [{"tag": "remote", "address": "https://1.1.1.1/dns-query", "detour": "Proxy"}]},
  "inbounds": [{"type": "tun", "tag": "tun-in", "address": ["172.19.0.1/30"], "auto_route": true}],
  "outbounds": [
    {"type": "selector", "tag": "Proxy", "outbounds": ["Auto", "🇯🇵 Tokyo", "🇺🇸 LA"]},
    {"type": "urltest", "tag": "Auto", "outbounds": ["🇯🇵 Tokyo", "🇺🇸 LA"]},
    {"type": "vless", "tag": "🇯🇵 Tokyo", "server": "jp.example.com", "server_port": 443, "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811",
     "flow": "xtls-rprx-vision", "packet_encoding": "xudp",
     "tls": {"enabled": true, "server_name": "www.apple.com", "utls": {"enabled": true, "fingerprint": "chrome"},
             "reality": {"enabled": true, "public_key": "PUBKEY", "short_id": "6ba8"}},
     "multiplex": {"enabled": false}},
    {"type": "hysteria2", "tag": "🇺🇸 LA", "server": "us.example.com", "server_port": 443, "password": "hy-secret",
     "server_ports": "20000:30000", "hop_interval": "30s", "tls": {"enabled": true, "server_name": "us.example.com", "alpn": "h3"}},
    {"type": "hysteria", "tag": "HK v1", "server": "hk.example.com", "server_port": 443, "up": "30 Mbps", "down": "1 Gbps",
     "auth": "YXV0aC1zZWNyZXQ=", "tls": {"enabled": true, "alpn": ["hysteria"]}},
    {"type": "trojan", "tag": "SG", "server": "sg.example.com", "server_port": 443, "password": "trojan-secret",
     "tls": {"enabled": true}, "transport": {"type": "ws", "path": "/t", "headers": {"Host": ["sg-cdn.example.com"]}}},
    {"type": "shadowsocks", "tag": "TW", "server": "127.0.0.1", "server_port": 1, "method": "2022-blake3-aes-128-gcm",
     "password": "MDEyMzQ1Njc4OWFiY2RlZg==", "detour": "TW-stls", "udp_over_tcp": {"enabled": true, "version": 2}},
    {"type": "shadowtls", "tag": "TW-stls", "server": "tw.example.com", "server_port": 443, "version": 3, "password": "stls-secret",
     "tls": {"enabled": true, "server_name": "www.microsoft.com", "utls": {"enabled": true, "fingerprint": "safari"}}},
    {"type": "wireguard", "tag": "WARP", "server": "162.159.192.1", "server_port": 2408, "local_address": ["172.16.0.2/32"],
     "private_key": "wg-private-secret", "peer_public_key": "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=", "reserved": [1, 2, 3], "mtu": 1280},
    {"type": "vmess", "tag": "Chained", "server": "c.example.com", "server_port": 443, "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811", "detour": "SG"},
    {"type": "vmess", "tag": "Via direct", "server": "d.example.com", "server_port": 80, "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811", "detour": "direct"},
    {"type": "tor", "tag": "Tor"},
    {"type": "socks", "tag": "Old SOCKS", "server": "s.example.com", "server_port": 1080, "version": "4a"},
    {"type": "vless", "tag": "QUIC", "server": "q.example.com", "server_port": 443, "uuid": "b831381d-6324-4d53-ad4f-8cda48b30811",
     "tls": {"enabled": true}, "transport": {"type": "quic"}},
    {"type": "shadowtls", "tag": "Lonely stls", "server": "x.example.com", "server_port": 443, "version": 3, "password": "p", "tls": {"enabled": true}},
    {"type": "direct", "tag": "direct"},
    {"type": "block", "tag": "block"},
    {"type": "dns", "tag": "dns-out"}
  ],
  "endpoints": [
    {"type": "wireguard", "tag": "Home WG", "address": ["10.8.0.2/32"], "private_key": "wg2-secret",
     "peers": [{"address": "home.example.com", "port": 51820, "public_key": "pub", "allowed_ips": ["10.8.0.0/24"]}]},
    {"type": "tailscale", "tag": "ts"}
  ],
  "route": {"final": "Proxy"}
}`

func TestParseSingBoxProviderConfig(t *testing.T) {
	res, err := ParseSubscription([]byte(providerSingBox))
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != FormatSingBox {
		t.Fatalf("format %q", res.Format)
	}
	byName := map[string]Node{}
	var names []string
	for _, n := range res.Nodes {
		byName[n.Name] = n
		names = append(names, n.Name)
	}
	if got, want := strings.Join(names, ","), "🇯🇵 Tokyo,🇺🇸 LA,HK v1,SG,TW,WARP,Via direct,Home WG"; got != want {
		t.Fatalf("nodes %s, want %s", got, want)
	}
	jp := byName["🇯🇵 Tokyo"]
	if jp.Type != TypeVLESS || jp.Flow != "xtls-rprx-vision" || jp.TLS == nil || jp.TLS.Reality == nil || jp.TLS.Reality.PublicKey != "PUBKEY" ||
		jp.TLS.Fingerprint != "chrome" || jp.TLS.SNI != "www.apple.com" {
		t.Errorf("vless reality: %+v %+v", jp, jp.TLS)
	}
	la := byName["🇺🇸 LA"]
	if len(la.Ports) != 1 || la.Ports[0] != "20000-30000" || la.HopInterval != "30s" || la.TLS.SNI != "" || len(la.TLS.ALPN) != 1 {
		t.Errorf("hysteria2: ports %v hop %q tls %+v", la.Ports, la.HopInterval, la.TLS)
	}
	hk := byName["HK v1"]
	if hk.UpMbps != 30 || hk.DownMbps != 1000 || hk.Password != "auth-secret" || len(hk.TLS.ALPN) != 0 {
		t.Errorf("hysteria: up %d down %d auth %q alpn %v", hk.UpMbps, hk.DownMbps, hk.Password, hk.TLS.ALPN)
	}
	if sg := byName["SG"]; sg.Transport == nil || sg.Transport.Host != "sg-cdn.example.com" || sg.Transport.Path != "/t" {
		t.Errorf("trojan ws: %+v", sg.Transport)
	}
	tw := byName["TW"]
	if tw.Server != "tw.example.com" || tw.Port != 443 || !tw.UDPOverTCP || tw.ShadowTLS == nil ||
		*tw.ShadowTLS != (ShadowTLS{Version: 3, Password: "stls-secret", SNI: "www.microsoft.com", Fingerprint: "safari"}) {
		t.Errorf("shadowsocks over shadowtls: %+v %+v", tw, tw.ShadowTLS)
	}
	warp := byName["WARP"]
	if warp.Server != "162.159.192.1" || warp.Port != 2408 || warp.WireGuard.MTU != 1280 || len(warp.WireGuard.Peers) != 1 ||
		warp.WireGuard.Peers[0].PublicKey == "" || len(warp.WireGuard.Peers[0].Reserved) != 3 {
		t.Errorf("legacy wireguard outbound: %+v %+v", warp, warp.WireGuard)
	}
	if home := byName["Home WG"]; home.Server != "home.example.com" || home.Port != 51820 || home.WireGuard.Peers[0].AllowedIPs[0] != "10.8.0.0/24" {
		t.Errorf("wireguard endpoint: %+v %+v", home, home.WireGuard)
	}
	skipped := map[string]string{}
	for _, s := range res.Skipped {
		skipped[s.Item] = s.Reason
	}
	for item, reason := range map[string]string{
		"vmess Chained":         "proxy chains",
		"tor Tor":               `type "tor" is not supported`,
		"socks Old SOCKS":       "SOCKS4a is not supported",
		"vless QUIC":            `transport "quic" is not supported`,
		"shadowtls Lonely stls": "none dials through it",
		"tailscale ts":          `endpoint type "tailscale"`,
	} {
		if !strings.Contains(skipped[item], reason) {
			t.Errorf("skipped %q: %q, want %q", item, skipped[item], reason)
		}
	}
	if len(res.Skipped) != 6 {
		t.Errorf("skipped %v", res.Skipped)
	}
}

// A bare list of outbounds, as some providers serve; and JSON that is not
// a sing-box config gets a plain error.
func TestParseSingBoxOutboundList(t *testing.T) {
	res, err := ParseSubscription([]byte(`[{"type":"trojan","tag":"T","server":"t.example.com","server_port":443,"password":"p","tls":{"enabled":true}},{"type":"direct","tag":"d"}]`))
	if err != nil || res.Format != FormatSingBox || len(res.Nodes) != 1 || res.Nodes[0].Name != "T" {
		t.Fatalf("%+v %v", res, err)
	}
	for body, want := range map[string]string{
		`{"servers":[{"server":"x"}]}`:                "not a sing-box config",
		`{"outbounds":[{"type":"direct","tag":"d"}]}`: "no proxy outbounds",
	} {
		if _, err := ParseSubscription([]byte(body)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
	// A tag-less outbound is named by its type and address; a node that
	// fails its checks is skipped with the reason.
	res, err = ParseSubscription([]byte(`{"outbounds":[{"type":"trojan","server":"t.example.com","server_port":443,"password":"p"},{"type":"vless","tag":"NoUUID","server":"v.example.com","server_port":443}]}`))
	if err != nil || len(res.Nodes) != 1 || res.Nodes[0].Name != "trojan t.example.com:443" || len(res.Skipped) != 1 || !strings.Contains(res.Skipped[0].Reason, "uuid") {
		t.Fatalf("%+v %v", res, err)
	}
}

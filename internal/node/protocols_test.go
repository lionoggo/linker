package node

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Made-up credentials only.
const (
	tUUID  = "b831381d-6324-4d53-ad4f-8cda48b30811"
	tKey1  = "MDEyMzQ1Njc4OWFiY2RlZg=="                     // 16 bytes
	tWGKey = "YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=" // 32 bytes
	tWGPub = "YmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmJiYmI="
	tECH   = "AEX+DQBBAQAgACBmYWtlZmFrZWZha2VmYWtlZmFrZWZha2VmYWtlZmFrZQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA="
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestShareLinksForEveryProtocol(t *testing.T) {
	q := url.QueryEscape
	stls := b64(`{"version":"3","host":"www.apple.com","password":"st-pw"}`)
	vmess := func(m map[string]any) string { b, _ := json.Marshal(m); return "vmess://" + b64(string(b)) }
	for _, c := range []struct {
		link  string
		check func(n *Node) string // returns what is wrong
	}{
		{"ss://2022-blake3-aes-128-gcm:" + q(tKey1+":"+tKey1) + "@1.2.3.4:8388#SS2022", func(n *Node) string {
			return want(n.Type == TypeShadowsocks && n.Method == "2022-blake3-aes-128-gcm" && n.Password == tKey1+":"+tKey1, "ss2022 multi-user key")
		}},
		{"ss://" + b64("2022-blake3-aes-128-gcm:"+tKey1) + "@s.example.com:443?shadow-tls=" + q(stls) + "#STLS", func(n *Node) string {
			return want(n.ShadowTLS != nil && n.ShadowTLS.Version == 3 && n.ShadowTLS.SNI == "www.apple.com" && n.ShadowTLS.Password == "st-pw", "shadow-tls")
		}},
		{"vless://" + tUUID + "@v.example.com:443?security=reality&pbk=PUBKEY&sid=6ba8&sni=www.apple.com&flow=xtls-rprx-vision&type=tcp#R", func(n *Node) string {
			return want(n.Flow == "xtls-rprx-vision" && n.TLS.Reality.PublicKey == "PUBKEY" && n.TLS.Fingerprint == "chrome", "reality vision")
		}},
		{"vless://" + tUUID + "@v.example.com:443?security=tls&type=ws&path=%2Fws&host=cdn.example.com&ech=" + q(tECH) + "#WS-ECH", func(n *Node) string {
			return want(n.Transport.Type == "ws" && n.Transport.Host == "cdn.example.com" && n.TLS.ECH != nil && n.TLS.ECH.Config == tECH, "ws + ech config")
		}},
		{"vless://" + tUUID + "@v.example.com:443?security=tls&type=grpc&serviceName=gun&ech=1#GRPC", func(n *Node) string {
			return want(n.Transport.ServiceName == "gun" && n.TLS.ECH != nil && n.TLS.ECH.Config == "", "grpc + ech from DNS")
		}},
		{"vless://" + tUUID + "@v.example.com:80?type=httpupgrade&path=%2Fup&host=v.example.com#UP", func(n *Node) string {
			return want(n.Transport.Type == "httpupgrade" && n.TLS == nil, "httpupgrade")
		}},
		{vmess(map[string]any{"ps": "VM-H2", "add": "v.example.com", "port": "443", "id": tUUID, "aid": "64", "net": "h2", "path": "/h2", "host": "v.example.com", "tls": "tls"}), func(n *Node) string {
			return want(n.Type == TypeVMess && n.AlterID == 64 && n.Transport.Type == "http" && n.TLS != nil, "vmess h2 alterId")
		}},
		{vmess(map[string]any{"ps": "VM-GRPC", "add": "v.example.com", "port": 443, "id": tUUID, "aid": 0, "net": "grpc", "path": "svc", "tls": "tls"}), func(n *Node) string {
			return want(n.Transport.Type == "grpc" && n.Transport.ServiceName == "svc", "vmess grpc")
		}},
		{"trojan://pw@t.example.com:443?type=ws&path=%2Fws&host=t.example.com#TWS", func(n *Node) string {
			return want(n.Type == TypeTrojan && n.Transport.Type == "ws" && n.TLS.Enabled, "trojan ws")
		}},
		{"trojan://pw@t.example.com:443?type=grpc&serviceName=gun&sni=t.example.com#TGRPC", func(n *Node) string {
			return want(n.Transport.ServiceName == "gun", "trojan grpc")
		}},
		{"hysteria2://pw@h.example.com:443,20000-30000/?obfs=salamander&obfs-password=ob&sni=h.example.com#HOP", func(n *Node) string {
			return want(n.Port == 443 && reflect.DeepEqual(n.Ports, []string{"443", "20000-30000"}) && n.Obfs == "salamander" && n.Server == "h.example.com", fmt.Sprintf("hy2 port hopping: %d %v", n.Port, n.Ports))
		}},
		{"hy2://pw@[2001:db8::1]:20000-30000?insecure=1#HOP6", func(n *Node) string {
			return want(n.Server == "2001:db8::1" && n.Port == 20000 && reflect.DeepEqual(n.Ports, []string{"20000-30000"}), "hy2 IPv6 hopping")
		}},
		{"hy2://pw@h.example.com:443?mport=20000-30000&upmbps=30&downmbps=100#MPORT", func(n *Node) string {
			return want(reflect.DeepEqual(n.Ports, []string{"20000-30000"}) && n.UpMbps == 30 && n.DownMbps == 100, "hy2 mport")
		}},
		{"hysteria://h1.example.com:443?protocol=udp&auth=a&peer=h1.example.com&insecure=1&upmbps=20&downmbps=100&obfs=xplus&obfsParam=x#HY1", func(n *Node) string {
			return want(n.Type == TypeHysteria && n.Password == "a" && n.ObfsPassword == "x" && n.UpMbps == 20 && n.TLS.Insecure, "hysteria v1")
		}},
		{"tuic://" + tUUID + ":pw@tu.example.com:443?congestion_control=bbr&alpn=h3&reduce_rtt=1&udp_relay_mode=quic#T", func(n *Node) string {
			return want(n.Type == TypeTUIC && n.ZeroRTT && n.Congestion == "bbr" && n.Password == "pw", "tuic v5")
		}},
		{"anytls://pw@a.example.com:443?sni=a.example.com&insecure=1&fp=chrome#A", func(n *Node) string {
			return want(n.Type == TypeAnyTLS && n.Password == "pw" && n.TLS.Insecure && n.TLS.Fingerprint == "chrome", "anytls")
		}},
		{"wireguard://" + q(tWGKey) + "@162.159.192.1:2408?publickey=" + q(tWGPub) + "&address=" + q("172.16.0.2/32,2606:4700::2/128") + "&reserved=1,2,3&mtu=1280#WG", func(n *Node) string {
			w := n.WireGuard
			return want(n.Type == TypeWireGuard && w.PrivateKey == tWGKey && len(w.LocalAddress) == 2 && w.MTU == 1280 && w.Peers[0].PublicKey == tWGPub && reflect.DeepEqual(w.Peers[0].Reserved, []int{1, 2, 3}), "wireguard")
		}},
		{"wg://" + q(tWGKey) + "@wg.example.com:51820?publickey=" + q(tWGPub) + "&address=10.0.0.2&reserved=" + q(b64("\x01\x02\x03")) + "#WG2", func(n *Node) string {
			return want(reflect.DeepEqual(n.WireGuard.Peers[0].Reserved, []int{1, 2, 3}), "wg base64 reserved")
		}},
		{"ssh://root:pw@ssh.example.com:2222#SSH", func(n *Node) string {
			return want(n.Type == TypeSSH && n.Username == "root" && n.Password == "pw" && n.Port == 2222 && n.TLS == nil, "ssh")
		}},
	} {
		n, err := ParseURI(c.link)
		if err != nil {
			t.Errorf("%s: %v", truncate(c.link), err)
			continue
		}
		if msg := c.check(n); msg != "" {
			t.Errorf("%s: %s: %+v", truncate(c.link), msg, n)
		}
	}
	skips := map[string]string{
		"trojan://pw@t.example.com:443?type=xhttp#X":                                            "VLESS only",
		"naive+https://u:p@n.example.com:443#N":                                                 "not supported yet",
		"hysteria://h.example.com:443?protocol=faketcp&auth=a&upmbps=1":                         "faketcp",
		"wireguard://" + q(tWGKey) + "@1.2.3.4:51820?publickey=x&address=10.0.0.2&reserved=1,2": "three bytes",
	}
	if !XHTTPBuilt {
		skips["vless://"+tUUID+"@v.example.com:443?type=xhttp#X"] = "this build"
	}
	for link, reason := range skips {
		if _, err := ParseURI(link); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: err %v, want %q", truncate(link), err, reason)
		}
	}
}

func want(ok bool, what string) string {
	if ok {
		return ""
	}
	return what
}

// A base64 subscription mixing every new link type.
func TestBase64SubscriptionWithNewTypes(t *testing.T) {
	q := url.QueryEscape
	links := []string{
		"ss://2022-blake3-aes-128-gcm:" + q(tKey1) + "@1.2.3.4:8388#SS2022",
		"hysteria2://pw@h.example.com:443,20000-30000/?sni=h.example.com#HY2",
		"hysteria://h.example.com:443?auth=a&upmbps=10&downmbps=50#HY1",
		"anytls://pw@a.example.com:443#ANYTLS",
		"wireguard://" + q(tWGKey) + "@1.2.3.4:51820?publickey=" + q(tWGPub) + "&address=10.0.0.2#WG",
		"ssh://root:pw@ssh.example.com:22#SSH",
		"tuic://" + tUUID + ":pw@t.example.com:443?reduce_rtt=1#TUIC",
		"vless://" + tUUID + "@v.example.com:443?type=xhttp#XHTTP",
	}
	res, err := ParseSubscription([]byte(base64.StdEncoding.EncodeToString([]byte(strings.Join(links, "\n")))))
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, n := range res.Nodes {
		types = append(types, n.Type)
	}
	wantTypes := "shadowsocks hysteria2 hysteria anytls wireguard ssh tuic"
	if XHTTPBuilt {
		wantTypes += " vless"
	}
	if strings.Join(types, " ") != wantTypes {
		t.Fatalf("types: %v", types)
	}
	if XHTTPBuilt {
		if len(res.Skipped) != 0 {
			t.Fatalf("skipped: %+v", res.Skipped)
		}
	} else if len(res.Skipped) != 1 || res.Skipped[0].Code != SkipXHTTP || res.Skipped[0].Item != "XHTTP" {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
}

func TestClashProxiesForEveryProtocol(t *testing.T) {
	yaml := clashFixture()
	res, err := ParseSubscription([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Node{}
	for _, n := range res.Nodes {
		got[n.Name] = n
	}
	check := func(name string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s: %+v", name, got[name])
		}
	}
	check("SS2022", got["SS2022"].Method == "2022-blake3-aes-128-gcm")
	st := got["SS-STLS"].ShadowTLS
	check("SS-STLS", st != nil && st.Version == 3 && st.SNI == "www.apple.com" && st.Password == "st-pw" && st.Fingerprint == "chrome")
	check("VLESS-R", got["VLESS-R"].TLS.Reality != nil && got["VLESS-R"].TLS.Fingerprint == "safari" && got["VLESS-R"].Flow == "xtls-rprx-vision")
	ws := got["VLESS-WS"].Transport
	check("VLESS-WS", ws.Host == "cdn.example.com" && ws.Headers["User-Agent"] == "test" && ws.MaxEarlyData == 2048 && ws.EarlyDataHeader == "Sec-WebSocket-Protocol" && got["VLESS-WS"].TLS.ECH.Config == tECH)
	check("VMESS-H2", got["VMESS-H2"].GlobalPadding && got["VMESS-H2"].AuthenticatedLength && got["VMESS-H2"].Transport.Type == "http")
	check("VMESS-GRPC", got["VMESS-GRPC"].AlterID == 64 && got["VMESS-GRPC"].Transport.ServiceName == "gun")
	check("TROJAN-WS", got["TROJAN-WS"].Transport.Path == "/tw" && got["TROJAN-WS"].TLS.SNI == "t.example.com")
	check("TROJAN-GRPC", got["TROJAN-GRPC"].Transport.Type == "grpc")
	hy2 := got["HY2"]
	check("HY2", reflect.DeepEqual(hy2.Ports, []string{"20000-30000", "40000"}) && hy2.HopInterval == "30s" && hy2.UpMbps == 30 && hy2.DownMbps == 1000)
	check("HY1", got["HY1"].Type == TypeHysteria && got["HY1"].Password == "a" && got["HY1"].ObfsPassword == "x" && got["HY1"].DownMbps == 100 && got["HY1"].TLS.Insecure)
	check("TUIC5", got["TUIC5"].ZeroRTT && got["TUIC5"].Heartbeat == "10000ms" && got["TUIC5"].UDPRelayMode == "native")
	check("ANYTLS", got["ANYTLS"].Type == TypeAnyTLS && got["ANYTLS"].IdleSessionTimeout == "30s" && got["ANYTLS"].MinIdleSession == 2 && got["ANYTLS"].TLS.Fingerprint == "chrome")
	wg := got["WG"].WireGuard
	check("WG", wg != nil && reflect.DeepEqual(wg.LocalAddress, []string{"172.16.0.2/32", "2606:4700::2/128"}) && wg.Peers[0].Server == "" && reflect.DeepEqual(wg.Peers[0].Reserved, []int{1, 2, 3}) && wg.MTU == 1280)
	wm := got["WG-MULTI"].WireGuard
	check("WG-MULTI", wm != nil && len(wm.Peers) == 2 && wm.Peers[0].PreSharedKey == tKey1 && reflect.DeepEqual(wm.Peers[0].Reserved, []int{1, 2, 3}) && got["WG-MULTI"].Server == "wg1.example.com")
	check("SSH", got["SSH"].Username == "root" && got["SSH"].HostKey[0] == "ssh-ed25519 AAAA")
	check("SNELL4", got["SNELL4"].Version == 4 && got["SNELL4"].Obfs == "tls" && got["SNELL4"].ObfsHost == "www.bing.com")
	check("SNELL6", got["SNELL6"].Version == 6)
	check("AWG", got["AWG"].WireGuard != nil && got["AWG"].WireGuard.Amnezia != nil && got["AWG"].WireGuard.Amnezia.Jc == 4)

	skipped := map[string]string{}
	for _, s := range res.Skipped {
		skipped[s.Item] = s.Reason
	}
	for name, reason := range map[string]string{
		"SNELL3": "version 3 is not supported", "SNELL-OLD": "version 1 is not supported", "TUIC4": "TUIC v4",
		"HY1-TCP": "faketcp", "NAIVE": "not supported yet",
	} {
		if !strings.Contains(skipped[name], reason) {
			t.Errorf("%s: skipped reason %q, want %q", name, skipped[name], reason)
		}
	}
	codes := map[string]string{}
	for _, s := range res.Skipped {
		codes[s.Item] = s.Code
		if strings.Contains(s.Reason, "clash proxy") {
			t.Errorf("%s: the reason repeats the name: %q", s.Item, s.Reason)
		}
	}
	wantXHTTP, wantNodes := SkipXHTTP, 18
	if XHTTPBuilt {
		wantXHTTP, wantNodes = "", 19
	}
	if codes["XHTTP"] != wantXHTTP || codes["NAIVE"] != "" {
		t.Errorf("codes: %v", codes)
	}
	if len(res.Nodes) != wantNodes {
		t.Errorf("imported %d nodes, want %d; skipped %v", len(res.Nodes), wantNodes, skipped)
	}
}

func TestRedactedMasksEverySecret(t *testing.T) {
	n := Node{
		Name: "x", Type: TypeWireGuard, UUID: "u", Password: "p", ObfsPassword: "o",
		PrivateKey: "ssh-key", PrivateKeyPassphrase: "pp",
		WireGuard: &WireGuard{PrivateKey: "wg-priv", Peers: []WireGuardPeer{{PublicKey: "pub", PreSharedKey: "psk"}}},
		ShadowTLS: &ShadowTLS{Password: "st"},
	}
	r := n.Redacted()
	b, _ := json.Marshal(r)
	for _, secret := range []string{`"u"`, `"p"`, `"o"`, "ssh-key", `"pp"`, "wg-priv", `"psk"`, `"st"`} {
		if strings.Contains(string(b), secret) {
			t.Errorf("redacted node shows %s: %s", secret, b)
		}
	}
	if !strings.Contains(string(b), `"pub"`) {
		t.Errorf("public key should stay visible: %s", b)
	}
	// The original is untouched.
	if n.WireGuard.PrivateKey != "wg-priv" || n.WireGuard.Peers[0].PreSharedKey != "psk" || n.ShadowTLS.Password != "st" {
		t.Fatalf("Redacted changed the original: %+v", n)
	}
}

// clashFixture is a Clash config with every proxy type and option, and
// the unsupported cases; all made up.
func clashFixture() string {
	return fmt.Sprintf(`
proxies:
  - {name: SS2022, type: ss, server: s.example.com, port: 8388, cipher: 2022-blake3-aes-128-gcm, password: "%[1]s"}
  - {name: SS-STLS, type: ss, server: s.example.com, port: 443, cipher: 2022-blake3-aes-128-gcm, password: "%[1]s", client-fingerprint: chrome, plugin: shadow-tls, plugin-opts: {host: www.apple.com, password: st-pw, version: 3}}
  - {name: VLESS-R, type: vless, server: v.example.com, port: 443, uuid: %[2]s, flow: xtls-rprx-vision, tls: true, servername: www.apple.com, client-fingerprint: safari, reality-opts: {public-key: PUBKEY, short-id: 6ba8}}
  - {name: VLESS-WS, type: vless, server: v.example.com, port: 443, uuid: %[2]s, tls: true, network: ws, ws-opts: {path: /ws, headers: {Host: cdn.example.com, User-Agent: test}, max-early-data: 2048, early-data-header-name: Sec-WebSocket-Protocol}, ech-opts: {enable: true, config: "%[3]s"}}
  - {name: VMESS-H2, type: vmess, server: v.example.com, port: 443, uuid: %[2]s, alterId: 0, cipher: auto, tls: true, network: h2, h2-opts: {host: [v.example.com], path: /h2}, global-padding: true, authenticated-length: true}
  - {name: VMESS-GRPC, type: vmess, server: v.example.com, port: 443, uuid: %[2]s, alterId: 64, cipher: auto, tls: true, network: grpc, grpc-opts: {grpc-service-name: gun}}
  - {name: TROJAN-WS, type: trojan, server: t.example.com, port: 443, password: pw, sni: t.example.com, network: ws, ws-opts: {path: /tw}}
  - {name: TROJAN-GRPC, type: trojan, server: t.example.com, port: 443, password: pw, network: grpc, grpc-opts: {grpc-service-name: gun}}
  - {name: HY2, type: hysteria2, server: h.example.com, port: 443, password: pw, ports: "20000-30000,40000", hop-interval: 30, obfs: salamander, obfs-password: ob, up: "30 Mbps", down: 1 Gbps, sni: h.example.com}
  - {name: HY1, type: hysteria, server: h1.example.com, port: 443, auth-str: a, obfs: x, protocol: udp, up: "20 Mbps", down: "100 Mbps", ports: "40000-41000", skip-cert-verify: true}
  - {name: TUIC5, type: tuic, server: tu.example.com, port: 443, uuid: %[2]s, password: pw, congestion-controller: bbr, udp-relay-mode: native, reduce-rtt: true, heartbeat-interval: 10000, alpn: [h3]}
  - {name: ANYTLS, type: anytls, server: a.example.com, port: 443, password: pw, client-fingerprint: chrome, sni: a.example.com, idle-session-check-interval: 30, idle-session-timeout: 30, min-idle-session: 2}
  - {name: WG, type: wireguard, server: 162.159.192.1, port: 2408, ip: 172.16.0.2, ipv6: "2606:4700::2", private-key: "%[4]s", public-key: "%[5]s", reserved: [1, 2, 3], mtu: 1280}
  - name: WG-MULTI
    type: wireguard
    ip: 10.0.0.2/32
    private-key: "%[4]s"
    peers:
      - {server: wg1.example.com, port: 51820, public-key: "%[5]s", pre-shared-key: "%[1]s", allowed-ips: [10.0.0.0/24], reserved: "AQID"}
      - {server: wg2.example.com, port: 51820, public-key: "%[5]s", allowed-ips: [0.0.0.0/0]}
  - {name: SSH, type: ssh, server: ssh.example.com, port: 22, username: root, password: pw, host-key: ["ssh-ed25519 AAAA"], host-key-algorithms: [ssh-ed25519]}
  - {name: SNELL4, type: snell, server: sn.example.com, port: 443, psk: psk, version: 4, obfs-opts: {mode: tls, host: www.bing.com}}
  - {name: SNELL6, type: snell, server: sn.example.com, port: 443, psk: psk, version: 6}
  - {name: SNELL3, type: snell, server: sn.example.com, port: 443, psk: psk, version: 3}
  - {name: SNELL-OLD, type: snell, server: sn.example.com, port: 443, psk: psk}
  - {name: TUIC4, type: tuic, server: tu.example.com, port: 443, token: tok}
  - {name: HY1-TCP, type: hysteria, server: h.example.com, port: 443, auth-str: a, protocol: faketcp, up: 10, down: 10}
  - {name: NAIVE, type: naive, server: n.example.com, port: 443, username: u, password: p}
  - {name: XHTTP, type: vless, server: v.example.com, port: 443, uuid: %[2]s, network: xhttp}
  - {name: AWG, type: wireguard, server: 1.2.3.4, port: 51820, ip: 10.0.0.2, private-key: "%[4]s", public-key: "%[5]s", amnezia-wg-option: {jc: 4}}
`, tKey1, tUUID, tECH, tWGKey, tWGPub)
}

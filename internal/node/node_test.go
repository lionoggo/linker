package node

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func TestParseURI(t *testing.T) {
	vmessJSON := `{"v":"2","ps":"JP vmess","add":"jp.example.com","port":"443","id":"b831381d-6324-4d53-ad4f-8cda48b30811","aid":"0","scy":"auto","net":"ws","type":"none","host":"cdn.example.com","path":"/ws","tls":"tls","sni":"","alpn":"h2,http/1.1","fp":"chrome"}`
	tests := []struct {
		name  string
		link  string
		check func(t *testing.T, n *Node)
	}{
		{
			name: "ss sip002 base64 userinfo",
			link: "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pa:ss")) + "@1.2.3.4:8388#HK%20SS",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Type, TypeShadowsocks)
				eq(t, n.Name, "HK SS")
				eq(t, n.Method, "aes-256-gcm")
				eq(t, n.Password, "pa:ss")
				eq(t, n.Port, 8388)
			},
		},
		{
			name: "ss 2022 plain userinfo with plugin",
			link: "ss://2022-blake3-aes-128-gcm:a2V5@ss.example.com:443/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dbing.com#n",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Method, "2022-blake3-aes-128-gcm")
				eq(t, n.Password, "a2V5")
				eq(t, n.Plugin, "obfs-local")
				eq(t, n.PluginOp, "obfs=http;obfs-host=bing.com")
			},
		},
		{
			name: "ss legacy fully encoded",
			link: "ss://" + base64.StdEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pw@5.6.7.8:443")) + "#legacy",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Server, "5.6.7.8")
				eq(t, n.Method, "chacha20-ietf-poly1305")
			},
		},
		{
			name: "vmess v2rayN json",
			link: "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmessJSON)),
			check: func(t *testing.T, n *Node) {
				eq(t, n.Type, TypeVMess)
				eq(t, n.Name, "JP vmess")
				eq(t, n.Port, 443)
				eq(t, n.Transport.Type, "ws")
				eq(t, n.Transport.Host, "cdn.example.com")
				eq(t, n.TLS.SNI, "cdn.example.com")
				eq(t, len(n.TLS.ALPN), 2)
			},
		},
		{
			name: "vless reality vision",
			link: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@us.example.com:443?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com&fp=safari&pbk=PUBKEY&sid=6ba85179&type=tcp#US%20Reality",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Type, TypeVLESS)
				eq(t, n.Flow, "xtls-rprx-vision")
				eq(t, n.TLS.SNI, "www.apple.com")
				eq(t, n.TLS.Fingerprint, "safari")
				eq(t, n.TLS.Reality.PublicKey, "PUBKEY")
				eq(t, n.TLS.Reality.ShortID, "6ba85179")
				if n.Transport != nil {
					t.Fatalf("tcp should have no transport")
				}
			},
		},
		{
			name: "vless grpc tls",
			link: "vless://uuid-1@g.example.com:443?security=tls&type=grpc&serviceName=gun&sni=g.example.com#grpc",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Transport.Type, "grpc")
				eq(t, n.Transport.ServiceName, "gun")
			},
		},
		{
			name: "trojan ws",
			link: "trojan://secret@t.example.com:443?type=ws&path=%2Fws&host=t.example.com&allowInsecure=1#Trojan",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Password, "secret")
				eq(t, n.TLS.Insecure, true)
				eq(t, n.TLS.SNI, "t.example.com")
				eq(t, n.Transport.Path, "/ws")
			},
		},
		{
			name: "hysteria2 with obfs",
			link: "hy2://pass@h.example.com:8443?obfs=salamander&obfs-password=ob&sni=h.example.com&insecure=1#Hy2",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Type, TypeHysteria2)
				eq(t, n.Obfs, "salamander")
				eq(t, n.ObfsPassword, "ob")
				eq(t, n.TLS.Enabled, true)
			},
		},
		{
			name: "tuic",
			link: "tuic://uuid-2:pw@tu.example.com:443?congestion_control=bbr&alpn=h3&sni=tu.example.com#TUIC",
			check: func(t *testing.T, n *Node) {
				eq(t, n.UUID, "uuid-2")
				eq(t, n.Password, "pw")
				eq(t, n.Congestion, "bbr")
				eq(t, n.TLS.ALPN[0], "h3")
			},
		},
		{
			name: "socks5 no name gets host:port",
			link: "socks5://u:p@10.0.0.1:1080",
			check: func(t *testing.T, n *Node) {
				eq(t, n.Name, "10.0.0.1:1080")
				eq(t, n.Username, "u")
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			n, err := ParseURI(tc.link)
			if err != nil {
				t.Fatalf("ParseURI: %v", err)
			}
			tc.check(t, n)
		})
	}
}

func TestParseURIErrors(t *testing.T) {
	for _, link := range []string{
		"not a link",
		"wireguard://x@y:1",
		"vless://@h.example.com:443",                   // no uuid
		"vless://u@h.example.com:443?type=kcp",         // unsupported transport
		"vless://u@h.example.com:443?security=reality", // reality without key
	} {
		if _, err := ParseURI(link); err == nil {
			t.Errorf("expected error for %q", link)
		}
	}
}

func TestParseSubscriptionBase64(t *testing.T) {
	list := strings.Join([]string{
		"trojan://a@x.example.com:443#A",
		"bogus://nope",
		"",
		"hy2://b@y.example.com:443#B",
	}, "\n")
	res, err := ParseSubscription([]byte(base64.StdEncoding.EncodeToString([]byte(list))))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, res.Format, FormatURIList)
	eq(t, len(res.Nodes), 2)
	eq(t, len(res.Skipped), 1)
}

const clashYAML = `
mode: rule
proxies:
  - {name: "HK 01", type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - name: JP vmess
    type: vmess
    server: jp.example.com
    port: 443
    uuid: b831381d-6324-4d53-ad4f-8cda48b30811
    alterId: 0
    cipher: auto
    tls: true
    servername: jp.example.com
    network: ws
    ws-opts:
      path: /ray
      headers:
        Host: jp.example.com
  - name: US reality
    type: vless
    server: us.example.com
    port: 443
    uuid: b831381d-6324-4d53-ad4f-8cda48b30811
    flow: xtls-rprx-vision
    tls: true
    servername: www.apple.com
    reality-opts: {public-key: PUBKEY, short-id: abcd}
    client-fingerprint: chrome
  - {name: SG hy2, type: hysteria2, server: sg.example.com, port: 443, password: pw, up: "50 Mbps", down: 200}
  - {name: weird, type: snell, server: s.example.com, port: 1, psk: x}
proxy-groups:
  - {name: Proxy, type: select, proxies: [Auto, "HK 01", JP vmess]}
  - {name: Auto, type: url-test, proxies: ["HK 01", JP vmess], url: "http://www.gstatic.com/generate_204", interval: 300}
rules:
  - DOMAIN-SUFFIX,google.com,Proxy
  - GEOIP,CN,DIRECT
  - MATCH,Proxy
`

func TestParseSubscriptionClash(t *testing.T) {
	res, err := ParseSubscription([]byte(clashYAML))
	if err != nil {
		t.Fatal(err)
	}
	eq(t, res.Format, FormatClash)
	eq(t, len(res.Nodes), 4)
	eq(t, len(res.Skipped), 1)
	eq(t, res.Nodes[1].Transport.Path, "/ray")
	eq(t, res.Nodes[2].TLS.Reality.ShortID, "abcd")
	eq(t, res.Nodes[3].UpMbps, 50)
	eq(t, res.Nodes[3].DownMbps, 200)
}

func TestDedupe(t *testing.T) {
	out := Dedupe([]Node{{Name: "A"}, {Name: "A"}, {Name: "B"}}, map[string]bool{"B": true})
	eq(t, out[0].Name, "A")
	eq(t, out[1].Name, "A 2")
	eq(t, out[2].Name, "B 2")
}

func TestRedacted(t *testing.T) {
	n := Node{Name: "x", UUID: "secret", Password: "p"}
	r := n.Redacted()
	eq(t, r.UUID, "***")
	eq(t, n.UUID, "secret")
}

func eq[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Secrets lists exactly what Redacted masks.
func TestSecretsMatchRedacted(t *testing.T) {
	n := Node{Name: "a", Type: "vless", Server: "s", Port: 1, UUID: "u-1", Password: "p-1", ObfsPassword: "o-1", PrivateKey: "k-1",
		WireGuard: &WireGuard{PrivateKey: "wk-1", Peers: []WireGuardPeer{{PreSharedKey: "psk-1"}}}, ShadowTLS: &ShadowTLS{Password: "st-1"}}
	got := strings.Join(n.Secrets(), ",")
	if got != "u-1,p-1,o-1,k-1,wk-1,psk-1,st-1" {
		t.Fatal(got)
	}
	b, _ := json.Marshal(n.Redacted())
	for _, s := range n.Secrets() {
		if strings.Contains(string(b), s) {
			t.Fatalf("Redacted keeps %q", s)
		}
	}
	if len((Node{Name: "x"}).Secrets()) != 0 {
		t.Fatal("empty node has secrets")
	}
}

// A node restored without credentials skips only the credential checks.
func TestValidateMissingCredentials(t *testing.T) {
	ok := []Node{
		{Name: "a", Type: TypeTrojan, Server: "192.0.2.1", Port: 443, MissingCredentials: true},
		{Name: "b", Type: TypeWireGuard, Server: "192.0.2.1", Port: 51820, MissingCredentials: true, WireGuard: &WireGuard{LocalAddress: []string{"10.0.0.2/32"}, Peers: []WireGuardPeer{{PublicKey: "k"}}}},
	}
	for _, n := range ok {
		if err := n.Validate(); err != nil {
			t.Errorf("%s: %v", n.Name, err)
		}
	}
	bad := []Node{
		{Name: "c", Type: "nonsense", Server: "192.0.2.1", Port: 443, MissingCredentials: true},
		{Name: "d", Type: TypeShadowsocks, Server: "192.0.2.1", Port: 443, MissingCredentials: true},                                                           // no method
		{Name: "e", Type: TypeShadowsocks, Server: "192.0.2.1", Port: 443, Method: "aes-128-gcm", MissingCredentials: true, ShadowTLS: &ShadowTLS{Version: 3}}, // no sni
	}
	for _, n := range bad {
		if err := n.Validate(); err == nil {
			t.Errorf("%s accepted", n.Name)
		}
	}
	n := Node{Name: "s", Type: TypeSOCKS, Server: "192.0.2.1", Port: 1080, MissingCredentials: true, MissingFields: []string{"password", "username"}}
	if n.Supplies(n.MissingFields) || n.Supplies(nil) {
		t.Fatal("supplies without the fields")
	}
	n.Username, n.Password = "u", "p"
	if !n.Supplies(n.MissingFields) {
		t.Fatal("does not supply with the fields")
	}
}

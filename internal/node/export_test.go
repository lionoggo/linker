package node

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// roundTripLinks covers every type and option a share link can carry.
func roundTripLinks() []string {
	q := url.QueryEscape
	stls := b64(`{"version":"3","host":"www.apple.com","password":"st-pw"}`)
	vmess := func(m map[string]any) string { b, _ := json.Marshal(m); return "vmess://" + b64(string(b)) }
	return []string{
		"ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:p@ss:word")) + "@1.2.3.4:8388#SS%20classic",
		"ss://2022-blake3-aes-128-gcm:" + q(tKey1+":"+tKey1) + "@1.2.3.4:8388#SS2022",
		"ss://" + b64("aes-256-gcm:pw") + "@s.example.com:443?plugin=" + q("obfs-local;obfs=tls;obfs-host=www.bing.com") + "&uot=1#OBFS",
		"ss://" + b64("2022-blake3-aes-128-gcm:"+tKey1) + "@s.example.com:443?shadow-tls=" + q(stls) + "#STLS",
		"vless://" + tUUID + "@v.example.com:443?security=reality&pbk=PUBKEY&sid=6ba8&sni=www.apple.com&flow=xtls-rprx-vision&type=tcp&fp=safari#R",
		"vless://" + tUUID + "@v.example.com:443?security=tls&type=ws&path=%2Fws%3Fed%3D2048&host=cdn.example.com&sni=cdn.example.com&ech=" + q(tECH) + "&alpn=h2,http/1.1#WS-ECH",
		"vless://" + tUUID + "@[2001:db8::1]:443?security=tls&type=grpc&serviceName=gun&ech=1&insecure=1#GRPC6",
		"vless://" + tUUID + "@v.example.com:80?type=httpupgrade&path=%2Fup&host=v.example.com#UP",
		"vless://" + tUUID + "@v.example.com:80?type=tcp&headerType=http&host=h.example.com&path=%2F#TCP-HTTP",
		vmess(map[string]any{"ps": "VM-H2", "add": "v.example.com", "port": "443", "id": tUUID, "aid": "64", "net": "h2", "path": "/h2", "host": "v.example.com", "tls": "tls", "sni": "v.example.com", "fp": "chrome", "alpn": "h2"}),
		vmess(map[string]any{"ps": "VM-GRPC", "add": "v.example.com", "port": 443, "id": tUUID, "aid": 0, "scy": "aes-128-gcm", "net": "grpc", "path": "svc", "tls": "tls"}),
		vmess(map[string]any{"ps": "VM-WS", "add": "v.example.com", "port": 80, "id": tUUID, "net": "ws", "path": "/vm", "host": "v.example.com"}),
		"trojan://p%40ss@t.example.com:443?type=ws&path=%2Fws&host=t.example.com#TWS",
		"trojan://pw@t.example.com:443?type=grpc&serviceName=gun&sni=t.example.com&fp=chrome#TGRPC",
		"trojan://pw@t.example.com:8080?security=none#PLAIN",
		"hysteria2://pw@h.example.com:443,20000-30000/?obfs=salamander&obfs-password=ob&sni=h.example.com&upmbps=30&downmbps=100#HOP",
		"hy2://user:pass@h.example.com:443?mport=20000-30000&insecure=1#MPORT",
		"hy2://pw@[2001:db8::1]:20000-30000?insecure=1#HOP6",
		"hysteria://h1.example.com:443?protocol=udp&auth=a&peer=h1.example.com&insecure=1&upmbps=20&downmbps=100&obfs=xplus&obfsParam=x&alpn=hysteria#HY1",
		"tuic://" + tUUID + ":pw@tu.example.com:443?congestion_control=bbr&alpn=h3&reduce_rtt=1&udp_relay_mode=quic&sni=tu.example.com#T",
		"anytls://pw@a.example.com:443?sni=a.example.com&insecure=1&fp=chrome#A",
		"wireguard://" + q(tWGKey) + "@162.159.192.1:2408?publickey=" + q(tWGPub) + "&address=" + q("172.16.0.2/32,2606:4700::2/128") + "&reserved=1,2,3&mtu=1280&presharedkey=" + q(tKey1) + "&allowedips=" + q("0.0.0.0/0") + "#WG",
		"ssh://root:pw@ssh.example.com:2222#SSH",
		"socks5://u:p@10.0.0.1:1080#SOCKS",
		"socks5://10.0.0.1:1080#SOCKS-NOAUTH",
		"https://u:p@proxy.example.com:443?sni=proxy.example.com#HTTPS",
		"http://10.0.0.2:8080#HTTP",
	}
}

func TestShareURIRoundTrip(t *testing.T) {
	for _, link := range roundTripLinks() {
		n1, err := ParseURI(link)
		if err != nil {
			t.Errorf("%s: parse: %v", truncate(link), err)
			continue
		}
		out, warns, err := ShareURI(*n1)
		if err != nil {
			t.Errorf("%s: export: %v", n1.Name, err)
			continue
		}
		if len(warns) > 0 {
			t.Errorf("%s: a node from a link should export without loss, got %v", n1.Name, warns)
		}
		n2, err := ParseURI(out)
		if err != nil {
			t.Errorf("%s: reparse %s: %v", n1.Name, out, err)
			continue
		}
		if !reflect.DeepEqual(n1, n2) {
			a, _ := json.Marshal(n1)
			b, _ := json.Marshal(n2)
			t.Errorf("%s: round trip changed the node\n  link %s\n  out  %s\n  was  %s\n  now  %s", n1.Name, link, out, a, b)
		}
	}
}

// clashRoundTrip writes a node as Clash YAML and reads it back.
func clashRoundTrip(t *testing.T, n Node) (*Node, error) {
	t.Helper()
	p, err := ToClash(n)
	if err != nil {
		return nil, err
	}
	b, err := yaml.Marshal(map[string]any{"proxies": []any{p}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := ParseSubscription(b)
	if err != nil {
		return nil, err
	}
	if len(res.Nodes) != 1 {
		return nil, fmt.Errorf("reparse: %+v\n%s", res.Skipped, b)
	}
	return &res.Nodes[0], nil
}

func TestClashRoundTrip(t *testing.T) {
	// Every proxy the Clash import test accepts.
	res, err := ParseSubscription([]byte(clashFixture()))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Nodes) < 17 {
		t.Fatalf("fixture: %d nodes", len(res.Nodes))
	}
	// And every node from a share link (Clash can hold everything a link can).
	nodes := res.Nodes
	for _, link := range roundTripLinks() {
		n, err := ParseURI(link)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, *n)
	}
	for _, n1 := range nodes {
		n2, err := clashRoundTrip(t, n1)
		if n1.Name == "PLAIN" { // trojan without TLS
			if err == nil || !strings.Contains(err.Error(), "always uses TLS") {
				t.Errorf("PLAIN: want a clear reason, got %v", err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", n1.Name, err)
			continue
		}
		if !reflect.DeepEqual(&n1, n2) {
			a, _ := json.Marshal(n1)
			b, _ := json.Marshal(n2)
			t.Errorf("%s: Clash round trip changed the node\n  was %s\n  now %s", n1.Name, a, b)
		}
	}
}

func TestExportLimits(t *testing.T) {
	_, _, err := ShareURI(Node{Name: "S", Type: TypeSnell, Server: "s", Port: 1, Password: "p", Version: 4})
	var noLink ErrNoShareLink
	if !errors.As(err, &noLink) || !strings.Contains(err.Error(), "Clash") {
		t.Fatalf("snell link: %v", err)
	}
	wg := Node{Name: "W", Type: TypeWireGuard, Server: "1.2.3.4", Port: 51820, WireGuard: &WireGuard{PrivateKey: "k", LocalAddress: []string{"10.0.0.2/32"},
		Peers: []WireGuardPeer{{PublicKey: "a"}, {Server: "2.3.4.5", Port: 51820, PublicKey: "b"}}}}
	if _, warns, err := ShareURI(wg); err != nil || len(warns) != 1 || !strings.Contains(warns[0], "one peer") {
		t.Fatalf("multi-peer wireguard: %v %v", warns, err)
	}
	vm := Node{Name: "V", Type: TypeVMess, Server: "v", Port: 1, UUID: "u", GlobalPadding: true,
		Transport: &Transport{Type: "ws", Headers: map[string]string{"X": "y"}, MaxEarlyData: 2048}}
	if _, warns, _ := ShareURI(vm); len(warns) != 3 {
		t.Fatalf("vmess lossy fields: %v", warns)
	}
	if _, err := ToClash(Node{Name: "X", Type: "naive"}); err == nil {
		t.Fatal("naive should have no Clash form")
	}
}

func TestPlaceholdersHideSecretsAndStillParse(t *testing.T) {
	secrets := []string{tUUID, tKey1, tWGKey, "st-pw", "p@ss:word", "ob", "pw", "pass"}
	for _, link := range roundTripLinks() {
		n, err := ParseURI(link)
		if err != nil {
			t.Fatal(err)
		}
		ph := n.WithPlaceholders()
		out, _, err := ShareURI(ph)
		if err != nil {
			t.Fatal(err)
		}
		dec := out
		if strings.HasPrefix(out, "vmess://") {
			b, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(out, "vmess://"))
			dec = string(b)
		}
		if u, err := url.QueryUnescape(dec); err == nil {
			dec = u
		}
		for _, s := range secrets {
			if strings.Contains(dec, "@"+s) || strings.Contains(dec, "="+s+"&") || strings.Contains(dec, ":"+s+"@") || strings.Contains(dec, `"`+s+`"`) || strings.HasSuffix(dec, "="+s) {
				t.Errorf("%s: secret %q in %s", n.Name, s, out)
			}
		}
		if _, err := ParseURI(out); err != nil {
			t.Errorf("%s: placeholder link does not parse: %v (%s)", n.Name, err, out)
		}
		if _, err := clashRoundTrip(t, ph); err != nil && n.Name != "PLAIN" {
			t.Errorf("%s: placeholder Clash does not parse: %v", n.Name, err)
		}
	}
	// The original keeps its secrets.
	n, _ := ParseURI(roundTripLinks()[0])
	if n.WithPlaceholders(); n.Password != "p@ss:word" {
		t.Fatalf("WithPlaceholders changed the original: %q", n.Password)
	}
}

// Header values can carry a token: hidden like secrets, but for Host.
func TestHeadersHiddenButHost(t *testing.T) {
	n := Node{Name: "a", Type: TypeVLESS, Server: "192.0.2.1", Port: 443, UUID: "u",
		Transport: &Transport{Type: "ws", Headers: map[string]string{"Host": "cdn.example.com", "Authorization": "Bearer fixture-token"}}}
	for name, got := range map[string]Node{"redacted": n.Redacted(), "placeholders": n.WithPlaceholders()} {
		h := got.Transport.Headers
		if h["Host"] != "cdn.example.com" || h["Authorization"] == "Bearer fixture-token" || h["Authorization"] == "" {
			t.Errorf("%s: %v", name, h)
		}
	}
	if n.Transport.Headers["Authorization"] != "Bearer fixture-token" {
		t.Fatal("the original was changed")
	}
	if !slices.Contains(n.Secrets(), "Bearer fixture-token") || slices.Contains(n.Secrets(), "cdn.example.com") {
		t.Fatal(n.Secrets())
	}
}

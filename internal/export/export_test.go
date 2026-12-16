package export

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

const uuid = "b831381d-6324-4d53-ad4f-8cda48b30811"

// Items covers a spread of types; all made up.
func Items() []Item {
	return []Item{
		{Node: node.Node{Name: "SS2022", Type: node.TypeShadowsocks, Server: "s.example.com", Port: 8388, Method: "2022-blake3-aes-128-gcm", Password: "MDEyMzQ1Njc4OWFiY2RlZg=="}},
		{Node: node.Node{Name: "VLESS R", Type: node.TypeVLESS, Server: "v.example.com", Port: 443, UUID: uuid, Flow: "xtls-rprx-vision",
			TLS: &node.TLS{Enabled: true, SNI: "www.apple.com", Fingerprint: "chrome", Reality: &node.Reality{PublicKey: "PUBKEY", ShortID: "6ba8"}}}, Subscription: "airport"},
		{Node: node.Node{Name: "HY2", Type: node.TypeHysteria2, Server: "h.example.com", Port: 443, Password: "hy-secret", Ports: []string{"443", "20000-30000"},
			Obfs: "salamander", ObfsPassword: "obfs-secret", TLS: &node.TLS{Enabled: true, SNI: "h.example.com"}}, Subscription: "airport"},
		{Node: node.Node{Name: "WG", Type: node.TypeWireGuard, Server: "1.2.3.4", Port: 51820, WireGuard: &node.WireGuard{PrivateKey: "wg-private-secret",
			LocalAddress: []string{"10.0.0.2/32"}, Peers: []node.WireGuardPeer{{Server: "1.2.3.4", Port: 51820, PublicKey: "pub1", PreSharedKey: "psk-secret"}, {Server: "5.6.7.8", Port: 51820, PublicKey: "pub2"}}}}},
		{Node: node.Node{Name: "SNELL", Type: node.TypeSnell, Server: "sn.example.com", Port: 443, Password: "snell-secret", Version: 4, Obfs: "tls", ObfsHost: "www.bing.com"}},
		{Node: node.Node{Name: "PLAIN", Type: node.TypeTrojan, Server: "t.example.com", Port: 8080, Password: "trojan-secret"}},
	}
}

var secrets = []string{"MDEyMzQ1Njc4OWFiY2RlZg==", uuid, "hy-secret", "obfs-secret", "wg-private-secret", "psk-secret", "snell-secret", "trojan-secret"}

func TestClashExport(t *testing.T) {
	res, err := Export(Items(), FormatClash, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Content, "proxies:\n") || !strings.Contains(res.Content, `# from subscription "airport"`) {
		t.Fatalf("content:\n%s", res.Content)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Name != "PLAIN" || len(res.FromSubscription) != 2 || len(res.Nodes) != 5 {
		t.Fatalf("result: %+v", res)
	}
	// Clash reads back the same nodes.
	sub, err := node.ParseSubscription([]byte(res.Content))
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range sub.Nodes {
		if want := Items()[i].Node; !reflect.DeepEqual(n, want) {
			a, _ := json.Marshal(want)
			b, _ := json.Marshal(n)
			t.Errorf("%s:\n  want %s\n  got  %s", want.Name, a, b)
		}
	}
	// name, type, server and port lead each entry.
	if !strings.Contains(res.Content, "  - name: SS2022\n    type: ss\n    server: s.example.com\n    port: 8388\n") {
		t.Fatalf("key order:\n%s", res.Content)
	}
}

func TestExportsWithoutSecrets(t *testing.T) {
	for _, f := range Formats {
		res, err := Export(Items(), f, false)
		if err != nil {
			t.Fatal(err)
		}
		content := res.Content
		if f == FormatLinks {
			b, _ := base64.StdEncoding.DecodeString(content)
			content = string(b)
		}
		for _, s := range secrets {
			if strings.Contains(content, s) {
				t.Errorf("%s: secret %q exported without secrets", f, s)
			}
		}
		if !strings.Contains(content, node.PlaceholderPassword) || res.Secrets {
			t.Errorf("%s: no placeholders:\n%s", f, content)
		}
	}
	// Placeholder Clash still imports.
	res, _ := Export(Items(), FormatClash, false)
	if sub, err := node.ParseSubscription([]byte(res.Content)); err != nil || len(sub.Nodes) != 5 {
		t.Fatalf("placeholder Clash: %v %+v", err, sub)
	}
}

func TestLinksExport(t *testing.T) {
	res, err := Export(Items(), FormatLinks, true)
	if err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(res.Content)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := node.ParseSubscription(b)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range sub.Nodes {
		names = append(names, n.Name)
	}
	if strings.Join(names, ",") != "SS2022,VLESS R,HY2,WG,PLAIN" {
		t.Fatalf("names: %v", names)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Name != "SNELL" || !strings.Contains(res.Skipped[0].Reason, "share-link") || res.Skipped[0].Code != SkipNoLink {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
	if len(res.Warnings) != 1 || !strings.HasPrefix(res.Warnings[0], "WG: ") {
		t.Fatalf("warnings: %v", res.Warnings)
	}
}

func TestSingBoxExportShape(t *testing.T) {
	res, err := Export(Items(), FormatSingBox, true)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Outbounds []map[string]any `json:"outbounds"`
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(res.Content), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Outbounds) != 5 || len(out.Endpoints) != 1 || out.Endpoints[0]["tag"] != "WG" || len(res.Nodes) != 6 {
		t.Fatalf("sing-box: %d outbounds, %d endpoints, %v", len(out.Outbounds), len(out.Endpoints), res.Nodes)
	}
	if _, err := Export(nil, "nope", false); err == nil {
		t.Fatal("unknown format accepted")
	}
}

// A node restored without credentials has no share link.
func TestShareRefusesMissingCredentials(t *testing.T) {
	n := node.Node{Name: "R", Type: node.TypeTrojan, Server: "192.0.2.1", Port: 443, MissingCredentials: true, MissingFields: []string{"password"}}
	if _, _, err := Share(n, false); !errors.Is(err, ErrMissingCredentials) {
		t.Fatalf("share: %v", err)
	}
}

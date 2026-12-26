package node

import (
	"encoding/base64"
	"strings"
	"testing"
)

// A skipped share link is named without its secret part.
func TestSkippedLinksNeverShowTheLink(t *testing.T) {
	const uuid = "8d5b1f3e-2c4a-4f1b-9e7d-6a0c3b2e1f00"
	vmessJSON := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","add":"vm.example.com","port":"443","id":"` + uuid + `","net":"xhttp"}`))
	ssLegacy := base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:" + uuid)) // no @host: refused
	// XHTTP is skipped for Trojan and VMess in every build; for VLESS only
	// in builds without with_xhttp.
	xhttpType := "trojan"
	if !XHTTPBuilt {
		xhttpType = "vless"
	}
	for _, c := range []struct{ link, want, code string }{
		{xhttpType + "://" + uuid + "@ru.example.com:443?type=xhttp&security=reality&pbk=AAAA#RU%20XHTTP", "RU XHTTP", SkipXHTTP},
		{xhttpType + "://" + uuid + "@ru.example.com:443?type=splithttp", xhttpType + " line to ru.example.com:443", SkipXHTTP},
		{xhttpType + "://" + uuid + "@[2001:db8::1]:443?type=xhttp", xhttpType + " line to [2001:db8::1]:443", SkipXHTTP},
		{"vmess://" + vmessJSON, "vmess line to vm.example.com:443", SkipXHTTP},
		{"ss://" + ssLegacy, "ss line 1", ""},
		{"vpn://" + base64.RawURLEncoding.EncodeToString([]byte(uuid+uuid)), "Amnezia key (line 1)", SkipAmneziaKey},
		{"naive+https://user:" + uuid + "@n.example.com:443", "naive+https line to n.example.com:443", ""},
	} {
		res, err := ParseSubscription([]byte(c.link))
		if err != nil {
			t.Fatalf("%s: %v", c.want, err)
		}
		if len(res.Skipped) != 1 {
			t.Fatalf("%s: skipped %+v, nodes %d", c.want, res.Skipped, len(res.Nodes))
		}
		s := res.Skipped[0]
		if s.Item != c.want || s.Code != c.code {
			t.Errorf("got item %q code %q, want %q %q", s.Item, s.Code, c.want, c.code)
		}
		for _, secret := range []string{uuid, uuid[:8], ssLegacy[:12], "sing-box"} {
			if strings.Contains(s.Item, secret) || strings.Contains(s.Reason, secret) {
				t.Errorf("%s: shows %q: %+v", c.want, secret, s)
			}
		}
	}
	// A line that is no link at all is counted, not shown.
	res, err := ParseSubscription([]byte("vless://" + uuid + "@a.example.com:443?security=none#ok\nhunter2-" + uuid + " ://"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Item != "line 2" || strings.Contains(res.Skipped[0].Reason, uuid) {
		t.Errorf("skipped %+v", res.Skipped)
	}
}

const wgConf = `# made by wg-easy
[Interface]
PrivateKey = ` + tWGKey + `
Address = 10.8.0.2/32, fd42::2/128
DNS = 1.1.1.1
MTU = 1380
%s
[Peer]
PublicKey = ` + tWGKey + `
PresharedKey = ` + tWGKey + `
AllowedIPs = 0.0.0.0/0, ::/0
PersistentKeepalive = 25
Endpoint = wg.example.com:51820
`

func TestWireGuardConfImports(t *testing.T) {
	for name, extra := range map[string]string{
		"plain": "",
		// AmneziaWG settings that keep WireGuard's own wire format.
		"amnezia off": "Jc = 0\nJmin = 40\nJmax = 70\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4",
	} {
		res, err := ParseSubscription([]byte(strings.Replace(wgConf, "%s", extra, 1)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.Format != FormatWireGuard || len(res.Nodes) != 1 || len(res.Skipped) != 0 {
			t.Fatalf("%s: %+v", name, res)
		}
		n := res.Nodes[0]
		w := n.WireGuard
		if n.Type != TypeWireGuard || n.Name != "WireGuard wg.example.com:51820" || n.Server != "wg.example.com" || n.Port != 51820 {
			t.Errorf("%s: node %s %q %s:%d", name, n.Type, n.Name, n.Server, n.Port)
		}
		if w.PrivateKey != tWGKey || strings.Join(w.LocalAddress, " ") != "10.8.0.2/32 fd42::2/128" || w.MTU != 1380 {
			t.Errorf("%s: interface %+v", name, w)
		}
		if len(w.Peers) != 1 || w.Peers[0].PublicKey != tWGKey || w.Peers[0].PreSharedKey != tWGKey ||
			w.Peers[0].Server != "" || strings.Join(w.Peers[0].AllowedIPs, " ") != "0.0.0.0/0 ::/0" {
			t.Errorf("%s: peers %+v", name, w.Peers)
		}
	}
}

func TestWireGuardConfErrors(t *testing.T) {
	for name, c := range map[string]struct{ conf, want string }{
		"no peer":     {"[Interface]\nPrivateKey = " + tWGKey + "\nAddress = 10.0.0.2/32\n", "no [Peer]"},
		"no endpoint": {"[Interface]\nPrivateKey = " + tWGKey + "\nAddress = 10.0.0.2/32\n[Peer]\nPublicKey = " + tWGKey + "\n", "Endpoint"},
		"no address":  {"[Interface]\nPrivateKey = " + tWGKey + "\n[Peer]\nPublicKey = " + tWGKey + "\nEndpoint = 1.2.3.4:51820\n", "local address"},
		"bad line":    {"[Interface]\nPrivateKey\n", "line 2"},
	} {
		_, err := ParseSubscription([]byte(c.conf))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), tWGKey) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}

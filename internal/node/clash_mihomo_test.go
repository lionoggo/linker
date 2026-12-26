package node

import (
	"strings"
	"testing"
)

// mihomo behaviours a Clash import must keep for lines to connect.
func TestClashLikeMihomo(t *testing.T) {
	body := []byte(`
global-client-fingerprint: firefox
proxies:
  - {name: cdn-vmess, type: vmess, server: 104.16.1.1, port: 443, uuid: 26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11, alterId: 0, cipher: auto, tls: true, network: ws, ws-opts: {path: /ray, headers: {Host: real.example.com}}}
  - {name: cdn-vless, type: vless, server: cdn.example.net, port: 443, uuid: 26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11, tls: true, network: ws, ws-opts: {path: /ws, headers: {host: v.example.com}}}
  - {name: named, type: vmess, server: 104.16.1.1, port: 443, uuid: 26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11, alterId: 0, cipher: auto, tls: true, servername: sni.example.com, client-fingerprint: safari, network: ws, ws-opts: {headers: {Host: real.example.com}}}
  - {name: trojan-ws, type: trojan, server: t.example.com, port: 443, password: x, network: ws, ws-opts: {headers: {Host: other.example.com}}}
  - {name: reality, type: vless, server: 1.2.3.4, port: 443, uuid: 26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11, tls: true, servername: www.example.com, flow: xtls-rprx-vision, reality-opts: {public-key: fGkM6pPd8wQkTQ5aWdmDkZ6tJ8XvUk0mVxw2bqS8xH0, short-id: ab12}}
  - {name: ss, type: ss, server: s.example.com, port: 8388, cipher: aes-128-gcm, password: x}
`)
	c, err := ParseClash(body)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Node{}
	for _, p := range c.Proxies {
		n, err := FromClash(p)
		if err != nil {
			t.Fatalf("%v: %v", p["name"], err)
		}
		got[n.Name] = n
	}
	for name, want := range map[string][2]string{
		// The ws Host header is the TLS server name when servername is not set.
		"cdn-vmess": {"real.example.com", "firefox"},
		"cdn-vless": {"v.example.com", "firefox"},
		// A line's own settings win.
		"named": {"sni.example.com", "safari"},
		// mihomo's trojan does not take the Host header for SNI.
		"trojan-ws": {"", "firefox"},
		// The global fingerprint, not the REALITY default (chrome).
		"reality": {"www.example.com", "firefox"},
	} {
		n := got[name]
		if n.TLS == nil || n.TLS.SNI != want[0] || n.TLS.Fingerprint != want[1] {
			t.Errorf("%s: tls %+v, want sni %q fingerprint %q", name, n.TLS, want[0], want[1])
		}
	}
	enc := ClashProxy{"name": "enc", "type": "vless", "server": "e.example.com", "port": 443, "uuid": "26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11", "encryption": "mlkem768x25519plus.native.0rtt.secretkey"}
	if _, err := FromClash(enc); err == nil {
		t.Error("a line with VLESS encryption was imported")
	} else if strings.Contains(err.Error(), "secretkey") {
		t.Errorf("the error shows the key: %v", err)
	}
	enc["encryption"] = "none"
	if _, err := FromClash(enc); err != nil {
		t.Errorf("encryption none: %v", err)
	}
	if got["ss"].TLS != nil {
		t.Errorf("ss got tls: %+v", got["ss"].TLS)
	}
}

// mihomo's fingerprint pins the server's certificate (an AnyTLS subscription with a cover SNI): it
// is kept in either form tools print it, and written back to Clash; a
// value that is not a SHA-256 is left out, and client-fingerprint stays
// the uTLS fingerprint.
func TestClashCertificateFingerprint(t *testing.T) {
	const pin = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	colons := "01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF:01:23:45:67:89:AB:CD:EF"
	for _, tc := range []struct{ fingerprint, want string }{
		{pin, pin},
		{colons, pin},
		{strings.ToUpper(pin), pin},
		{"", ""},
		{"chrome", ""},
		{"0123", ""},
	} {
		n, err := FromClash(ClashProxy{"name": "A", "type": "anytls", "server": "a.example.com", "port": 443, "password": "pw",
			"sni": "addons.mozilla.org", "client-fingerprint": "chrome", "fingerprint": tc.fingerprint})
		if err != nil {
			t.Fatal(err)
		}
		if n.TLS.CertSHA256 != tc.want || n.TLS.Fingerprint != "chrome" || n.TLS.SNI != "addons.mozilla.org" {
			t.Fatalf("fingerprint %q: %+v", tc.fingerprint, *n.TLS)
		}
	}
	n, _ := FromClash(ClashProxy{"name": "A", "type": "anytls", "server": "a.example.com", "port": 443, "password": "pw", "fingerprint": pin})
	p, err := ToClash(*n)
	if err != nil || p["fingerprint"] != pin {
		t.Fatalf("export: %v %v", p, err)
	}
	// Share links carry it as Xray's pcs (Hysteria 2: pinSHA256), and
	// read it back.
	link, warns, err := ShareURI(*n)
	if err != nil || len(warns) != 0 || !strings.Contains(link, "pcs="+pin) {
		t.Fatalf("share link %q: %v %v", link, warns, err)
	}
	for _, l := range []string{link, "hysteria2://pw@h.example.com:443?pinSHA256=" + colons + "#H", "anytls://pw@a.example.com:443?pcs=zz," + pin + "#A"} {
		back, err := ParseURI(l)
		if err != nil || back.TLS.CertSHA256 != pin {
			t.Fatalf("%s: %+v %v", l, back, err)
		}
	}
	n.TLS.CertSHA256 = "zz"
	if err := n.Validate(); err == nil {
		t.Fatal("a pin that is not hex validates")
	}
}

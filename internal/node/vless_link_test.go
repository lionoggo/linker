package node

import (
	"encoding/base64"
	"strings"
	"testing"
)

// VLESS REALITY links as Shadowrocket and panels write them all give the
// same line: read as written, some were imported without REALITY and
// could never connect.
func TestVLESSRealityLinks(t *testing.T) {
	const id, pbk = "26b8f1a0-1c6e-4c58-9b4c-3f4c1b2a8d11", "fGkM6pPd8wQkTQ5aWdmDkZ6tJ8XvUk0mVxw2bqS8xH0"
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	at := id + "@1.2.3.4:443"
	for name, link := range map[string]string{
		"standard":            at + "?encryption=none&security=reality&sni=a.example.com&fp=chrome&pbk=" + pbk + "&sid=ab12&type=tcp&flow=xtls-rprx-vision#bwh",
		"raw transport":       at + "?security=reality&sni=a.example.com&pbk=" + pbk + "&sid=ab12&type=raw&flow=xtls-rprx-vision#bwh",
		"Shadowrocket base64": b64("auto:"+at) + "?remarks=bwh&obfs=none&tls=1&peer=a.example.com&xtls=2&pbk=" + pbk + "&sid=ab12",
		"Shadowrocket plain":  at + "?tls=1&peer=a.example.com&xtls=2&pbk=" + pbk + "&sid=ab12#bwh",
		"no security":         at + "?sni=a.example.com&pbk=" + pbk + "&sid=ab12&flow=xtls-rprx-vision#bwh",
		"security tls":        at + "?security=tls&sni=a.example.com&pbk=" + pbk + "&sid=ab12&flow=xtls-rprx-vision#bwh",
		"udp443, padded key":  at + "?security=reality&sni=a.example.com&pbk=" + pbk + "%3D&sid=ab12,cd34&flow=xtls-rprx-vision-udp443#bwh",
	} {
		n, err := ParseURI("vless://" + link)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if n.Name != "bwh" || n.UUID != id || n.Server != "1.2.3.4" || n.Port != 443 || n.Flow != "xtls-rprx-vision" || n.Transport != nil ||
			n.TLS == nil || n.TLS.SNI != "a.example.com" || n.TLS.Fingerprint != "chrome" || n.TLS.Reality == nil || *n.TLS.Reality != (Reality{PublicKey: pbk, ShortID: "ab12"}) {
			t.Errorf("%s: %+v tls %+v", name, n, n.TLS)
		}
	}

	ws, err := ParseURI("vless://" + b64("auto:"+at) + "?remarks=w&tls=1&peer=cdn.example.com&obfs=websocket&obfsParam=%7B%22Host%22:%22h.example.com%22%7D&path=/ws")
	if err != nil || ws.TLS == nil || ws.TLS.Reality != nil || ws.TLS.SNI != "cdn.example.com" || ws.Transport == nil || ws.Transport.Type != "ws" || ws.Transport.Host != "h.example.com" || ws.Transport.Path != "/ws" {
		t.Errorf("Shadowrocket ws: %+v %v", ws, err)
	}
	plain, err := ParseURI("vless://" + at + "?type=ws&path=/a#p")
	if err != nil || plain.TLS != nil {
		t.Errorf("a line without TLS got it: %+v %v", plain, err)
	}

	// VLESS encryption: refused when it comes in, naming no key; a line
	// saved by an earlier Linker keeps the profile valid.
	enc := "vless://" + at + "?encryption=mlkem768x25519plus.native.0rtt.secretkey&security=reality&sni=a.example.com&pbk=" + pbk + "#e"
	if _, err := ParseURI(enc); err == nil || !strings.Contains(err.Error(), "mlkem768x25519plus") || strings.Contains(err.Error(), "secretkey") {
		t.Errorf("encryption: %v", err)
	}
	if n, err := ParseSavedURI(enc); err != nil || n.Name != "e" {
		t.Errorf("a saved link was refused: %v", err)
	}
}

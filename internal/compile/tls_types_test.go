package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// Lines with TLS settings their type has no use for, written into the
// profile by hand or by an older Linker: the compiler never writes tls
// for them (sing-box refuses the field, and the whole profile with it).
// A SOCKS5 line over TLS refuses connections rather than going in the
// clear; Shadowsocks leaves its TLS settings out.
func TestTLSOnTypesWithoutTLS(t *testing.T) {
	y := `proxies:
  - {name: SS, type: shadowsocks, server: 203.0.113.2, port: 8388, method: aes-256-gcm, password: pw, tls: {enabled: true, sni: x.example.com}}
  - {name: S5, type: socks, server: 203.0.113.3, port: 1080, username: u, password: p, tls: {enabled: true}}
  - {name: H, type: http, server: 203.0.113.4, port: 443, tls: {enabled: true, sni: h.example.com}}
groups:
  - {name: Proxy, type: select, proxies: [SS, S5, H]}
rules:
  - MATCH,Proxy
`
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(res.JSON(), &cfg); err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]any{}
	for _, o := range cfg.Outbounds {
		out[o["tag"].(string)] = o
	}
	if o := out["SS"]; o["type"] != "shadowsocks" || o["tls"] != nil {
		t.Errorf("SS: %v", o)
	}
	if o := out["S5"]; o["type"] != "block" || o["password"] != nil {
		t.Errorf("S5: %v", o)
	}
	if o := out["H"]; o["type"] != "http" || o["tls"] == nil {
		t.Errorf("H: %v", o)
	}
	w := strings.Join(res.Warnings, "\n")
	if !strings.Contains(w, `"SS"`) || !strings.Contains(w, `"S5"`) || strings.Contains(w, `"H"`) || !strings.Contains(w, "SOCKS5 line over TLS") {
		t.Errorf("warnings:\n%s", w)
	}
}

package compile

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// An AnyTLS line that pins its server's certificate runs on Linker's
// AnyTLS outbound, which checks the pin (sing-box 1.14 cannot); the
// config never asks for verification to be skipped. A pinned line of
// another type keeps sing-box's usual check, with a warning.
func TestPinnedAnyTLS(t *testing.T) {
	const pin = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	y := `proxies:
  - {name: A, type: anytls, server: 203.0.113.1, port: 443, password: pw, tls: {enabled: true, sni: addons.mozilla.org, fingerprint: chrome, certificate_sha256: ` + pin + `}}
  - {name: B, type: anytls, server: 203.0.113.2, port: 443, password: pw, tls: {enabled: true, sni: b.example.com}}
  - {name: V, type: vless, server: 203.0.113.3, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, tls: {enabled: true, sni: v.example.com, certificate_sha256: ` + pin + `}}
groups:
  - {name: Proxy, type: select, proxies: [A, B, V]}
rules:
  - MATCH,Proxy
`
	for _, platform := range []string{"", PlatformAndroid, PlatformIOS} {
		m := build(t, y, Options{Platform: platform})
		got := map[string]map[string]any{}
		for _, o := range m["outbounds"].([]any) {
			o := o.(map[string]any)
			got[o["tag"].(string)] = o
		}
		a, b, v := got["A"], got["B"], got["V"]
		if a["type"] != TypeAnyTLS || a["certificate_sha256"].([]any)[0] != pin || a["password"] != "pw" {
			t.Fatalf("%q: pinned line: %v", platform, a)
		}
		tls := a["tls"].(map[string]any)
		if tls["insecure"] != nil || tls["server_name"] != "addons.mozilla.org" || tls["utls"].(map[string]any)["fingerprint"] != "chrome" {
			t.Fatalf("%q: pinned line's tls: %v", platform, tls)
		}
		if b["type"] != "anytls" || b["certificate_sha256"] != nil {
			t.Fatalf("%q: line without a pin: %v", platform, b)
		}
		if v["type"] != "vless" || v["certificate_sha256"] != nil || v["tls"].(map[string]any)["insecure"] != nil {
			t.Fatalf("%q: pinned vless line: %v", platform, v)
		}
	}
	p, _ := profile.Parse([]byte(y))
	r, _ := p.Resolve(nil)
	res, err := SingBox(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	warned := 0
	for _, w := range res.Warnings {
		if strings.Contains(w, `"V"`) && strings.Contains(w, "fingerprint") {
			warned++
		}
		if strings.Contains(w, `"A"`) {
			t.Fatalf("pinned AnyTLS line warns: %q", w)
		}
	}
	if warned != 1 {
		t.Fatalf("warnings: %q", res.Warnings)
	}
}

// An older Linker Helper does not know the pinned AnyTLS outbound: the
// line is compiled as a plain AnyTLS line, which checks the certificate
// as before, and a warning says to update the Helper.
func TestPinnedAnyTLSOldHelper(t *testing.T) {
	y := `proxies:
  - {name: A, type: anytls, server: 203.0.113.1, port: 443, password: pw, tls: {enabled: true, sni: addons.mozilla.org, certificate_sha256: 0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef}}
groups:
  - {name: Proxy, type: select, proxies: [A]}
rules:
  - MATCH,Proxy
`
	p, _ := profile.Parse([]byte(y))
	r, _ := p.Resolve(nil)
	res, err := SingBox(r, Options{NoCertificatePin: true})
	if err != nil {
		t.Fatal(err)
	}
	b := string(res.JSON())
	if strings.Contains(b, TypeAnyTLS) || strings.Contains(b, "certificate_sha256") || strings.Contains(b, `"insecure"`) || !strings.Contains(b, `"type": "anytls"`) {
		t.Fatal(b)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "Linker Helper") {
		t.Fatalf("warnings: %q", res.Warnings)
	}
}

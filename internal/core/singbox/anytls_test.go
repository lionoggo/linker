package singbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/node"
)

// An AnyTLS line from a Clash subscription that pins its server's own
// certificate (mihomo's fingerprint) under a cover SNI: the line connects
// when the certificate matches the pin, on Android and desktop alike, and
// refuses a server whose certificate does not.
func TestAnyTLSPinnedCertificate(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello")
	}))
	defer backend.Close()
	cert, key := selfSigned(t) // for localhost, not addons.mozilla.org
	block, _ := pem.Decode([]byte(strings.Join(cert, "\n")))
	sum := sha256.Sum256(block.Bytes)
	pin := hex.EncodeToString(sum[:])
	var colons []string
	for i := 0; i < len(pin); i += 2 {
		colons = append(colons, strings.ToUpper(pin[i:i+2]))
	}
	port := freePort(t)
	s := New()
	scfg, _ := json.Marshal(map[string]any{"log": map[string]any{"level": "error"}, "outbounds": []any{map[string]any{"type": "direct"}},
		"inbounds": []any{map[string]any{"type": "anytls", "listen": "127.0.0.1", "listen_port": port, "users": []any{map[string]any{"password": "pw"}},
			"tls": map[string]any{"enabled": true, "certificate": cert, "key": key}}}})
	if err := s.Start(scfg); err != nil {
		t.Fatal(err)
	}
	defer s.Stop()

	// The line as the subscription in the report had it.
	line := func(fingerprint string) string {
		return fmt.Sprintf(`{name: L, type: anytls, server: 127.0.0.1, port: %d, password: pw, client-fingerprint: chrome, udp: true, idle-session-check-interval: 30, idle-session-timeout: 30, sni: addons.mozilla.org, skip-cert-verify: false, fingerprint: %s}`, port, fingerprint)
	}
	wrong := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		name, fingerprint string
		ok                bool
	}{
		{"pinned", pin, true},
		{"openssl form", strings.Join(colons, ":"), true},
		{"no pin", `""`, false},
		{"other certificate", wrong, false},
	} {
		for _, platform := range []string{"", compile.PlatformAndroid} {
			t.Run(tc.name+"/"+platform, func(t *testing.T) {
				res, err := node.ParseSubscription([]byte("proxies:\n  - " + line(tc.fingerprint) + "\n"))
				if err != nil || len(res.Nodes) != 1 {
					t.Fatalf("import: %v %+v", err, res)
				}
				b, _ := json.Marshal(res.Nodes[0]) // JSON is YAML too
				y := "mode: rule\ndns: {remote: [], direct: [system]}\nproxies:\n  - " + string(b) +
					"\ngroups:\n  - {name: Proxy, type: select, proxies: [L]}\nrules:\n  - MATCH,Proxy\n"
				cfg := compileProfile(t, y, compile.Options{Platform: platform})
				var m map[string]any
				if err := json.Unmarshal(cfg, &m); err != nil {
					t.Fatal(err)
				}
				delete(m, "inbounds") // a phone's TUN cannot open here
				cfg, _ = json.Marshal(m)
				c := New()
				if err := c.Start(cfg); err != nil {
					t.Fatalf("start: %v\n%s", err, cfg)
				}
				defer c.Stop()
				d, err := c.Test(context.Background(), []string{"L"}, backend.URL, 5*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				if got := d[0].Error == ""; got != tc.ok {
					t.Fatalf("speed test: %+v, want ok=%v", d[0], tc.ok)
				}
				if tc.name == "other certificate" && !strings.Contains(d[0].Error, "fingerprint") {
					t.Fatalf("speed test error %q does not name the fingerprint", d[0].Error)
				}
			})
		}
	}
}

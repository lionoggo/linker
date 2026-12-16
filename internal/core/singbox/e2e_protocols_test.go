package singbox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
)

// selfSigned returns a certificate and key for localhost/127.0.0.1 as
// PEM lines, the way sing-box's inline "certificate" and "key" take them.
func selfSigned(t *testing.T) (cert, key []string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	lines := func(b []byte) []string { return strings.Split(strings.TrimSpace(string(b)), "\n") }
	return lines(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		lines(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}))
}

// TestEndToEndProtocols starts a local sing-box server for each protocol
// and sends a request through Linker's own compiled client for a node
// imported from a share link (or profile YAML where there is no link).
// Everything stays on 127.0.0.1; credentials are made up.
func TestEndToEndProtocols(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello via "+r.Header.Get("X-Case"))
	}))
	defer backend.Close()

	cert, key := selfSigned(t)
	tlsIn := func(alpn ...string) map[string]any {
		m := map[string]any{"enabled": true, "server_name": "localhost", "certificate": cert, "key": key}
		if len(alpn) > 0 {
			m["alpn"] = alpn
		}
		return m
	}
	const uuid = "b831381d-6324-4d53-ad4f-8cda48b30811"
	key16 := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	vmessLink := func(port int) string {
		b, _ := json.Marshal(map[string]any{"v": "2", "ps": "VMESS-WS", "add": "127.0.0.1", "port": port, "id": uuid, "aid": 0,
			"net": "ws", "path": "/vm", "host": "localhost"})
		return "vmess://" + base64.StdEncoding.EncodeToString(b)
	}
	for _, tc := range []struct {
		name   string
		server func(port int) map[string]any
		client func(port int) string // a share link, or a YAML mapping
	}{
		{"SS2022", func(p int) map[string]any {
			return map[string]any{"type": "shadowsocks", "method": "2022-blake3-aes-128-gcm", "password": key16}
		}, func(p int) string {
			return fmt.Sprintf("ss://2022-blake3-aes-128-gcm:%s@127.0.0.1:%d#SS2022", url.QueryEscape(key16), p)
		}},
		{"TROJAN", func(p int) map[string]any {
			return map[string]any{"type": "trojan", "users": []any{map[string]any{"password": "pw"}}, "tls": tlsIn()}
		}, func(p int) string {
			return fmt.Sprintf("trojan://pw@127.0.0.1:%d?security=tls&sni=localhost&allowInsecure=1#TROJAN", p)
		}},
		{"TROJAN-WRONG", func(p int) map[string]any {
			return map[string]any{"type": "trojan", "users": []any{map[string]any{"password": "pw"}}, "tls": tlsIn()}
		}, func(p int) string {
			return fmt.Sprintf("trojan://wrong@127.0.0.1:%d?security=tls&sni=localhost&allowInsecure=1#TROJAN-WRONG", p)
		}},
		{"VLESS-TLS", func(p int) map[string]any {
			return map[string]any{"type": "vless", "users": []any{map[string]any{"uuid": uuid}}, "tls": tlsIn()}
		}, func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?security=tls&sni=localhost&allowInsecure=1&type=tcp#VLESS-TLS", uuid, p)
		}},
		{"VLESS-WS", func(p int) map[string]any {
			return map[string]any{"type": "vless", "users": []any{map[string]any{"uuid": uuid}}, "transport": map[string]any{"type": "ws", "path": "/ws"}}
		}, func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=ws&path=%%2Fws&host=localhost#VLESS-WS", uuid, p)
		}},
		{"VMESS-WS", func(p int) map[string]any {
			return map[string]any{"type": "vmess", "users": []any{map[string]any{"uuid": uuid, "alterId": 0}}, "transport": map[string]any{"type": "ws", "path": "/vm"}}
		}, vmessLink},
		{"HY2", func(p int) map[string]any {
			return map[string]any{"type": "hysteria2", "users": []any{map[string]any{"password": "pw"}},
				"obfs": map[string]any{"type": "salamander", "password": "ob"}, "tls": tlsIn("h3")}
		}, func(p int) string {
			// Port hopping over a one-port range exercises the hop syntax.
			return fmt.Sprintf("hysteria2://pw@127.0.0.1:%d-%d/?sni=localhost&insecure=1&obfs=salamander&obfs-password=ob#HY2", p, p)
		}},
		{"HY1", func(p int) map[string]any {
			return map[string]any{"type": "hysteria", "up_mbps": 100, "down_mbps": 100, "obfs": "x",
				"users": []any{map[string]any{"auth_str": "auth"}}, "tls": tlsIn("hysteria")}
		}, func(p int) string {
			return fmt.Sprintf("hysteria://127.0.0.1:%d?protocol=udp&auth=auth&peer=localhost&insecure=1&upmbps=50&downmbps=100&obfs=xplus&obfsParam=x#HY1", p)
		}},
		{"TUIC5", func(p int) map[string]any {
			return map[string]any{"type": "tuic", "users": []any{map[string]any{"uuid": uuid, "password": "pw"}},
				"congestion_control": "bbr", "tls": tlsIn("h3")}
		}, func(p int) string {
			return fmt.Sprintf("tuic://%s:pw@127.0.0.1:%d?sni=localhost&allow_insecure=1&congestion_control=bbr&alpn=h3&udp_relay_mode=native#TUIC5", uuid, p)
		}},
		{"ANYTLS", func(p int) map[string]any {
			return map[string]any{"type": "anytls", "users": []any{map[string]any{"password": "pw"}}, "tls": tlsIn()}
		}, func(p int) string {
			return fmt.Sprintf("anytls://pw@127.0.0.1:%d?sni=localhost&insecure=1#ANYTLS", p)
		}},
		{"SNELL5", func(p int) map[string]any {
			// A v5 server; Linker connects with the v4 protocol.
			return map[string]any{"type": "snell", "version": 5, "psk": "psk-for-tests", "obfs_mode": "http"}
		}, func(p int) string {
			return fmt.Sprintf(`{name: SNELL5, type: snell, server: 127.0.0.1, port: %d, password: psk-for-tests, version: 5, obfs: http, obfs_host: www.example.com}`, p)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Another test package running at the same time can take the
			// free port before the server binds it; then try another one.
			var port int
			var s *Core
			for try := 0; ; try++ {
				port = freePort(t)
				in := tc.server(port)
				in["listen"], in["listen_port"] = "127.0.0.1", port
				scfg, _ := json.Marshal(map[string]any{"log": map[string]any{"level": "error"}, "inbounds": []any{in}, "outbounds": []any{map[string]any{"type": "direct"}}})
				s = New()
				err := s.Start(scfg)
				if err == nil {
					break
				}
				if try < 3 && portBusy(err) {
					continue
				}
				t.Fatalf("server: %v\n%s", err, scfg)
			}
			defer s.Stop()

			entry := tc.client(port)
			if strings.Contains(entry, "://") {
				entry = fmt.Sprintf("{uri: %q}", entry)
			}
			mixed := freePort(t)
			y := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\ndns: {remote: [], direct: [system]}\nproxies:\n  - %s\ngroups:\n  - {name: Proxy, type: select, proxies: [%s]}\nrules:\n  - MATCH,Proxy\n", mixed, entry, tc.name)
			cfg := compileProfile(t, y, compile.Options{})
			c := New()
			if err := c.Start(cfg); err != nil {
				t.Fatalf("client: %v\n%s", err, cfg)
			}
			defer c.Stop()
			req, _ := http.NewRequest(http.MethodGet, backend.URL, nil)
			req.Header.Set("X-Case", tc.name)
			pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
			if tc.name == "TROJAN-WRONG" { // the control: a wrong password must not get through
				if resp, err := client.Do(req); err == nil {
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					if string(b) == "hello via "+tc.name {
						t.Fatalf("%s got through", tc.name)
					}
				}
				return
			}
			var body string
			var lastErr error
			// QUIC servers may need a moment after starting.
			for i := 0; i < 3; i++ {
				resp, err := client.Do(req)
				if err == nil {
					b, _ := io.ReadAll(resp.Body)
					resp.Body.Close()
					body, lastErr = string(b), nil
					break
				}
				lastErr = err
				time.Sleep(300 * time.Millisecond)
			}
			if lastErr != nil || body != "hello via "+tc.name {
				t.Fatalf("through %s: %q, %v", tc.name, body, lastErr)
			}
		})
	}
}

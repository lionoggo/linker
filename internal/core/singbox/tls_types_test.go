package singbox

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/node"
)

// V2EX: a GHelper Clash subscription could not be added, "outbounds[46].tls:
// json: unknown field "tls"": one Shadowsocks or SOCKS5 line had tls: true,
// and the compiler wrote tls for an outbound that has none. Such lines
// among good ones: the subscription imports (SOCKS5 over TLS skipped), and
// the core accepts the config; so does it for the same lines written into
// a profile by hand.
func TestTLSOnTypesWithoutTLSCoreAccepts(t *testing.T) {
	res, err := node.ParseSubscription([]byte(`proxies:
  - {name: VM, type: vmess, server: 203.0.113.1, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, alterId: 0, cipher: auto, tls: true, servername: a.example.com}
  - {name: TR, type: trojan, server: 203.0.113.7, port: 443, password: pw, sni: t.example.com}
  - {name: SS, type: ss, server: 203.0.113.2, port: 8388, cipher: aes-256-gcm, password: pw, tls: true}
  - {name: S5, type: socks5, server: 203.0.113.3, port: 1080, username: u, password: p, tls: true}
  - {name: H, type: http, server: 203.0.113.4, port: 443, username: u, password: p, tls: true, sni: h.example.com}
  - {name: SN, type: snell, server: 203.0.113.5, port: 443, psk: pw, version: 4, tls: true}
  - {name: SSH, type: ssh, server: 203.0.113.6, port: 22, username: root, password: pw, tls: true}
`))
	if err != nil || len(res.Skipped) != 1 || len(res.Nodes) != 6 {
		t.Fatalf("import: %v, skipped %+v, %d nodes", err, res.Skipped, len(res.Nodes))
	}
	var lines, names []string
	for _, n := range res.Nodes {
		b, _ := json.Marshal(n) // JSON is YAML too
		lines = append(lines, "  - "+string(b))
		names = append(names, n.Name)
	}
	// By hand: tls on Shadowsocks and on SOCKS.
	lines = append(lines,
		`  - {name: SS2, type: shadowsocks, server: 203.0.113.9, port: 8388, method: aes-256-gcm, password: pw, tls: {enabled: true}}`,
		`  - {name: S52, type: socks, server: 203.0.113.10, port: 1080, tls: {enabled: true}}`)
	names = append(names, "SS2", "S52")
	y := "mode: rule\ndns: {remote: [], direct: [system]}\nproxies:\n" + strings.Join(lines, "\n") +
		"\ngroups:\n  - {name: Proxy, type: select, proxies: [" + strings.Join(names, ", ") + "]}\nrules:\n  - MATCH,Proxy\n"
	for _, platform := range []string{"", compile.PlatformAndroid} {
		cfg := compileProfile(t, y, compile.Options{Platform: platform})
		if err := New().Check(cfg); err != nil {
			t.Fatalf("platform %q: %v\n%s", platform, err, cfg)
		}
	}
}

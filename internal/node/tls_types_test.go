package node

import "testing"

// tls: true on a line whose type has no TLS (V2EX: a GHelper Clash
// subscription with one such line could not be added at all). SOCKS5 over
// TLS is skipped with a reason; Shadowsocks, Snell and SSH ignore it, as
// mihomo does; the other lines come in as usual.
func TestClashTLSOnTypesWithoutTLS(t *testing.T) {
	res, err := ParseSubscription([]byte(`proxies:
  - {name: VM, type: vmess, server: 203.0.113.1, port: 443, uuid: b831381d-6324-4d53-ad4f-8cda48b30811, alterId: 0, cipher: auto, tls: true, servername: a.example.com}
  - {name: SS, type: ss, server: 203.0.113.2, port: 8388, cipher: aes-256-gcm, password: pw, tls: true}
  - {name: S5, type: socks5, server: 203.0.113.3, port: 1080, username: u, password: p, tls: true}
  - {name: H, type: http, server: 203.0.113.4, port: 443, username: u, password: p, tls: true, sni: h.example.com}
  - {name: SN, type: snell, server: 203.0.113.5, port: 443, psk: pw, version: 4, tls: true}
  - {name: SSH, type: ssh, server: 203.0.113.6, port: 22, username: root, password: pw, tls: true}
  - {name: S5plain, type: socks5, server: 203.0.113.8, port: 1080}
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Item != "S5" || res.Skipped[0].Code != SkipTLS {
		t.Fatalf("skipped: %+v", res.Skipped)
	}
	got := map[string]*TLS{}
	for _, n := range res.Nodes {
		got[n.Name] = n.TLS
	}
	if len(got) != 6 {
		t.Fatalf("nodes: %v", got)
	}
	for _, name := range []string{"SS", "SN", "SSH", "S5plain"} {
		if got[name] != nil {
			t.Errorf("%s: tls %+v, want none", name, got[name])
		}
	}
	if got["VM"] == nil || got["H"] == nil || got["H"].SNI != "h.example.com" {
		t.Errorf("VM %+v, H %+v: want TLS", got["VM"], got["H"])
	}
}

func TestShareLinkTLSOnTypesWithoutTLS(t *testing.T) {
	_, err := ParseURI("socks5://u:p@203.0.113.3:1080?security=tls#S5")
	if skipCode(err) != SkipTLS {
		t.Fatalf("socks over tls: %v", err)
	}
	n, err := ParseURI("ssh://root:pw@203.0.113.6:22?security=tls#SSH")
	if err != nil || n.TLS != nil {
		t.Fatalf("ssh: %+v %v", n, err)
	}
	if n, err := ParseURI("socks5://u:p@203.0.113.3:1080#plain"); err != nil || n.TLS != nil {
		t.Fatalf("plain socks: %+v %v", n, err)
	}
}

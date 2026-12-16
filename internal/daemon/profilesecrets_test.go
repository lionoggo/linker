package daemon

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// Fixture secrets: never real.
const (
	secPW    = "TrojanPw-7Q2x"
	secSS    = "SsStructPw-9k"
	secUUID  = "0b9d6e2a-1c3f-4e5a-8b7c-9d0e1f2a3b4c"
	secSSURI = "SsUriPw-3m8"
	secVMess = "5a6b7c8d-9e0f-4a1b-8c2d-3e4f5a6b7c8d"
	secToken = "SubTok3n-ABCDEF123456"
	secHdr   = "HdrTok3n-QWERTY7890"
	secKey   = "SshKey-PRIVATE-5j7"
	secWG    = "WgPsk-ZXCVB-4h2"
)

func secretsProfile() string {
	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:" + secSSURI))
	vmess := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"vm","add":"10.0.0.5","port":"443","id":"` + secVMess + `","aid":"0","net":"tcp","type":"none","tls":""}`))
	return `proxies:
  - {name: ss1, type: shadowsocks, server: 10.0.0.1, port: 8388, method: aes-128-gcm, password: ` + secSS + `}
  - {name: vl1, type: vless, server: 10.0.0.2, port: 443, uuid: ` + secUUID + `}
  - uri: "trojan://` + secPW + `@10.0.0.3:443?sni=example.com#tr1"
  - uri: "ss://` + ssUser + `@10.0.0.4:8388#ssu"
  - uri: "vmess://` + vmess + `"
  - {name: vw, type: vless, server: 10.0.0.6, port: 443, uuid: ` + secUUID + `, transport: {type: ws, path: /ws, headers: {Host: h.example.com, Authorization: "Bearer ` + secHdr + `"}}}
  - {name: sk, type: ssh, server: 10.0.0.7, port: 22, username: admin, private_key: ` + secKey + `}
  - {name: wg, type: wireguard, server: 10.0.0.8, port: 51820, wireguard: {private_key: ` + secKey + `wg, local_address: [10.9.0.2/32], peers: [{public_key: cGVlcg==, pre_shared_key: ` + secWG + `}]}}
subscriptions:
  - {name: air, url: "https://sub.example.com/api/v1/client/subscribe?token=` + secToken + `"}
groups:
  - {name: Proxy, type: select, proxies: [ss1, vl1, tr1, ssu, vm, vw, sk, wg, DIRECT]}
rules:
  - MATCH,Proxy
`
}

func newSecretsService(t *testing.T) *Service {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(secretsProfile()), 0o600); err != nil {
		t.Fatal(err)
	}
	off := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &off}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var allSecrets = []string{secPW, secSS, secUUID, secSSURI, secVMess, secToken, secHdr, secKey, secWG}

func noSecrets(t *testing.T, where, s string) {
	t.Helper()
	for _, x := range allSecrets {
		if strings.Contains(s, x) {
			t.Fatalf("%s shows a secret:\n%s", where, s)
		}
	}
	// Encoded forms too: the ss userinfo and the vmess payload.
	if strings.Contains(s, base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:"+secSSURI))) || strings.Contains(s, "eyJ2Ijoi") {
		t.Fatalf("%s shows an encoded secret:\n%s", where, s)
	}
}

func TestProfileHidesSecretsAndKeepsThemOnSave(t *testing.T) {
	s := newSecretsService(t)
	full := s.GetProfile(true)
	if full.SecretsHidden {
		t.Fatal("secrets=true says hidden")
	}
	for _, x := range allSecrets {
		if !strings.Contains(full.YAML, x) && x != secSSURI && x != secVMess {
			t.Fatalf("secrets=true lacks %q", x)
		}
	}
	masked := s.GetProfile(false)
	if !masked.SecretsHidden || masked.Revision != full.Revision {
		t.Fatalf("masked: hidden %v, revision %s vs %s", masked.SecretsHidden, masked.Revision, full.Revision)
	}
	noSecrets(t, "GET /v1/profile", masked.YAML)
	// The trojan link keeps its server; links with encoded credentials keep
	// only their scheme and name.
	for _, want := range []string{"trojan://***@10.0.0.3:443", "ss://***#ssu", "vmess://***", "https://sub.example.com/…"} {
		if !strings.Contains(masked.YAML, want) {
			t.Fatalf("masked profile lacks %q:\n%s", want, masked.YAML)
		}
	}

	// Saved as shown: every secret stays.
	if _, err := s.PutProfile(api.Profile{YAML: masked.YAML, Revision: masked.Revision}); err != nil {
		t.Fatal(err)
	}
	if got := s.GetProfile(true).YAML; got != full.YAML {
		t.Fatalf("round trip changed the profile:\n%s\nwant\n%s", got, full.YAML)
	}

	// An edit beside a hidden secret keeps the secret (one that sends it
	// to another server does not: TestProfilePlaceholdersWithoutOriginalsAreRefused).
	m := s.GetProfile(false)
	edited := strings.Replace(m.YAML, "method: aes-128-gcm", "method: aes-256-gcm", 1)
	if edited == m.YAML {
		t.Fatalf("fixture changed:\n%s", m.YAML)
	}
	if _, err := s.PutProfile(api.Profile{YAML: edited, Revision: m.Revision}); err != nil {
		t.Fatal(err)
	}
	got := s.GetProfile(true).YAML
	if !strings.Contains(got, "aes-256-gcm") || !strings.Contains(got, secSS) {
		t.Fatalf("edit lost the password or the change:\n%s", got)
	}

	// The revision check still applies.
	if _, err := s.PutProfile(api.Profile{YAML: m.YAML, Revision: m.Revision}); err == nil {
		t.Fatal("a stale revision was accepted")
	}

	// secrets=true round trip, unchanged.
	f := s.GetProfile(true)
	if _, err := s.PutProfile(api.Profile{YAML: f.YAML, Revision: f.Revision}); err != nil {
		t.Fatal(err)
	}
	if s.GetProfile(true).YAML != f.YAML {
		t.Fatal("secrets=true round trip changed the profile")
	}
}

func TestProfilePlaceholdersWithoutOriginalsAreRefused(t *testing.T) {
	s := newSecretsService(t)
	m := s.GetProfile(false)
	before := s.GetProfile(true).YAML
	for name, yaml := range map[string]string{
		"new node":            strings.Replace(m.YAML, "proxies:\n", "proxies:\n    - name: new1\n      type: trojan\n      server: 10.0.0.8\n      port: 443\n      password: '***'\n", 1),
		"renamed node":        strings.Replace(strings.Replace(m.YAML, "name: ss1", "name: ss2", 1), "- ss1", "- ss2", 1),
		"edited masked link":  strings.Replace(m.YAML, "trojan://***@10.0.0.3:443", "trojan://***@10.0.0.7:443", 1),
		"renamed sub":         strings.Replace(m.YAML, "name: air", "name: air2", 1),
		"new masked sub link": strings.Replace(m.YAML, "subscriptions:\n", "subscriptions:\n    - name: other\n      url: https://other.example.com/…\n", 1),
		// A saved secret goes only where it went before.
		"node moved to another server": strings.Replace(m.YAML, "10.0.0.1", "evil.example", 1),
		"node moved to another port":   strings.Replace(m.YAML, "8388", "8389", 1),
		// Or via a node the caller runs.
		"node sent via another node": strings.Replace(m.YAML, "groups:\n", "via:\n    ss1: vl1\ngroups:\n", 1),
	} {
		if yaml == m.YAML {
			t.Fatalf("%s: fixture changed:\n%s", name, m.YAML)
		}
		for _, dry := range []bool{true, false} {
			_, err := s.PutProfile(api.Profile{YAML: yaml, Revision: m.Revision, DryRun: dry})
			var e *api.Error
			if !errors.As(err, &e) || e.Code != api.CodeInvalid || e.ReasonCode != api.ReasonSecretPlaceholder {
				t.Fatalf("%s (dry %v): %v", name, dry, err)
			}
			noSecrets(t, name+" error", e.Message+e.Suggestion)
		}
		if _, err := s.CheckProfile(yaml); err == nil {
			t.Fatalf("%s: check accepted it", name)
		}
	}
	if s.GetProfile(true).YAML != before {
		t.Fatal("a refused save changed the profile")
	}
}

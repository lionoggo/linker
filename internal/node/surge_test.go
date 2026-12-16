package node

import (
	"slices"
	"strings"
	"testing"
)

func TestSurgePolicySubscription(t *testing.T) {
	for _, prefix := range []string{"", "[Proxy]\n"} {
		r, err := ParseSubscription([]byte(prefix + "Example = ss, example.test, 8388, encrypt-method=aes-128-gcm, password=\"fake,only=secret\"\n"))
		if err != nil || len(r.Nodes) != 1 || r.Format != "surge" {
			t.Fatalf("subscription parsing failed %v", err)
		}
		if !strings.Contains(r.Nodes[0].Password, ",") {
			t.Fatal("quoted comma lost")
		}
	}
}
func TestSurgeErrorsHideValues(t *testing.T) {
	_, _, _, err := FromSurge("Example", "trojan, host.test, 443, password=fake-secret, unsupported=fake-sensitive")
	if err == nil || strings.Contains(err.Error(), "fake-") {
		t.Fatal("invalid or unsafe diagnostic")
	}
}

func TestSurgeSnellUsesSharedNodeFields(t *testing.T) {
	n, _, notes, err := FromSurge("Example", "snell, example.invalid, 443, psk=fake-only, obfs=tls, obfs-host=example.invalid, reuse=true")
	if err != nil || n.Type != TypeSnell || n.Version != 4 || n.Password == "" || n.Obfs != "tls" || n.ObfsHost != "example.invalid" || len(notes) != 1 {
		t.Fatal("Snell parameters were lost")
	}
	if _, _, _, err := FromSurge("Example", "snell, example.invalid, 443, psk=fake-only, version=6, obfs=tls"); err == nil {
		t.Fatal("Snell v6 accepted incompatible obfs")
	}
}

func TestSurgeUnsupportedSubscriptionDoesNotReplaceCache(t *testing.T) {
	if _, err := ParseSubscription([]byte("[Proxy]\nExample = snell, example.invalid, 443, psk=fake-only, version=1\n")); err == nil {
		t.Fatal("all-unsupported subscription must fail rather than replace nodes with an empty list")
	}
	for _, input := range []string{"socks5-tls, example.invalid, 443", "ss, example.invalid, 443, encrypt-method=aes-128-gcm, password=fake-only, tls=true", "http, example.invalid, 80, ws=true"} {
		if _, _, _, err := FromSurge("Example", input); err == nil {
			t.Fatal("unsupported secure transport was silently changed")
		}
	}
}

func TestSurgeVLESSPolicySubscription(t *testing.T) {
	const publicKey = "hSDwCYkwp1R0i33ctD73Wg2_Og0mOBr066SpjqqbTmo"
	const policies = `[Proxy]
TLS = vless, tls.example.test, 443, username=00000000-0000-4000-8000-000000000003, tls=true, sni=tls.example.test, alpn="h2,http/1.1", client-fingerprint=chromium-155, encryption=none
REALITY = vless, reality.example.test, 443, username=fixture-user, flow=xtls-rprx-vision-udp443, sni=cover.example.test, reality-public-key=hSDwCYkwp1R0i33ctD73Wg2/Og0mOBr066SpjqqbTmo=, reality-short-id=001122, skip-cert-verify=true
`
	r, err := ParseSubscription([]byte(policies))
	if err != nil {
		t.Fatal(err)
	}
	if r.Format != "surge" || len(r.Nodes) != 2 || len(r.Skipped) != 2 {
		t.Fatalf("wanted both nodes and two compatibility notes, got %d nodes and notes %+v", len(r.Nodes), r.Skipped)
	}
	tls := r.Nodes[0]
	if tls.Type != TypeVLESS || tls.UUID != "00000000-0000-4000-8000-000000000003" ||
		tls.TLS == nil || !tls.TLS.Enabled || tls.TLS.Reality != nil || tls.TLS.Insecure ||
		tls.TLS.SNI != "tls.example.test" || tls.TLS.Fingerprint != "chrome" ||
		!slices.Equal(tls.TLS.ALPN, []string{"h2", "http/1.1"}) {
		t.Fatal("VLESS TLS settings were not preserved")
	}
	reality := r.Nodes[1]
	if reality.Type != TypeVLESS || reality.UUID != "fixture-user" || reality.Flow != "xtls-rprx-vision" ||
		reality.TLS == nil || !reality.TLS.Enabled || reality.TLS.Insecure ||
		reality.TLS.SNI != "cover.example.test" || reality.TLS.Fingerprint != "chrome" ||
		reality.TLS.Reality == nil || reality.TLS.Reality.PublicKey != publicKey || reality.TLS.Reality.ShortID != "001122" {
		t.Fatal("VLESS REALITY settings were not preserved")
	}
}

func TestSurgeVLESSRejectsInvalidSettings(t *testing.T) {
	for _, extra := range []string{
		"tls=true, encryption=fake-unsupported",
		"tls=true, flow=fake-unsupported",
		"flow=xtls-rprx-vision",
		"tls=true, client-fingerprint=fake-unsupported",
		"tls=true, reality-public-key=",
		"reality-short-id=001122",
		"reality-public-key=fake-invalid",
		"reality-public-key=hSDwCYkwp1R0i33ctD73Wg2_Og0mOBr066SpjqqbTmo, reality-short-id=abc",
		"tls=true, xhttp=true",
	} {
		_, _, _, err := FromSurge("Example", "vless, example.test, 443, username=fixture-user, "+extra)
		if err == nil || strings.Contains(err.Error(), "fake-") {
			t.Fatal("expected a diagnostic without parameter values for invalid VLESS settings")
		}
	}
}

func TestSurgeVLESSAppleFingerprint(t *testing.T) {
	for _, fingerprint := range []string{"auto", "apple-26"} {
		n, _, notes, err := FromSurge("Example", "vless, example.test, 443, username=fixture-user, tls=true, client-fingerprint="+fingerprint)
		if err != nil || n.TLS == nil || n.TLS.Fingerprint != "safari" || len(notes) != 1 {
			t.Errorf("expected %s to map to Safari with a compatibility note", fingerprint)
		}
	}
}

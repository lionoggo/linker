package node

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// AmneziaWG settings of each version, as an AmneziaWG .conf writes them.
var amneziaConfs = map[string]struct {
	conf string
	want Amnezia
}{
	"1.0": {"Jc = 4\nJmin = 40\nJmax = 70\nS1 = 52\nS2 = 39\nH1 = 1307406231\nH2 = 849390193\nH3 = 1975549003\nH4 = 530617155",
		Amnezia{Jc: 4, Jmin: 40, Jmax: 70, S1: 52, S2: 39, H1: "1307406231", H2: "849390193", H3: "1975549003", H4: "530617155"}},
	"1.0 junk only": {"Jc = 4\nJmin = 40\nJmax = 70\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4",
		Amnezia{Jc: 4, Jmin: 40, Jmax: 70, H1: "1", H2: "2", H3: "3", H4: "4"}},
	"1.5 signature packets": {"Jc = 3\nS1 = 15\nS2 = 18\nH1 = 11\nH2 = 22\nH3 = 33\nH4 = 44\nI1 = <b 0xc2000000011122><r 16><t>\nI2 = <rc 8><rd 4>\nJ1 =\nItime = 0",
		Amnezia{Jc: 3, S1: 15, S2: 18, H1: "11", H2: "22", H3: "33", H4: "44", I1: "<b 0xc2000000011122><r 16><t>", I2: "<rc 8><rd 4>"}},
	"2.0": {"Jc = 3\nS1 = 15\nS2 = 68\nS3 = 20\nS4 = 10\nH1 = 1020-1040\nH2 = 2020-2040\nH3 = 3020-3040\nH4 = 4020-4040",
		Amnezia{Jc: 3, S1: 15, S2: 68, S3: 20, S4: 10, H1: "1020-1040", H2: "2020-2040", H3: "3020-3040", H4: "4020-4040"}},
	"3.1": {"S1 = 24\nS2 = 24\nS3 = 24\nS4 = 24\nH1 = 100-200\nH2 = 300-400\nH3 = 500-600\nH4 = 700-800\nHeaderProtectionKey = " + tWGKey +
		"\nContentPaddingAddition = 0-32\nRekeyTimeout = 4-6\nMaxHandshakeAttempts = 18\nRandomTrailers = true\nDisableCookies = false",
		Amnezia{S1: 24, S2: 24, S3: 24, S4: 24, H1: "100-200", H2: "300-400", H3: "500-600", H4: "700-800", HeaderProtectionKey: tWGKey,
			ContentPaddingAddition: "0-32", RekeyTimeout: "4-6", MaxHandshakeAttempts: "18", RandomTrailers: true}},
}

func TestAmneziaWGConfImports(t *testing.T) {
	for name, c := range amneziaConfs {
		res, err := ParseSubscription([]byte(strings.Replace(wgConf, "%s", c.conf, 1)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Nodes) != 1 || len(res.Skipped) != 0 {
			t.Fatalf("%s: %+v", name, res)
		}
		n := res.Nodes[0]
		if n.Type != TypeWireGuard || n.Name != "AmneziaWG wg.example.com:51820" || n.WireGuard.Amnezia == nil {
			t.Fatalf("%s: %s %q", name, n.Type, n.Name)
		}
		if *n.WireGuard.Amnezia != c.want {
			t.Errorf("%s: settings\n got %+v\nwant %+v", name, *n.WireGuard.Amnezia, c.want)
		}
		if n.WireGuard.PrivateKey != tWGKey || len(n.WireGuard.Peers) != 1 {
			t.Errorf("%s: the WireGuard part: %+v", name, n.WireGuard)
		}
	}
}

// All zero (or WireGuard's own message types) is plain WireGuard.
func TestAmneziaWGAllZeroIsWireGuard(t *testing.T) {
	for name, extra := range map[string]string{
		"zero":           "Jc = 0\nJmin = 0\nJmax = 0\nS1 = 0\nS2 = 0\nH1 = 1\nH2 = 2\nH3 = 3\nH4 = 4",
		"junk size only": "Jmin = 40\nJmax = 70",
		"empty 1.5 keys": "J1 =\nJ2 =\nJ3 =\nItime = 0",
	} {
		res, err := ParseSubscription([]byte(strings.Replace(wgConf, "%s", extra, 1)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Nodes) != 1 || res.Nodes[0].WireGuard.Amnezia != nil || res.Nodes[0].Name != "WireGuard wg.example.com:51820" {
			t.Errorf("%s: %+v", name, res.Nodes)
		}
	}
}

// AmneziaWG 1.5's J1-J3 and Itime were dropped in 2.0 and amneziawg-go v3
// has nothing for them: such a file is skipped with its own reason.
func TestAmneziaWG15OnlyKeysAreRefused(t *testing.T) {
	for _, extra := range []string{"Jc = 4\nJ1 = <b 0xabcdef>", "Jc = 4\nItime = 120", "J3 = <r 10>"} {
		res, err := ParseSubscription([]byte(strings.Replace(wgConf, "%s", extra, 1)))
		if err != nil {
			t.Fatalf("%q: %v", extra, err)
		}
		if len(res.Nodes) != 0 || len(res.Skipped) != 1 {
			t.Fatalf("%q: %+v", extra, res)
		}
		s := res.Skipped[0]
		if s.Code != SkipAmneziaWG15 || s.Item != "wg.example.com:51820" || !strings.Contains(s.Reason, "1.5") || strings.Contains(s.Reason, tWGKey) {
			t.Errorf("%q: %+v", extra, s)
		}
	}
	// In Clash too.
	_, err := FromClash(ClashProxy{"name": "a", "type": "wireguard", "server": "1.2.3.4", "port": 51820, "ip": "10.0.0.2",
		"private-key": tWGKey, "public-key": tWGKey, "amnezia-wg-option": map[string]any{"jc": 4, "itime": 60}})
	if skipCode(err) != SkipAmneziaWG15 {
		t.Errorf("clash itime: %v", err)
	}
}

func TestAmneziaWGBadSettings(t *testing.T) {
	for name, c := range map[string]struct{ conf, want string }{
		"word for a number":    {"Jc = four", "not a number"},
		"bad H range":          {"H1 = 5-a", "h1"},
		"H range backwards":    {"H1 = 200-100", "out of range"},
		"bad signature tag":    {"I1 = <x 12>", "signature"},
		"odd hex":              {"I1 = <b 0xabc>", "signature"},
		"jmin over jmax":       {"Jc = 3\nJmin = 80\nJmax = 40", "jmin"},
		"short protection key": {"S1 = 24\nS2 = 24\nS3 = 24\nS4 = 24\nHeaderProtectionKey = c2hvcnQ=", "32-byte"},
		"protection, small S":  {"S1 = 8\nS2 = 24\nS3 = 24\nS4 = 24\nHeaderProtectionKey = " + tWGKey, "12 or more"},
		"reserved bytes too":   {"Jc = 4", "reserved"},
	} {
		conf := strings.Replace(wgConf, "%s", c.conf, 1)
		if name == "reserved bytes too" {
			// Reserved bytes are not a .conf setting; set them in a profile.
			n := Node{Name: "a", Type: TypeWireGuard, Server: "1.2.3.4", Port: 1, WireGuard: &WireGuard{PrivateKey: tWGKey,
				LocalAddress: []string{"10.0.0.2/32"}, Peers: []WireGuardPeer{{PublicKey: tWGKey, Reserved: []int{1, 2, 3}}}, Amnezia: &Amnezia{Jc: 4}}}
			if err := n.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		_, err := ParseSubscription([]byte(conf))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err %v, want %q", name, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), tWGKey) {
			t.Errorf("%s: the error shows a key: %v", name, err)
		}
	}
}

func TestAmneziaWGClashImport(t *testing.T) {
	var p ClashProxy
	if err := yaml.Unmarshal([]byte(`{name: AWG, type: wireguard, server: 1.2.3.4, port: 51820, ip: 10.0.0.2, private-key: "`+tWGKey+`",
		public-key: "`+tWGKey+`", amnezia-wg-option: {jc: 3, jmin: 10, jmax: 50, s1: 15, s2: 18, s3: 20, s4: 10, h1: 1020-1040, h2: 2, h3: 3, h4: 4, i1: "<r 12>"}}`), &p); err != nil {
		t.Fatal(err)
	}
	n, err := FromClash(p)
	if err != nil {
		t.Fatal(err)
	}
	want := Amnezia{Jc: 3, Jmin: 10, Jmax: 50, S1: 15, S2: 18, S3: 20, S4: 10, H1: "1020-1040", H2: "2", H3: "3", H4: "4", I1: "<r 12>"}
	if n.WireGuard.Amnezia == nil || *n.WireGuard.Amnezia != want {
		t.Fatalf("settings %+v", n.WireGuard.Amnezia)
	}
	// And back: Clash export keeps them, numbers as numbers.
	out, err := ToClash(*n)
	if err != nil {
		t.Fatal(err)
	}
	opt, _ := out["amnezia-wg-option"].(map[string]any)
	if opt["jc"] != 3 || opt["h1"] != "1020-1040" || opt["h2"] != uint64(2) || opt["i1"] != "<r 12>" {
		t.Errorf("export %v", opt)
	}
	b, _ := yaml.Marshal(out)
	var again ClashProxy
	_ = yaml.Unmarshal(b, &again)
	n2, err := FromClash(again)
	if err != nil || *n2.WireGuard.Amnezia != want {
		t.Errorf("round trip: %v %+v", err, n2)
	}
	// No share link: wireguard:// has no AmneziaWG fields.
	if _, _, err := ShareURI(*n); !errors.As(err, new(ErrNoShareLink)) {
		t.Errorf("share link: %v", err)
	}
	// 3.x settings have no Clash form.
	n.WireGuard.Amnezia.RandomTrailers = true
	if _, err := ToClash(*n); err == nil || !strings.Contains(err.Error(), "AmneziaWG 3") {
		t.Errorf("3.x to Clash: %v", err)
	}
}

// The header protection key is a secret like the private key.
func TestAmneziaWGProtectionKeyIsSecret(t *testing.T) {
	c := amneziaConfs["3.1"]
	res, err := ParseSubscription([]byte(strings.Replace(wgConf, "%s", c.conf, 1)))
	if err != nil {
		t.Fatal(err)
	}
	n := res.Nodes[0]
	n.WireGuard.Amnezia.HeaderProtectionKey = "aGVhZGVyaGVhZGVyaGVhZGVyaGVhZGVyaGVhZGVyMDA="
	hpk := n.WireGuard.Amnezia.HeaderProtectionKey
	if r := n.Redacted(); r.WireGuard.Amnezia.HeaderProtectionKey != "***" || n.WireGuard.Amnezia.HeaderProtectionKey != hpk {
		t.Errorf("redacted: %q (original %q)", r.WireGuard.Amnezia.HeaderProtectionKey, n.WireGuard.Amnezia.HeaderProtectionKey)
	}
	if p := n.WithPlaceholders(); p.WireGuard.Amnezia.HeaderProtectionKey != PlaceholderHeaderKey {
		t.Errorf("placeholder: %q", p.WireGuard.Amnezia.HeaderProtectionKey)
	}
	found := false
	for _, s := range n.Secrets() {
		found = found || s == hpk
	}
	if !found {
		t.Error("Secrets() leaves out the header protection key")
	}
	fields := strings.Join(n.CredentialFields(), " ")
	if !strings.Contains(fields, "wireguard.amnezia.header_protection_key") {
		t.Errorf("secret fields: %s", fields)
	}
	// A placeholder is accepted until it is filled in.
	ph := n.WithPlaceholders()
	if err := ph.Validate(); err != nil && strings.Contains(err.Error(), "header_protection_key") {
		t.Errorf("placeholder refused: %v", err)
	}
}

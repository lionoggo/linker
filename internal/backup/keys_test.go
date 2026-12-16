package backup

import (
	"bytes"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// keyNodes are nodes whose secrets are keys rather than passwords.
func keyProfile() *profile.Profile {
	p := profile.Default()
	p.Proxies = []profile.ProxyEntry{
		{Node: node.Node{Name: "ssh-key", Type: node.TypeSSH, Server: "192.0.2.1", Port: 22, Username: "fixture-ssh-user",
			PrivateKey: "fixture-ssh-private-key", PrivateKeyPassphrase: "fixture-ssh-passphrase"}},
		{Node: node.Node{Name: "wg", Type: node.TypeWireGuard, Server: "192.0.2.2", Port: 51820, WireGuard: &node.WireGuard{
			PrivateKey: "fixture-wg-private-key", LocalAddress: []string{"10.0.0.2/32"},
			Peers: []node.WireGuardPeer{{PublicKey: "peer-public", PreSharedKey: "fixture-wg-psk"}}}}},
		{Node: node.Node{Name: "stls", Type: node.TypeShadowsocks, Server: "192.0.2.3", Port: 443, Method: "aes-128-gcm", Password: "fixture-ss-pw",
			ShadowTLS: &node.ShadowTLS{Version: 3, Password: "fixture-shadowtls-pw", SNI: "example.com"}}},
	}
	p.Groups = []profile.Group{{Name: "Proxy", Type: "select", Proxies: []string{"ssh-key", "wg", "stls"}}}
	p.Rules = []string{"MATCH,Proxy"}
	p.Overrides = []profile.Override{{Name: "extra", Scope: "all", Nodes: &profile.OverrideNodes{
		Add:   []profile.ProxyEntry{{Node: node.Node{Name: "added", Type: node.TypeTrojan, Server: "192.0.2.4", Port: 443, Password: "fixture-override-pw"}}},
		Patch: []profile.NodePatch{{Match: "^wg$", Set: map[string]any{"transport.headers": map[string]any{"Authorization": "fixture-override-header"}}}},
	}}}
	return p
}

var keyFixtures = []string{"fixture-ssh-user", "fixture-ssh-private-key", "fixture-ssh-passphrase", "fixture-wg-private-key", "fixture-wg-psk",
	"fixture-ss-pw", "fixture-shadowtls-pw", "fixture-override-pw", "fixture-override-header"}

// A public export leaves out SSH and WireGuard keys, the ShadowTLS
// password and the secrets in overrides, and a restore onto the same
// configuration puts every one of them back.
func TestPublicExportLeavesOutKeys(t *testing.T) {
	p := keyProfile()
	d, err := Export(p, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Encode(d)
	for _, f := range keyFixtures {
		if bytes.Contains(b, []byte(f)) {
			t.Errorf("public export holds %s", f)
		}
	}
	decoded, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	got, issues, err := prepareT(decoded, p)
	if err != nil || len(issues) > 0 {
		t.Fatalf("restore onto the same configuration: %v %v", err, issues)
	}
	after, _ := Export(got, nil, nil, true)
	ab, _ := Encode(after)
	for _, f := range keyFixtures {
		if !bytes.Contains(ab, []byte(f)) {
			t.Errorf("restore lost %s", f)
		}
	}
	// Onto a configuration without them: nodes are kept, marked as missing
	// their credentials (with the fields); override secrets are listed.
	restored, issues, err := prepareT(decoded, profile.Default())
	if err != nil {
		t.Fatal(err)
	}
	wantFields := map[string][]string{
		"ssh-key": {"private_key", "private_key_passphrase", "username"},
		"wg":      {"wireguard.peers.0.pre_shared_key", "wireguard.private_key"},
		"stls":    {"password", "shadow_tls.password"},
	}
	for _, e := range restored.Proxies {
		if want := wantFields[e.Node.Name]; !e.Node.MissingCredentials || !slices.Equal(e.Node.MissingFields, want) {
			t.Errorf("%s: marked %v, fields %v, want %v", e.Node.Name, e.Node.MissingCredentials, e.Node.MissingFields, want)
		}
	}
	for _, want := range []string{"override node: extra / added", "override headers: extra / patch 0"} {
		if !slices.Contains(issues, want) {
			t.Errorf("missing issue %q in %v", want, issues)
		}
	}
	// A key changed since is kept, not overwritten.
	cur := keyProfile()
	cur.Proxies[1].Node.WireGuard.PrivateKey = "fixture-wg-new-key"
	got, issues, err = prepareT(decoded, cur)
	if err != nil || len(issues) > 0 || got.Proxies[1].Node.WireGuard.PrivateKey != "fixture-wg-new-key" {
		t.Fatalf("changed key: %v %v", err, issues)
	}
}

// A public file can't smuggle a key or a header value past its manifest.
func TestPublicRestoreRefusesSmuggledKeys(t *testing.T) {
	for name, edit := range map[string]func(d *Document){
		"ssh":       func(d *Document) { d.Profile.Proxies[0].Node.PrivateKey = "smuggled" },
		"wireguard": func(d *Document) { d.Profile.Proxies[1].Node.WireGuard.Peers[0].PreSharedKey = "smuggled" },
		"shadowtls": func(d *Document) { d.Profile.Proxies[2].Node.ShadowTLS.Password = "smuggled" },
		"override":  func(d *Document) { d.Profile.Overrides[0].Nodes.Add[0].Node.Password = "smuggled" },
		"header": func(d *Document) {
			d.Profile.Overrides[0].Nodes.Patch[0].Set["transport.headers"] = map[string]any{"Authorization": "smuggled"}
		},
	} {
		d, _ := Export(keyProfile(), nil, nil, false)
		edit(d)
		if _, _, err := prepareT(d, keyProfile()); err == nil {
			t.Errorf("%s: smuggled secret accepted", name)
		}
	}
}

// Public backups made before keys were left out (keys in the clear, the
// node's identity digested with them) still restore.
func TestLegacyPublicBackupStillRestores(t *testing.T) {
	p := keyProfile()
	p.Overrides = nil
	d, _ := Export(p, nil, nil, false)
	// Make it as the old redaction did.
	full, _ := normalize(p)
	for i := range d.Profile.Proxies {
		n := full.Proxies[i].Node
		d.Profile.Proxies[i].Node = legacyPublicNode(n)
		for j := range d.Omitted {
			if d.Omitted[j].Kind == "node" && d.Omitted[j].Name == n.Name {
				d.Omitted[j].Identity = digest(d.Salt, legacyPublicNode(n))
			}
		}
	}
	got, issues, err := prepareT(d, p)
	if err != nil || len(issues) > 0 {
		t.Fatalf("legacy restore: %v %v", err, issues)
	}
	if got.Proxies[0].Node.PrivateKey != "fixture-ssh-private-key" || got.Proxies[2].Node.Password != "fixture-ss-pw" {
		t.Fatal("legacy restore lost secrets")
	}
}

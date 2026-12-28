package profile

import "testing"

// The issue's profile (#415): automatic groups first, the select group
// Home picks from after them, unmatched traffic to it, no global.
const smartFirst = `mode: global
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - uri: "trojan://pw@jp.example.com:443#JP"
groups:
  - {name: Auto, type: smart, proxies: [HK, JP]}
  - {name: Auto JP, type: smart, proxies: [JP]}
  - {name: Proxy, type: select, proxies: [Auto, HK, JP]}
rules: ["MATCH,Proxy"]
`

func resolveYAML(t *testing.T, y string) *Resolved {
	t.Helper()
	p, err := Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Without global, global mode uses the group Home picks a line in, not
// whichever group comes first.
func TestGlobalPolicyDefaultsToHomeGroup(t *testing.T) {
	if got := resolveYAML(t, smartFirst).GlobalPolicy(); got != "Proxy" {
		t.Fatalf("global = %s, want the main group Proxy", got)
	}
	// An explicit global stays as it is.
	if got := resolveYAML(t, "global: Auto JP\n"+smartFirst).GlobalPolicy(); got != "Auto JP" {
		t.Fatalf("explicit global = %s", got)
	}
	// An app's own group is never the main group.
	appFirst := `mode: global
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: "App: Telegram", type: select, proxies: [HK]}
  - {name: Auto, type: smart, proxies: [HK]}
  - {name: Proxy, type: select, proxies: [Auto, HK]}
`
	if got := resolveYAML(t, appFirst).GlobalPolicy(); got != "Proxy" {
		t.Fatalf("with an app group first: %s", got)
	}
	// No select group: as before, the first group, then the first node,
	// then DIRECT.
	noSelect := `mode: global
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Auto, type: smart, proxies: [HK]}
`
	if got := resolveYAML(t, noSelect).GlobalPolicy(); got != "Auto" {
		t.Fatalf("no select group: %s", got)
	}
	if got := resolveYAML(t, "mode: global\nproxies:\n  - uri: \"trojan://pw@hk.example.com:443#HK\"\n").GlobalPolicy(); got != "HK" {
		t.Fatalf("no groups: %s", got)
	}
	if got := resolveYAML(t, "mode: global\n").GlobalPolicy(); got != PolicyDirect {
		t.Fatalf("nothing: %s", got)
	}
}

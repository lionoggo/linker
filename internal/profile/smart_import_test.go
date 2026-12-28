package profile

import (
	"strings"
	"testing"
)

func TestSmartGroupsImport(t *testing.T) {
	p, warns, err := FromClash([]byte(`
proxies:
  - {name: HK, type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: JP, type: ss, server: jp.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
proxy-groups:
  - {name: Auto, type: smart, proxies: [HK, JP], url: "https://cp.example.com/generate_204", interval: 300, timeout: 2500, uselightgbm: true, policy-priority: "HK:1.2"}
  - {name: Odd, type: mystery, proxies: [HK, JP]}
rules:
  - MATCH,Auto
`))
	if err != nil {
		t.Fatal(err)
	}
	g := p.Groups[0]
	if g.Type != GroupSmart || g.Timeout != 2500 || g.Interval != "300s" || g.URL == "" {
		t.Fatalf("clash smart: %+v", g)
	}
	// Unknown types import as before (select, with a warning).
	if p.Groups[1].Type != GroupSelect {
		t.Fatalf("clash unknown type: %+v", p.Groups[1])
	}
	var text []string
	for _, w := range warns {
		text = append(text, w.Item+": "+w.Reason)
	}
	all := strings.Join(text, "\n")
	for _, want := range []string{"group Auto: smart option uselightgbm is not imported", "group Auto: smart option policy-priority is not imported", `group Odd: type "mystery" imported as select`} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning %q in:\n%s", want, all)
		}
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}

	p, warns, err = FromSurge([]byte(`[Proxy]
HK = ss, hk.example.com, 8388, encrypt-method=aes-128-gcm, password=pw
JP = ss, jp.example.com, 8388, encrypt-method=aes-128-gcm, password=pw

[Proxy Group]
Auto = smart, HK, JP, url=https://cp.example.com/generate_204, interval=300, timeout=2.5, policy-priority="HK:1.2"

[Rule]
FINAL,Auto
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range p.Groups {
		if g.Name == "Auto" {
			if g.Type != GroupSmart || g.Timeout != 2500 || g.Interval != "5m0s" {
				t.Fatalf("surge smart: %+v", g)
			}
			found := false
			for _, w := range warns {
				found = found || strings.Contains(w.Reason, "policy-priority is not imported")
			}
			if !found {
				t.Errorf("no policy-priority warning: %+v", warns)
			}
			if _, err := p.Resolve(nil); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("surge: no Auto group: %+v", p.Groups)
}

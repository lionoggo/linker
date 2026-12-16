package daemon

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

func items(l []api.ChangeItem) string {
	var out []string
	for _, c := range l {
		out = append(out, c.Action+" "+c.Kind+" "+c.Name)
	}
	return strings.Join(out, "; ")
}

func TestProfileChanges(t *testing.T) {
	a, err := profile.Parse([]byte(`mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
  - {name: jp, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk, jp]}
rules:
  - DOMAIN,a.example,Proxy
  - DOMAIN,b.example,DIRECT
  - MATCH,Proxy
nicknames: {hk: Hong Kong}
`))
	if err != nil {
		t.Fatal(err)
	}
	b := a.Clone()
	b.Mode = profile.ModeGlobal
	b.Proxies = b.Proxies[1:] // hk goes
	b.Proxies = append(b.Proxies, profile.ProxyEntry{URI: "", Node: b.Proxies[0].Node})
	b.Proxies[1].Name, b.Proxies[1].Server = "us", "10.0.0.3"
	b.Groups[0].Proxies = []string{"jp", "us"}
	b.Rules = []string{"DOMAIN,b.example,DIRECT", "DOMAIN,c.example,Proxy", "MATCH,Proxy"}
	b.Nicknames = map[string]string{"jp": "Tokyo"}
	got := items(profileChanges(a, b))
	want := "add node us; remove node hk; update group Proxy; add rule DOMAIN,c.example,Proxy; remove rule DOMAIN,a.example,Proxy; add nickname jp; remove nickname hk; update setting mode"
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := items(profileChanges(a, a.Clone())); got != "" {
		t.Fatalf("no change: %s", got)
	}
	c := a.Clone()
	c.Rules = []string{"DOMAIN,b.example,DIRECT", "DOMAIN,a.example,Proxy", "MATCH,Proxy"}
	if got := items(profileChanges(a, c)); got != "move rule order" {
		t.Fatalf("reorder: %s", got)
	}
}

// A dry run says item by item what it would do, names only.
func TestChangesOnChangeResults(t *testing.T) {
	s := newGroupService(t)
	ch, err := s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal, DryRun: true})
	if err != nil || items(ch.Changes) != "update setting mode" {
		t.Fatalf("mode: %s %v", items(ch.Changes), err)
	}
	ch, err = s.AddRule(api.RuleAdd{Rule: "DOMAIN,x.example,DIRECT", DryRun: true})
	if err != nil || items(ch.Changes) != "add rule DOMAIN,x.example,DIRECT" {
		t.Fatalf("rule: %s %v", items(ch.Changes), err)
	}
	// Nothing to do: nothing listed.
	ch, err = s.SetMode(api.ModeRequest{Mode: s.prof.Mode})
	if err != nil || len(ch.Changes) != 0 {
		t.Fatalf("same mode: %s", items(ch.Changes))
	}
	// Thousands of lines: the first hundred, and how many more.
	var text strings.Builder
	for i := range 250 {
		fmt.Fprintf(&text, "socks5://10.1.%d.%d:1080#bulk-%d\n", i/200, i%200, i)
	}
	res, err := s.ImportNodes(api.ImportRequest{Text: text.String(), DryRun: true})
	if err != nil || len(res.Changes) != api.MaxChangeItems || res.ChangesMore < 150 {
		t.Fatalf("bulk: %d items, %d more, %v", len(res.Changes), res.ChangesMore, err)
	}
}

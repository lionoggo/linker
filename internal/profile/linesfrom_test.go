package profile

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/node"
)

const linesFromYAML = `
mode: rule
listen: 127.0.0.1:7890
proxies:
  - {name: home, type: socks, server: 10.0.0.9, port: 1080}
subscriptions:
  - {name: tapnow, url: https://a.example/sub}
  - {name: other, url: https://b.example/sub}
groups:
  - {name: Proxy, type: select, proxies: [Auto, JP, home, other-1, DIRECT], include_all: true}
  - {name: Auto, type: url-test, include_all: true}
  - {name: JP, type: select, proxies: [other-1, tap-1]}
  - {name: AI, type: select, include_all: true}
rules:
  - MATCH,Proxy
`

func linesFromSubs(name string) []node.Node {
	n := func(s string) node.Node { return node.Node{Name: s, Type: "socks", Server: "10.0.0.1", Port: 1080} }
	switch name {
	case "tapnow":
		return []node.Node{n("tap-1"), n("tap-2")}
	case "other":
		return []node.Node{n("other-1")}
	}
	return nil
}

func resolveLinesFrom(t *testing.T, from string) *Resolved {
	t.Helper()
	p, err := Parse([]byte(linesFromYAML))
	if err != nil {
		t.Fatal(err)
	}
	p.LinesFrom = from
	r, err := p.Resolve(linesFromSubs)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func members(t *testing.T, r *Resolved, group string) []string {
	t.Helper()
	g, ok := r.Group(group)
	if !ok {
		t.Fatalf("no group %s", group)
	}
	return g.Members
}

// lines_from limits the main group (lines listed by hand too) and its
// automatic group to one source; nested groups, DIRECT and other groups
// keep theirs.
func TestLinesFrom(t *testing.T) {
	all := resolveLinesFrom(t, "")
	if got := members(t, all, "Proxy"); !slices.Equal(got, []string{"Auto", "JP", "home", "other-1", "DIRECT", "tap-1", "tap-2"}) {
		t.Fatalf("all: %v", got)
	}
	if all.Sources["home"] != LinesFromProfile || all.Sources["tap-1"] != "subscription:tapnow" || all.Sources["other-1"] != "subscription:other" {
		t.Fatalf("sources: %v", all.Sources)
	}

	r := resolveLinesFrom(t, "subscription:tapnow")
	if got := members(t, r, "Proxy"); !slices.Equal(got, []string{"Auto", "JP", "DIRECT", "tap-1", "tap-2"}) {
		t.Errorf("Proxy: %v", got)
	}
	if got := members(t, r, "Auto"); !slices.Equal(got, []string{"tap-1", "tap-2"}) {
		t.Errorf("Auto: %v", got)
	}
	// A group the person made (a region group) and other groups stay.
	if got := members(t, r, "JP"); !slices.Equal(got, []string{"other-1", "tap-1"}) {
		t.Errorf("JP: %v", got)
	}
	if got := members(t, r, "AI"); len(got) != 4 {
		t.Errorf("AI: %v", got)
	}

	m := resolveLinesFrom(t, LinesFromProfile)
	if got := members(t, m, "Proxy"); !slices.Equal(got, []string{"Auto", "JP", "home", "DIRECT"}) {
		t.Errorf("profile Proxy: %v", got)
	}
	if got := members(t, m, "Auto"); !slices.Equal(got, []string{"home"}) {
		t.Errorf("profile Auto: %v", got)
	}

	// A source that is not there limits nothing.
	if got := members(t, resolveLinesFrom(t, "subscription:gone"), "Proxy"); len(got) != 7 {
		t.Errorf("unknown source: %v", got)
	}
}

// An automatic group left with no lines rejects instead of going direct.
func TestLinesFromEmptyAuto(t *testing.T) {
	p, err := Parse([]byte(`
mode: rule
listen: 127.0.0.1:7890
subscriptions:
  - {name: tapnow, url: https://a.example/sub}
groups:
  - {name: Proxy, type: select, proxies: [Auto, DIRECT]}
  - {name: Auto, type: url-test, include_all: true}
rules:
  - MATCH,Proxy
`))
	if err != nil {
		t.Fatal(err)
	}
	p.LinesFrom = LinesFromProfile // no lines added by hand
	r, err := p.Resolve(linesFromSubs)
	if err != nil {
		t.Fatal(err)
	}
	if g, _ := r.Group("Auto"); !slices.Equal(g.Members, []string{PolicyReject}) || g.Type != GroupSelect {
		t.Fatalf("Auto: %+v", g)
	}
}

// An imported config keeps this computer's current subscription.
func TestImportLocalKeepsLinesFrom(t *testing.T) {
	cur, _ := Parse([]byte(linesFromYAML))
	cur.LinesFrom = "subscription:tapnow"
	imp, _ := Parse([]byte(linesFromYAML))
	got, _ := ImportLocal(cur, imp, nil)
	if got.LinesFrom != "subscription:tapnow" {
		t.Fatalf("lines_from %q", got.LinesFrom)
	}
}

// lines_off leaves sources out of the main group and its automatic group;
// lines_from, when set, wins over it; unknown sources change nothing.
func TestLinesOff(t *testing.T) {
	resolve := func(from string, off ...string) *Resolved {
		t.Helper()
		p, err := Parse([]byte(linesFromYAML))
		if err != nil {
			t.Fatal(err)
		}
		p.LinesFrom, p.LinesOff = from, off
		r, err := p.Resolve(linesFromSubs)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := resolve("", "subscription:other")
	if got := members(t, r, "Proxy"); !slices.Equal(got, []string{"Auto", "JP", "home", "DIRECT", "tap-1", "tap-2"}) {
		t.Errorf("Proxy: %v", got)
	}
	if got := members(t, r, "Auto"); !slices.Equal(got, []string{"home", "tap-1", "tap-2"}) {
		t.Errorf("Auto: %v", got)
	}
	if got := members(t, r, "JP"); !slices.Equal(got, []string{"other-1", "tap-1"}) {
		t.Errorf("JP: %v", got)
	}
	if got := members(t, resolve("", LinesFromProfile, "subscription:tapnow"), "Auto"); !slices.Equal(got, []string{"other-1"}) {
		t.Errorf("two off: %v", got)
	}
	if got := members(t, resolve("subscription:other", "subscription:other"), "Auto"); !slices.Equal(got, []string{"other-1"}) {
		t.Errorf("lines_from wins: %v", got)
	}
	if got := members(t, resolve("", "subscription:gone"), "Proxy"); len(got) != 7 {
		t.Errorf("unknown source: %v", got)
	}
}

// A smart group in the main group (Linker's own Auto) is limited too.
func TestLinesOffSmartAuto(t *testing.T) {
	p, err := Parse([]byte(strings.Replace(linesFromYAML, "{name: Auto, type: url-test, include_all: true}", "{name: Auto, type: smart, include_all: true}", 1)))
	if err != nil {
		t.Fatal(err)
	}
	p.LinesOff = []string{"subscription:tapnow"}
	r, err := p.Resolve(linesFromSubs)
	if err != nil {
		t.Fatal(err)
	}
	if got := members(t, r, "Auto"); !slices.Equal(got, []string{"home", "other-1"}) {
		t.Fatalf("smart Auto: %v", got)
	}
}

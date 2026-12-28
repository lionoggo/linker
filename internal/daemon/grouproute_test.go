package daemon

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// An app, a site and everything else can go straight through one of the
// person's policy groups: the rule names the group, no "App:" group is
// made, and rules already naming a group read as that group (#311).
func TestRouteThroughPolicyGroup(t *testing.T) {
	home := t.TempDir()
	const prof = `mode: rule
listen: 127.0.0.1:27998
proxies:
  - {name: jp-1, type: socks, server: 10.0.0.1, port: 1080}
  - {name: us-1, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [Japan, jp-1, us-1]}
  - {name: Japan, type: url-test, proxies: [jp-1]}
  - {name: Backup, type: select, proxies: [us-1]}
  - {name: Auto, type: smart, include_all: true}
rules:
  - PROCESS-NAME,Slack,Backup
  - MATCH,Proxy
`
	if err := os.WriteFile(home+"/profile.yaml", []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Status().RouteGroups; !slices.Equal(got, []string{"Japan", "Backup"}) {
		t.Fatalf("route groups %q, want Japan and Backup (not the main group, Auto or apps' groups)", got)
	}
	s.apps.observe([]core.Connection{
		{Process: "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT"},
		{Process: "/Applications/Slack.app/Contents/MacOS/Slack"},
	}, time.Now())
	app := func(name string) api.AppInfo {
		t.Helper()
		for _, a := range s.Apps().Apps {
			if a.Name == name {
				return a
			}
		}
		t.Fatalf("no app %s", name)
		return api.AppInfo{}
	}
	// A rule written by hand that names a group reads as that group.
	if a := app("Slack"); a.Route != "group:Backup" {
		t.Fatalf("hand-written group rule: route %q", a.Route)
	}

	// First a line, which makes the app's own group; then a group, which
	// replaces it with a rule naming the group.
	if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: "node:us-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: "group:Japan"}); err != nil {
		t.Fatal(err)
	}
	if a := app("ChatGPT"); a.Route != "group:Japan" || a.Rule != "Japan" {
		t.Fatalf("group choice: route %q rule %q", a.Route, a.Rule)
	}
	if !slices.Contains(s.prof.Rules, "PROCESS-NAME,ChatGPT,Japan") {
		t.Fatalf("rules %q", s.prof.Rules)
	}
	for _, g := range s.prof.Groups {
		if strings.HasPrefix(g.Name, "App: ") {
			t.Fatalf("app group %q left behind", g.Name)
		}
	}
	if got := s.Status().RouteGroups; !slices.Equal(got, []string{"Japan", "Backup"}) {
		t.Fatalf("route groups after: %q", got)
	}
	// Back to a line: the app's own group again.
	if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: "auto"}); err != nil {
		t.Fatal(err)
	}
	if a := app("ChatGPT"); a.Route != "auto" || a.Rule != "App: ChatGPT" {
		t.Fatalf("back to auto: route %q rule %q", a.Route, a.Rule)
	}

	// Sites and everything else.
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "example.com", Via: "group:Backup"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Final: true, Via: "group:Japan"}); err != nil {
		t.Fatal(err)
	}
	sites := s.Sites()
	if sites.Final.Route != "group:Japan" || len(sites.Sites) != 1 || sites.Sites[0].Route != "group:Backup" {
		t.Fatalf("sites: final %+v, sites %+v", sites.Final, sites.Sites)
	}

	// Not a group a rule may name.
	for _, via := range []string{"group:Nope", "group:App: ChatGPT", "group:"} {
		if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: via, DryRun: true}); err == nil {
			t.Fatalf("%s accepted", via)
		}
	}
}

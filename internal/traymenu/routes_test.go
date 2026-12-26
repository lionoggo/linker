package traymenu

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/i18n/webdict"
)

var now = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

// routesIn is a menu with apps and sites that have lines of their own.
func routesIn() Input {
	x := in(status())
	x.AppsAt = now
	x.Regions = map[string]api.Region{"hk-01": {Country: "HK"}, "jp-01": {Country: "jp"}}
	x.Apps = []api.AppInfo{
		{Name: "Zed", Route: "auto", LastSeen: now.Add(-2 * time.Minute)},
		{Name: "ChatGPT", Route: "JP", LastSeen: now.Add(-time.Minute)},
		{Name: "Safari", Route: "follow", LastSeen: now}, // no choice of its own: not listed
		{Name: "Mail", Route: "node:hk-01", LastSeen: now.Add(-3 * time.Hour)},
	}
	x.Sites = &api.Sites{
		Categories: []api.SiteCategory{
			{ID: "ai", SiteRoute: api.SiteRoute{Route: "US"}},
			{ID: "ads", SiteRoute: api.SiteRoute{Route: "reject"}},
			{ID: "cn", SiteRoute: api.SiteRoute{Route: "off"}},
		},
		Sites: []api.SiteRule{{Domain: "openai.com", SiteRoute: api.SiteRoute{Route: "proxy"}}, {Domain: "bank.example", Exact: true, SiteRoute: api.SiteRoute{Route: "direct"}}},
		Lists: []api.RuleListInfo{{Name: "Corp", SiteRoute: api.SiteRoute{Route: "custom"}}, {Name: "Unused", SiteRoute: api.SiteRoute{Route: "off"}}},
	}
	return x
}

// routesMenu is the "Apps & Sites" submenu (t may be nil in examples).
func routesMenu(t *testing.T, x Input) Item {
	if t != nil {
		t.Helper()
	}
	m := Build(x)
	for _, it := range m.Items {
		if it.Kind == Submenu && it.Label == "Apps & Sites" {
			return it
		}
	}
	if t != nil {
		t.Fatalf("no Apps & Sites submenu:\n%s", Dump(m))
	}
	return Item{}
}

func labels(items []Item) []string {
	var out []string
	for _, it := range items {
		if it.Kind != Separator {
			out = append(out, it.Label)
		}
	}
	return out
}

func TestRoutesRows(t *testing.T) {
	sub := routesMenu(t, routesIn())
	// Recent apps by name, then the others, then kinds of sites in the
	// page's order, then sites and lists by name. Choices that are off or
	// follow the home page are not rows.
	want := []string{
		"ChatGPT: 🇯🇵 JP", "Zed: Fastest", "Mail: hk-01",
		"AI tools: 🇺🇸 US", "Ads and trackers: Block (don't open)",
		"bank.example: Direct", "Corp: Custom", "openai.com: Current line",
	}
	if got := labels(sub.Items); !slices.Equal(got, want) {
		t.Fatalf("rows:\n%q\nwant\n%q", got, want)
	}
	// The menu sits just above the copy command.
	m := Build(routesIn())
	i := slices.IndexFunc(m.Items, func(it Item) bool { return it.Label == "Apps & Sites" })
	if i < 0 || m.Items[i-1].Kind != Separator || !strings.HasPrefix(m.Items[i+2].Label, "Copy Terminal") {
		t.Fatalf("placement:\n%s", Dump(m))
	}
	// Nothing to choose: no submenu.
	x := in(status())
	x.Apps = []api.AppInfo{{Name: "Safari", Route: "follow"}}
	if strings.Contains(Dump(Build(x)), "Apps & Sites") {
		t.Fatal("an empty Apps & Sites menu")
	}
}

func TestRouteChoices(t *testing.T) {
	sub := routesMenu(t, routesIn())
	app, _ := find(sub.Items, "ChatGPT")
	got := Dump(Model{Items: app.Items})
	want := `( ) Current line
( ) Fastest
----
~ Always leave from
( ) 🇭🇰 HK (1)
(x) 🇯🇵 JP (1)
----
~ Or always this line
( ) hk-01  ·  120 ms
( ) jp-01
----
( ) Direct
`
	if got != want {
		t.Fatalf("app choices:\n%s\nwant\n%s", got, want)
	}
	jp, _ := find(app.Items, "🇯🇵 JP")
	hk, _ := find(app.Items, "hk-01")
	direct, _ := find(app.Items, "Direct")
	home, _ := find(app.Items, "Current line")
	for it, a := range map[*Item]Action{
		&jp: {Kind: ActRouteApp, App: "ChatGPT", Via: "JP"}, &hk: {Kind: ActRouteApp, App: "ChatGPT", Via: "node:hk-01"},
		&direct: {Kind: ActRouteApp, App: "ChatGPT", Via: "direct"}, &home: {Kind: ActRouteApp, App: "ChatGPT", Via: "follow"},
	} {
		if it.Action != a {
			t.Errorf("%s: %+v, want %+v", it.Label, it.Action, a)
		}
	}

	// A kind of site: Default first, Block last; Current line sends proxy.
	ai, _ := find(sub.Items, "AI tools")
	if l := labels(ai.Items); l[0] != "Default" || l[1] != "Current line" || l[len(l)-1] != "Block (don't open)" {
		t.Fatalf("category choices: %q", l)
	}
	if h, _ := find(ai.Items, "Current line"); h.Action != (Action{Kind: ActRouteSite, Category: "ai", Via: "proxy"}) {
		t.Fatalf("category home: %+v", h.Action)
	}
	// Ads: allow or block, as on the Sites page.
	ads, _ := find(sub.Items, "Ads and trackers")
	if l := labels(ads.Items); !slices.Equal(l, []string{"Allow", "Block (don't open)"}) || !ads.Items[1].Checked {
		t.Fatalf("ads choices: %+v", ads.Items)
	}
	// A site has no Default (removing it is the page's); proxy is checked as
	// Current line; Exact goes along.
	site, _ := find(sub.Items, "openai.com")
	if l := labels(site.Items); l[0] != "Current line" || !site.Items[0].Checked {
		t.Fatalf("site choices: %+v", site.Items)
	}
	bank, _ := find(sub.Items, "bank.example")
	if d, _ := find(bank.Items, "Direct"); !d.Checked || d.Action != (Action{Kind: ActRouteSite, Domain: "bank.example", Exact: true, Via: "direct"}) {
		t.Fatalf("exact site: %+v", d)
	}
	// A list with rules Linker did not write: nothing checked.
	corp, _ := find(sub.Items, "Corp")
	if slices.ContainsFunc(corp.Items, func(it Item) bool { return it.Checked }) {
		t.Fatalf("custom list has a checked choice: %+v", corp.Items)
	}
	if b, _ := find(corp.Items, "Block"); b.Action != (Action{Kind: ActRouteSite, List: "Corp", Via: "reject"}) {
		t.Fatalf("list block: %+v", b.Action)
	}
}

func TestRouteChoicesWithoutRegions(t *testing.T) {
	// Before any line's country is known: no countries, and Fastest is
	// greyed as on the pages.
	x := routesIn()
	x.Regions = nil
	sub := routesMenu(t, x)
	app, _ := find(sub.Items, "Zed")
	if f, _ := find(app.Items, "Fastest"); !f.Disabled || !f.Checked {
		t.Fatalf("fastest: %+v", f)
	}
	if strings.Contains(Dump(Model{Items: app.Items}), "Always leave from") {
		t.Fatal("countries without regions")
	}
	// Nicknames name the lines.
	x.Status.Nicknames = map[string]string{"hk-01": "Hong Kong 1"}
	mail, _ := find(routesMenu(t, x).Items, "Mail: Hong Kong 1")
	if l, _ := find(mail.Items, "Hong Kong 1"); !l.Checked || l.Action.Via != "node:hk-01" {
		t.Fatalf("nicknamed line: %+v", l)
	}
}

func TestRouteLimits(t *testing.T) {
	x := routesIn()
	x.Sites = nil
	x.Apps = nil
	for i := range maxRoutes + 5 {
		x.Apps = append(x.Apps, api.AppInfo{Name: fmt.Sprintf("App%02d", i), Route: "direct", LastSeen: now})
	}
	sub := routesMenu(t, x)
	more := sub.Items[len(sub.Items)-1]
	if n := len(sub.Items); n != maxRoutes+2 || more.Label != "More (5)…" || more.Action != (Action{Kind: ActOpen, Page: "apps"}) {
		t.Fatalf("cap: %d items, last %+v", n, more)
	}
	// Only sites left over: More opens the Sites page.
	x.Apps = x.Apps[:maxRoutes]
	x.Sites = &api.Sites{Sites: []api.SiteRule{{Domain: "a.example", SiteRoute: api.SiteRoute{Route: "direct"}}}}
	if more := routesMenu(t, x).Items; more[len(more)-1].Action.Page != "sites" {
		t.Fatalf("more: %+v", more[len(more)-1])
	}
	// More lines than a menu shows: the rest are on the page.
	var members []string
	for i := range maxMembers + 3 {
		members = append(members, fmt.Sprintf("n%02d", i))
	}
	x.Status.Groups[1].Members = members
	app, _ := find(routesMenu(t, x).Items, "App00")
	all, _ := find(app.Items, "All 33")
	if all.Action != (Action{Kind: ActOpen, Page: "apps"}) {
		t.Fatalf("all lines: %+v", all)
	}
}

// The menu is rebuilt only when Model.Key changes. Traffic does not
// change it: when an app was last seen within the recent window, or how
// many connections it has open. A new choice or the next read of the apps
// moving an app out of the window does.
func TestRoutesKey(t *testing.T) {
	a := routesIn()
	key := Build(a).Key()
	b := routesIn()
	b.Apps[1].LastSeen = now.Add(-5 * time.Second)
	b.Apps[0].Routes = []api.AppRoutes{{Via: "jp-01", Count: 7}}
	b.Apps[0].LastHost = "api.example"
	if Build(b).Key() != key {
		t.Fatal("traffic changed the key")
	}
	c := routesIn()
	c.Apps[1].Route = "direct"
	if Build(c).Key() == key {
		t.Fatal("a new choice kept the key")
	}
	d := routesIn()
	d.AppsAt = now.Add(RecentApps + 2*time.Minute) // the next read: Zed and ChatGPT are no longer recent
	if Build(d).Key() == key {
		t.Fatal("the recent set moved but the key did not")
	}
}

func TestRoutesLanguages(t *testing.T) {
	for lang, want := range map[i18n.Lang][]string{
		i18n.Zh:   {"应用和网站", "AI 工具: 🇺🇸 US", "跟当前线路", "固定从这里出去", "拦截（不让打开）"},
		i18n.ZhTW: {"應用程式和網站", "AI 工具: 🇺🇸 US", "跟目前線路", "固定從這裡出去", "攔截（不讓開啟）"},
	} {
		x := routesIn()
		x.Lang = lang
		got := Dump(Build(x))
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", lang, w, got)
			}
		}
	}
}

// The menu says the choices the way the Apps and Sites pages do.
func TestRouteWordsMatchThePages(t *testing.T) {
	dicts, err := webdict.Load(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range webdict.Langs {
		tx, d := texts(lang, "Linker"), dicts[lang]
		pairs := map[string]string{
			"apps.follow": tx.follow, "apps.fastest": tx.fastest, "apps.direct": tx.directRoute,
			"sites.r.off": tx.siteOff, "sites.r.allow": tx.allow, "sites.r.rejectLong": tx.block,
			"apps.pickCountry": tx.pickCountry, "apps.pickLine": tx.pickLine,
		}
		for id, name := range tx.categories {
			pairs["sites.cat."+id] = name
		}
		for key, got := range pairs {
			if d[key] != got {
				t.Errorf("%s %s: menu %q, page %q", lang, key, got, d[key])
			}
		}
		for _, c := range []string{"ai", "google", "streaming", "social", "telegram", "github", "microsoft", "apple", "games", "ads", "cn", "ru", "ir"} {
			if tx.categories[c] == "" {
				t.Errorf("%s: no name for %s", lang, c)
			}
		}
	}
}

// The app in front comes first, with its choice even when it follows the
// home page, and is not listed again below.
func TestFrontApp(t *testing.T) {
	x := routesIn()
	x.Apps[2].Path = "/Applications/Safari.app/Contents/MacOS/Safari"
	x.Front = "/Applications/Safari.app"
	sub := routesMenu(t, x)
	if sub.Items[0].Label != "Current App · Safari: Current line" || sub.Items[1].Kind != Separator {
		t.Fatalf("front row:\n%s", Dump(Model{Items: sub.Items}))
	}
	var direct *Item
	for i, it := range sub.Items[0].Items {
		if it.Label == "Direct" {
			direct = &sub.Items[0].Items[i]
		}
	}
	if direct == nil || direct.Action != (Action{Kind: ActRouteApp, App: "Safari", Via: "direct"}) {
		t.Fatalf("Direct: %+v", direct)
	}

	// An app with a choice of its own is not listed twice.
	x.Front = "/Applications/ChatGPT.app/" // no path known: matched by name
	got := labels(routesMenu(t, x).Items)
	if got[0] != "Current App · ChatGPT: 🇯🇵 JP" || slices.Contains(got, "ChatGPT: 🇯🇵 JP") {
		t.Fatalf("rows: %q", got)
	}

	// An app never seen (no connections yet) has no row: there is nothing
	// to route it by.
	x.Front = "/System/Applications/Notes.app"
	if got := labels(routesMenu(t, x).Items); got[0] != "ChatGPT: 🇯🇵 JP" {
		t.Fatalf("rows: %q", got)
	}

	// The front app alone is enough for the submenu.
	y := in(status())
	y.Apps = []api.AppInfo{{Name: "Safari", Route: "follow", Path: "/Applications/Safari.app/Contents/MacOS/Safari"}}
	y.Front = "/Applications/Safari.app"
	if got := labels(routesMenu(t, y).Items); !slices.Equal(got, []string{"Current App · Safari: Current line"}) {
		t.Fatalf("rows: %q", got)
	}
	// Another app in front is another menu; the same one keeps the key.
	k := Build(y).Key()
	if Build(y).Key() != k {
		t.Fatal("key moved")
	}
	y.Front = ""
	if Build(y).Key() == k {
		t.Fatal("the front app left but the key did not change")
	}

	y.Front = "/Applications/Safari.app"
	for lang, want := range map[i18n.Lang]string{i18n.Zh: "当前应用 · Safari: 跟当前线路", i18n.ZhTW: "目前的應用程式 · Safari: 跟目前線路"} {
		y.Lang = lang
		if !strings.Contains(Dump(Build(y)), want) {
			t.Errorf("%s: no %q in\n%s", lang, want, Dump(Build(y)))
		}
	}
}

// The person's own policy groups are choices of their own, before the
// countries; a row on a group reads and checks it by name (#311).
func TestRoutesPolicyGroups(t *testing.T) {
	x := routesIn()
	x.Status.RouteGroups = []string{"Japan", "Backup"}
	x.Apps = append(x.Apps, api.AppInfo{Name: "Slack", Route: "group:Backup", LastSeen: now})
	sub := routesMenu(t, x)
	var row Item
	for _, it := range sub.Items {
		if it.Label == "Slack: Backup" {
			row = it
		}
	}
	if row.Label == "" {
		t.Fatalf("no Slack row: %q", labels(sub.Items))
	}
	got := labels(row.Items)
	at := slices.Index(got, "Through a policy group")
	if at < 0 || !slices.Equal(got[at+1:at+3], []string{"Japan", "Backup"}) || slices.Index(got, "Always leave from") < at {
		t.Fatalf("choices %q", got)
	}
	for _, it := range row.Items {
		if it.Kind == Radio && it.Checked != (it.Label == "Backup") {
			t.Fatalf("%q checked=%v", it.Label, it.Checked)
		}
		if it.Label == "Japan" && it.Action.Via != "group:Japan" {
			t.Fatalf("Japan sends %q", it.Action.Via)
		}
	}
}

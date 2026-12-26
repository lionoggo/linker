// Package traymenu decides what the menu-bar (tray) menu shows: the mode,
// the system proxy and enhanced mode switches, the main policy groups with
// their members' latency, the line each app and kind of site uses, the
// speed, and a command to copy. It knows
// nothing of the GUI toolkit: cmd/linker-app renders the Model and sends
// each Action to the daemon's Service, so the logic is tested here.
package traymenu

import (
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/node"
)

// Kinds of menu items.
const (
	Label     = "label" // text only (disabled)
	Button    = "button"
	Check     = "check"
	Radio     = "radio"
	Separator = "separator"
	Submenu   = "submenu"
)

// Actions an item asks for; cmd/linker-app maps each to a Service call.
const (
	ActToggleCore  = "toggle-core"  // Start (with the system proxy) or Stop
	ActSystemProxy = "system-proxy" // SetSystemProxy(On)
	ActTUN         = "tun"          // SetTUN(On)
	ActElevate     = "elevate"      // restart the Windows app as administrator (enhanced mode)
	ActHelper      = "helper"       // InstallHelper (update an outdated Linker Helper)
	ActMode        = "mode"         // SetMode(Mode)
	ActSelect      = "select"       // Select(Group, Member)
	ActLinesFrom   = "lines-from"   // SetLinesFrom(Source)
	ActTest        = "test"         // Test(Group)
	ActRouteApp    = "route-app"    // RouteApp(App, Via), as the Apps page does
	ActRouteSite   = "route-site"   // RouteSite(Category | Domain+Exact | List, Via), as the Sites page does
	ActCopy        = "copy"         // put Text on the clipboard
	ActOpen        = "open"         // show the window, at Page if set
	ActQuit        = "quit"
)

// Action is what clicking an item does.
type Action struct {
	Kind   string `json:"kind,omitempty"`
	On     bool   `json:"on,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Group  string `json:"group,omitempty"`
	Member string `json:"member,omitempty"`
	Text   string `json:"text,omitempty"`
	Page   string `json:"page,omitempty"`
	Source string `json:"source,omitempty"` // ActLinesFrom: "", "profile" or "subscription:<name>"
	// ActRouteApp and ActRouteSite: what is routed, and Via, the choice in
	// api.AppRoute / api.SiteRouteRequest terms (follow, off, proxy, auto,
	// a country code, node:<name>, direct, reject).
	App      string `json:"app,omitempty"`
	Category string `json:"category,omitempty"`
	Domain   string `json:"domain,omitempty"`
	Exact    bool   `json:"exact,omitempty"`
	List     string `json:"list,omitempty"`
	Via      string `json:"via,omitempty"`
}

// Item is one menu entry.
type Item struct {
	ID       string `json:"id,omitempty"` // stable name for items updated in place ("speed")
	Kind     string `json:"kind"`
	Label    string `json:"label,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Tooltip  string `json:"tooltip,omitempty"` // on hover, where the system shows one
	Action   Action `json:"action,omitzero"`
	Items    []Item `json:"items,omitempty"` // a submenu's
}

// Model is the whole menu, plus what the icon shows.
type Model struct {
	Title   string // next to the macOS menu-bar icon ("" for none)
	Tooltip string // on hover (Windows has no title)
	Items   []Item
}

// SpeedID is the item that changes every second; it is updated in place.
const SpeedID = "speed"

// Key identifies the menu apart from the speed: the menu is rebuilt only
// when it changes, so it does not flicker every second.
func (m Model) Key() string {
	items := slices.Clone(m.Items)
	for i := range items {
		if items[i].ID == SpeedID {
			items[i].Label = ""
		}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

// Shape identifies the menu apart from the labels of its items (a
// submenu's own label counts, as do kinds, checks, actions and order).
// When only labels changed (a latency, the speed) the drawn menu can be
// relabelled in place instead of rebuilt: rebuilding a large menu (many
// lines and groups) costs the UI thread far more.
func (m Model) Shape() string {
	b, _ := json.Marshal(shapeOf(m.Items))
	return string(b)
}

func shapeOf(items []Item) []Item {
	out := slices.Clone(items)
	for i := range out {
		if out[i].Kind == Submenu {
			out[i].Items = shapeOf(out[i].Items)
		} else {
			out[i].Label = ""
		}
	}
	return out
}

// Labels lists the labels of the items Shape leaves out, in the order a
// depth-first walk draws them (submenus, separators and their labels are
// skipped): the order to relabel drawn items in.
func (m Model) Labels() []string {
	var out []string
	var walk func([]Item)
	walk = func(items []Item) {
		for _, it := range items {
			switch it.Kind {
			case Separator:
			case Submenu:
				walk(it.Items)
			default:
				out = append(out, it.Label)
			}
		}
	}
	walk(m.Items)
	return out
}

// Find returns the item with id, if any.
func (m Model) Find(id string) (Item, bool) {
	for _, it := range m.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// Input is everything the menu shows.
type Input struct {
	Status    api.Status
	Traffic   api.Traffic
	Delays    map[string]api.NodeDelay
	ShowSpeed bool   // speed next to the menu-bar icon
	GOOS      string // runtime.GOOS
	Lang      i18n.Lang
	Name      string // the app's name (Linker, Linker Preview)
	// Apps, Sites and Regions feed "Apps & sites": the apps seen (GET
	// /v1/apps), how sites are routed (GET /v1/sites), and where each line
	// exits (its country). The app reads them every few seconds, not every
	// second; AppsAt is when, and an app seen within RecentApps of it counts
	// as recent, so that boundary moves only when they are read again.
	Apps    []api.AppInfo
	Sites   *api.Sites
	Regions map[string]api.Region
	AppsAt  time.Time
	// Front is the app in front (macOS: its bundle path, such as
	// /Applications/Zed.app), empty where unknown. When it is in Apps, it
	// comes first in "Apps & sites" whatever its choice.
	Front string
}

// Limits keep the menu within a screen; the window shows the rest.
const (
	maxGroups  = 20 // policy groups listed
	maxMembers = 30 // per group
	maxRoutes  = 10 // rows in "Apps & sites"
)

// Arrow joins a row's name and what it is set to ("Telegram → Proxy"): a
// native menu item's title is plain text, so the value cannot sit
// right-aligned in grey as in Surge.
const Arrow = " → "

// RecentApps is how long after it was last seen an app comes first in
// "Apps & sites".
const RecentApps = 10 * time.Minute

// Build makes the menu for in: the state and speed, the outbound mode, the
// two switches, every policy group with what it uses, the line of each app
// and kind of site that has its own, then the less frequent commands, and
// turning Linker off next to Quit.
func Build(in Input) Model {
	t := texts(in.Lang, in.Name)
	st := in.Status
	var m Model
	add := func(it ...Item) { m.Items = append(m.Items, it...) }
	sep := Item{Kind: Separator}

	if st.HelperStale {
		// First: until it is updated, this version's core changes are not
		// active (the core runs in the old Helper).
		add(Item{Kind: Button, Label: t.helperStale, Action: Action{Kind: ActHelper}}, sep)
	}

	if st.Running {
		add(Item{Kind: Label, Label: t.on + st.Listen, Disabled: true})
		add(Item{ID: SpeedID, Kind: Label, Label: Speed(in.Traffic), Disabled: true})
	} else {
		add(Item{Kind: Label, Label: t.off, Disabled: true})
		add(Item{Kind: Button, Label: t.turnOn, Action: Action{Kind: ActToggleCore, On: true}})
	}

	add(sep, modeItem(st, t))
	sysOn := st.SystemProxy != nil && st.SystemProxy.Enabled
	add(Item{Kind: Check, Label: t.sysProxy, Checked: sysOn, Action: Action{Kind: ActSystemProxy, On: !sysOn}})
	add(tunItem(st, t))
	if st.TUNNeedsAdmin {
		add(Item{Kind: Button, Label: t.restartAdmin, Action: Action{Kind: ActElevate}})
	}

	if groups := menuGroups(st); len(groups) > 0 {
		add(sep, Item{Kind: Label, Label: t.groups, Disabled: true})
		shown := groups[:min(len(groups), maxGroups)]
		byName := make(map[string]core.GroupState, len(st.Groups))
		for _, g := range st.Groups {
			byName[g.Name] = g
		}
		for i, g := range shown {
			add(groupItem(g, i == 0 && g.Type == "select", st.Running, byName, in.Delays, t))
		}
		if len(groups) > len(shown) {
			add(Item{Kind: Button, Label: fmt.Sprintf(t.moreGroups, len(groups)-len(shown)), Action: Action{Kind: ActOpen, Page: "policies"}})
		}
	}

	if it, ok := routesItem(in, t); ok {
		add(sep, it)
	}

	add(sep)
	if it, ok := linesFromItem(st, t); ok {
		add(it)
	}
	add(Item{Kind: Button, Label: t.copyProxy, Disabled: st.Listen == "", Action: Action{Kind: ActCopy, Text: ProxyCommand(st.Listen, in.GOOS)}})
	add(sep)
	add(Item{Kind: Button, Label: t.open, Action: Action{Kind: ActOpen}})
	if st.Running {
		// Only macOS shows a menu item's tooltip: elsewhere the
		// consequence stays in the title.
		off := Item{Kind: Button, Label: t.turnOff, Tooltip: t.turnOffTip, Action: Action{Kind: ActToggleCore}}
		if in.GOOS != "darwin" {
			off.Label, off.Tooltip = t.turnOff+t.turnOffNote, ""
		}
		add(off)
	}
	add(Item{Kind: Button, Label: t.quit, Action: Action{Kind: ActQuit}})

	if st.Running {
		if in.ShowSpeed {
			m.Title = barTitle(in.Traffic)
		}
		m.Tooltip = in.Name + " · " + Speed(in.Traffic)
	} else {
		m.Tooltip = t.off
	}
	return m
}

// modeItem is the outbound mode as one row naming the mode in use, with
// Rule, Global and Direct in its submenu (Surge's Outbound Mode). A mode a
// network policy set says so.
func modeItem(st api.Status, t text) Item {
	sub := Item{Kind: Submenu}
	current := ""
	for _, md := range []struct{ id, label string }{{"rule", t.rule}, {"global", t.global}, {"direct", t.direct}} {
		label := md.label
		if md.id == st.Mode {
			if st.NetworkPolicy != "" {
				label += fmt.Sprintf(t.byPolicy, st.NetworkPolicy)
			}
			current = label
		}
		sub.Items = append(sub.Items, Item{Kind: Radio, Label: label, Checked: md.id == st.Mode, Action: Action{Kind: ActMode, Mode: md.id}})
	}
	sub.Label = t.mode
	if current != "" {
		sub.Label += Arrow + current
	}
	return sub
}

// linesFromItem is the current subscription: which source the main group
// takes lines from. Shown when there are subscriptions to choose from.
func linesFromItem(st api.Status, t text) (Item, bool) {
	subs := 0
	for _, src := range st.Sources {
		if src.Name != "" {
			subs++
		}
	}
	if subs == 0 || (subs == 1 && len(st.Sources) == 1) {
		return Item{}, false
	}
	label := func(src api.LineSource) string {
		if src.Name == "" {
			return t.manual
		}
		return src.Name
	}
	// Some sources turned off on the Lines page (not one chosen here):
	// "All" is not what is in use, and choosing it turns them all back on.
	var in, out int
	for _, src := range st.Sources {
		if src.Enabled {
			in++
		} else {
			out++
		}
	}
	some := st.LinesFrom == "" && in > 0 && out > 0
	current := t.allLines
	if some {
		current = t.someLines
	}
	sub := Item{Kind: Submenu}
	sub.Items = append(sub.Items, Item{Kind: Radio, Label: t.allLines, Checked: st.LinesFrom == "" && !some, Action: Action{Kind: ActLinesFrom}})
	for _, src := range st.Sources {
		on := st.LinesFrom == src.ID
		if on {
			current = label(src)
		}
		sub.Items = append(sub.Items, Item{Kind: Radio, Label: fmt.Sprintf("%s (%d)", label(src), src.Lines), Checked: on, Action: Action{Kind: ActLinesFrom, Source: src.ID}})
	}
	sub.Label = t.linesFrom + Arrow + current
	return sub, true
}

// routesItem is "Apps & sites": the apps, kinds of sites, sites and rule
// lists that have a line of their own, each a submenu of the choices the
// Apps and Sites pages offer. Shown when there is at least one.
//
// The rows keep a fixed order (recent apps, then other apps, then kinds
// of sites, then sites and lists, each by name), not live recency, so the
// menu is not rebuilt while it is open just because an app sent traffic.
func routesItem(in Input, t text) (Item, bool) {
	ch := routeChoicesOf(in)
	var recent, apps, kinds, sites []routeRow
	// Sites and lists can be thousands (one per site rule): keep only the
	// first maxRoutes by name, and count them all (#206).
	nSites := 0
	addSite := func(r routeRow) {
		nSites++
		sites = keepFirst(sites, r, maxRoutes)
	}
	front := frontApp(in)
	for _, a := range in.Apps {
		if a.Route == "" || a.Route == "follow" || front != nil && a.Name == front.Name {
			continue
		}
		r := routeRow{label: a.Name, route: a.Route, kind: "app", act: Action{Kind: ActRouteApp, App: a.Name}, page: "apps"}
		if !in.AppsAt.IsZero() && !a.LastSeen.IsZero() && in.AppsAt.Sub(a.LastSeen) <= RecentApps {
			recent = append(recent, r)
		} else {
			apps = append(apps, r)
		}
	}
	if in.Sites != nil {
		// Kinds of sites keep the Sites page's order.
		for _, c := range in.Sites.Categories {
			if c.Route == "" || c.Route == "off" {
				continue
			}
			kind := "category"
			if c.ID == "ads" {
				kind = "ads"
			}
			kinds = append(kinds, routeRow{label: t.category(c.ID), route: c.Route, kind: kind, act: Action{Kind: ActRouteSite, Category: c.ID}, page: "sites"})
		}
		for _, d := range in.Sites.Sites {
			addSite(routeRow{label: d.Domain, route: d.Route, kind: "site", act: Action{Kind: ActRouteSite, Domain: d.Domain, Exact: d.Exact}, page: "sites"})
		}
		for _, l := range in.Sites.Lists {
			if l.Route == "" || l.Route == "off" {
				continue
			}
			addSite(routeRow{label: l.Name, route: l.Route, kind: "list", act: Action{Kind: ActRouteSite, List: l.Name}, page: "sites"})
		}
	}
	byName(recent)
	byName(apps)
	all := slices.Concat(recent, apps, kinds, sites) // sites: already the first by name
	total := len(all) - len(sites) + nSites
	if len(all) == 0 && front == nil {
		return Item{}, false
	}
	sub := Item{Kind: Submenu, Label: t.routes}
	if front != nil {
		route := front.Route
		if route == "" {
			route = "follow"
		}
		r := routeRow{label: fmt.Sprintf(t.frontApp, front.Name), route: route, kind: "app", act: Action{Kind: ActRouteApp, App: front.Name}, page: "apps"}
		sub.Items = append(sub.Items, Item{Kind: Submenu, Label: r.label + ": " + ch.label(r.route, t), Items: choiceItems(r, ch, t)})
		if len(all) > 0 {
			sub.Items = append(sub.Items, Item{Kind: Separator})
		}
	}
	shown := all[:min(len(all), maxRoutes)]
	for _, r := range shown {
		sub.Items = append(sub.Items, Item{Kind: Submenu, Label: r.label + ": " + ch.label(r.route, t), Items: choiceItems(r, ch, t)})
	}
	if rest := all[len(shown):]; total > len(shown) {
		page := "apps"
		if !slices.ContainsFunc(rest, func(r routeRow) bool { return r.kind == "app" }) {
			page = "sites"
		}
		sub.Items = append(sub.Items, Item{Kind: Separator}, Item{Kind: Button, Label: fmt.Sprintf(t.moreRoutes, total-len(shown)), Action: Action{Kind: ActOpen, Page: page}})
	}
	return sub, true
}

// frontApp is the app in front among those seen, or nil: the one whose
// program is inside the front bundle, else the one named after it.
func frontApp(in Input) *api.AppInfo {
	f := strings.TrimSuffix(in.Front, "/")
	if f == "" {
		return nil
	}
	for i, a := range in.Apps {
		if a.Path == f || strings.HasPrefix(a.Path, f+"/") {
			return &in.Apps[i]
		}
	}
	name := f[strings.LastIndex(f, "/")+1:]
	name = strings.TrimSuffix(name, ".app")
	for i, a := range in.Apps {
		if strings.EqualFold(a.Name, name) {
			return &in.Apps[i]
		}
	}
	return nil
}

// routeRow is one row of "Apps & sites".
type routeRow struct {
	label string
	key   string // label in lower case, for byName
	route string // the current choice
	kind  string // app, category, ads, site, list
	act   Action // what a choice sends, without Via
	page  string // the page with the rest
}

// keepFirst adds r to rs, which holds at most k rows sorted as byName
// sorts them, and keeps the first k: the same rows, in the same order, as
// sorting them all and taking k.
func keepFirst(rs []routeRow, r routeRow, k int) []routeRow {
	r.key = strings.ToLower(r.label)
	i := sort.Search(len(rs), func(i int) bool { return rs[i].key > r.key }) // after equal keys: stable
	if i >= k {
		return rs
	}
	if len(rs) == k {
		rs = rs[:k-1]
	}
	return slices.Insert(rs, i, r)
}

// byName sorts rows by label, ignoring case. Each label is lowered once:
// with thousands of site rules, lowering both sides of every comparison
// made each tray refresh slow (#206).
func byName(rs []routeRow) {
	for i := range rs {
		rs[i].key = strings.ToLower(rs[i].label)
	}
	slices.SortStableFunc(rs, func(a, b routeRow) int { return strings.Compare(a.key, b.key) })
}

// routeChoices are the countries and lines a route can name, as the pages
// offer them: the main group's lines, and the countries they exit in.
type routeChoices struct {
	groups    []string // the person's own policy groups (Status.RouteGroups)
	countries []country
	lines     []string
	nick      map[string]string
	delays    map[string]api.NodeDelay
}

type country struct {
	code  string
	lines int
}

func routeChoicesOf(in Input) routeChoices {
	ch := routeChoices{groups: in.Status.RouteGroups, nick: in.Status.Nicknames, delays: in.Delays}
	// menuGroups puts the main group first when there is one.
	groups := menuGroups(in.Status)
	if len(groups) == 0 || groups[0].Type != "select" {
		return ch
	}
	n := map[string]int{}
	for _, m := range groups[0].Members {
		if m == "DIRECT" || m == "REJECT" || slices.ContainsFunc(in.Status.Groups, func(g core.GroupState) bool { return g.Name == m }) {
			continue
		}
		ch.lines = append(ch.lines, m)
		if c := strings.ToUpper(in.Regions[m].Country); c != "" {
			n[c]++
		}
	}
	for c, k := range n {
		ch.countries = append(ch.countries, country{c, k})
	}
	// Most lines first, as on the pages; then by code, so the order is fixed.
	sort.Slice(ch.countries, func(i, j int) bool {
		a, b := ch.countries[i], ch.countries[j]
		if a.lines != b.lines {
			return a.lines > b.lines
		}
		return a.code < b.code
	})
	return ch
}

// label is how a route reads: "Fastest", "🇺🇸 US", a line's nickname.
func (ch routeChoices) label(route string, t text) string {
	switch route {
	case "follow", "proxy":
		return t.follow
	case "off":
		return t.siteOff
	case "auto":
		return t.fastest
	case "direct":
		return t.directRoute
	case "reject":
		return t.block
	case "custom":
		return t.custom
	}
	if n, ok := strings.CutPrefix(route, "node:"); ok {
		return ch.lineLabel(n)
	}
	if g, ok := strings.CutPrefix(route, "group:"); ok {
		return g
	}
	if len(route) == 2 {
		return countryLabel(route)
	}
	return route
}

func (ch routeChoices) lineLabel(n string) string {
	if nick := ch.nick[n]; nick != "" {
		return nick
	}
	return n
}

func countryLabel(code string) string {
	if f := node.Flag(code); f != "" {
		return f + " " + code
	}
	return code
}

// choiceItems are one row's choices: radio items (the current one
// checked) that send the values the page sends.
func choiceItems(r routeRow, ch routeChoices, t text) []Item {
	var out []Item
	pick := func(label, via string, disabled bool) {
		a := r.act
		a.Via = via
		on := r.route == via || (via == "follow" || via == "proxy") && (r.route == "follow" || r.route == "proxy")
		out = append(out, Item{Kind: Radio, Label: label, Checked: on, Disabled: disabled, Action: a})
	}
	sep := func() {
		if len(out) > 0 && out[len(out)-1].Kind != Separator {
			out = append(out, Item{Kind: Separator})
		}
	}
	if r.kind == "ads" { // as on the Sites page: allow or block
		pick(t.allow, "off", false)
		pick(t.block, "reject", false)
		return out
	}
	if r.kind == "category" || r.kind == "list" {
		pick(t.siteOff, "off", false)
	}
	follow := "proxy"
	if r.kind == "app" {
		follow = "follow"
	}
	pick(t.follow, follow, false)
	pick(t.fastest, "auto", len(ch.countries) == 0)
	if len(ch.groups) > 0 {
		// The person's own groups first, as on the pages (#311).
		sep()
		out = append(out, Item{Kind: Label, Label: t.pickGroup, Disabled: true})
		for _, g := range ch.groups {
			pick(g, "group:"+g, false)
		}
	}
	if len(ch.countries) > 0 {
		sep()
		out = append(out, Item{Kind: Label, Label: t.pickCountry, Disabled: true})
		for _, c := range ch.countries {
			pick(fmt.Sprintf("%s (%d)", countryLabel(c.code), c.lines), c.code, false)
		}
	}
	if len(ch.lines) > 0 {
		sep()
		out = append(out, Item{Kind: Label, Label: t.pickLine, Disabled: true})
		lines := ch.lines[:min(len(ch.lines), maxMembers)]
		for _, l := range lines {
			label := ch.lineLabel(l)
			if d, ok := ch.delays[l]; ok && d.Error == "" && d.MS > 0 {
				label += fmt.Sprintf("  ·  %d ms", d.MS)
			}
			pick(label, "node:"+l, false)
		}
		if len(ch.lines) > len(lines) {
			out = append(out, Item{Kind: Button, Label: fmt.Sprintf(t.allMembers, len(ch.lines)), Action: Action{Kind: ActOpen, Page: r.page}})
		}
	}
	sep()
	pick(t.directRoute, "direct", false)
	if r.kind != "app" {
		pick(t.block, "reject", false)
	}
	return out
}

// tunItem is the enhanced-mode switch: unavailable (greyed, with the
// reason) where the system has no Linker Helper; otherwise a switch that
// says when turning it on will ask for the administrator password.
func tunItem(st api.Status, t text) Item {
	it := Item{Kind: Check, Label: t.tun, Checked: st.TUN, Action: Action{Kind: ActTUN, On: !st.TUN}}
	if st.TUNNeedsAdmin || (st.AdminSupported && !st.Admin) {
		// Windows: enhanced mode needs an elevated app; turning it on asks
		// for UAC (or offers the already-saved mode a restart).
		it.Label += t.tunNeedsAdmin
		return it
	}
	switch st.Helper {
	case "":
		it.Label += t.tunUnavailable
		it.Disabled = true
	case "missing":
		if !st.TUN {
			it.Label += t.tunInstall
		}
	case "outdated":
		if !st.TUN {
			it.Label += t.tunUpgrade
		}
	}
	return it
}

// menuGroups are the policy groups the menu lists: every group, the main
// group first (the first select group, as on the home page), the others in
// the profile's order, without the per-app groups (App: <name>), which
// the Requests and Rules pages manage.
func menuGroups(st api.Status) []core.GroupState {
	var out []core.GroupState
	main := -1
	for _, g := range st.Groups {
		if strings.HasPrefix(g.Name, "App: ") {
			continue
		}
		if main < 0 && g.Type == "select" {
			main = len(out)
		}
		out = append(out, g)
	}
	if main > 0 {
		g := out[main]
		copy(out[1:main+1], out[:main])
		out[0] = g
	}
	return out
}

// groupItem is a group's row, naming the member it uses. A select group's
// submenu picks a member; an automatic group (url-test, fallback,
// load-balance, smart) only shows its members, the one in use checked,
// since Linker picks for it.
func groupItem(g core.GroupState, main, running bool, groups map[string]core.GroupState, delays map[string]api.NodeDelay, t text) Item {
	pick := g.Type == "select"
	current := current(g)
	label := g.Name
	if current != "" {
		label += Arrow + current
	}
	sub := Item{Kind: Submenu, Label: label}
	if !pick {
		sub.Items = append(sub.Items, Item{Kind: Label, Label: autoNote(g.Type, t), Disabled: true}, Item{Kind: Separator})
	}
	members := g.Members
	if len(members) > maxMembers {
		members = members[:maxMembers]
	}
	for _, m := range members {
		ml := m + memberNote(m, groups, delays, t)
		if pick {
			sub.Items = append(sub.Items, Item{Kind: Radio, Label: ml, Checked: m == g.Selected, Action: Action{Kind: ActSelect, Group: g.Name, Member: m}})
		} else {
			sub.Items = append(sub.Items, Item{Kind: Radio, Label: ml, Checked: current != "" && m == current, Disabled: true})
		}
	}
	if len(g.Members) > len(members) {
		page := "policies"
		if main {
			page = "locations"
		}
		sub.Items = append(sub.Items, Item{Kind: Button, Label: fmt.Sprintf(t.allMembers, len(g.Members)), Action: Action{Kind: ActOpen, Page: page}})
	}
	sub.Items = append(sub.Items, Item{Kind: Separator},
		Item{Kind: Button, Label: t.test, Disabled: !running, Action: Action{Kind: ActTest, Group: g.Name}})
	return sub
}

// current is the member a group uses (its direct member, not the line at
// the end of nested groups), or "" for a load-balance group: it spreads
// connections, and the member of the latest one changes all the time,
// which would rebuild the menu every second.
func current(g core.GroupState) string {
	switch {
	case g.Type == "load-balance":
		return ""
	case g.Selected != "":
		return g.Selected
	}
	return g.Now
}

// autoNote says how an automatic group picks its member.
func autoNote(kind string, t text) string {
	switch kind {
	case "url-test":
		return t.autoFastest
	case "fallback":
		return t.autoFallback
	case "load-balance":
		return t.autoBalance
	case "smart":
		return t.autoSmart
	}
	return t.autoOther
}

// memberNote is what follows a member's name: where a group member
// currently goes (not for a load-balance group, see current), and the last
// latency measured.
func memberNote(m string, groups map[string]core.GroupState, delays map[string]api.NodeDelay, t text) string {
	note := ""
	if g, ok := groups[m]; ok && g.Type != "load-balance" {
		if now := g.Now; now != "" && now != m {
			note += Arrow + now
		} else if g.Selected != "" {
			note += Arrow + g.Selected
		}
	}
	if d, ok := delays[m]; ok {
		switch {
		case d.Error != "":
			note += "  ·  " + t.timeout
		case d.MS > 0:
			note += fmt.Sprintf("  ·  %d ms", d.MS)
		}
	}
	return note
}

// ProxyCommand is a shell command that sends a terminal's programs through
// Linker's proxy at listen: export for macOS and Linux shells, PowerShell
// on Windows. A listen address for every interface (allow LAN) is reached
// on loopback.
func ProxyCommand(listen, goos string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return ""
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, port)
	httpURL, socksURL := "http://"+addr, "socks5://"+addr
	if goos == "windows" {
		return fmt.Sprintf(`$env:HTTPS_PROXY="%s"; $env:HTTP_PROXY="%s"; $env:ALL_PROXY="%s"`, httpURL, httpURL, socksURL)
	}
	return fmt.Sprintf("export https_proxy=%s http_proxy=%s all_proxy=%s", httpURL, httpURL, socksURL)
}

// Speed is "↓ 1.2 MB/s  ↑ 80 KB/s".
func Speed(tr api.Traffic) string {
	return "↓ " + rate(tr.DownBPS) + "  ↑ " + rate(tr.UpBPS)
}

func rate(bps int64) string {
	switch {
	case bps >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", float64(bps)/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%d KB/s", bps>>10)
	}
	return fmt.Sprintf("%d B/s", bps)
}

// barTitle is the speed next to the menu-bar icon, always the same number of
// characters: drawn in a fixed-width font (cmd/linker-app steadyTitle), it
// keeps its width, so the icon does not move as the numbers change.
func barTitle(t api.Traffic) string {
	return fmt.Sprintf("↓%*s ↑%*s", compactWidth, Compact(t.DownBPS), compactWidth, Compact(t.UpBPS))
}

// compactWidth is the most characters Compact writes.
const compactWidth = 4

// Compact formats bytes/s for the menu-bar title in at most compactWidth
// characters: 0, 980, 12K, 1.2M, 15M. It rounds down, and goes to the next
// unit at 1000, so 1023K does not take a fifth character.
func Compact(bps int64) string {
	if bps < 1000 {
		return fmt.Sprintf("%d", max(bps, 0))
	}
	units := "KMGT"
	unit := int64(1 << 10)
	for i := range units {
		switch {
		case i > 0 && bps < 10*unit:
			tenths := bps * 10 / unit
			return fmt.Sprintf("%d.%d%c", tenths/10, tenths%10, units[i])
		case bps < 1000*unit:
			return fmt.Sprintf("%d%c", max(bps/unit, 1), units[i])
		}
		unit <<= 10
	}
	return "999T"
}

// text holds the menu strings in one language.
type text struct {
	on, off, turnOn, turnOff, turnOffNote, turnOffTip, sysProxy, tun string
	tunUnavailable, tunInstall, tunUpgrade                           string
	tunNeedsAdmin, restartAdmin                                      string
	mode, rule, global, direct, byPolicy                             string
	groups, moreGroups, allMembers, test, timeout                    string
	autoFastest, autoFallback, autoBalance, autoSmart, autoOther     string
	copyProxy, open, quit, helperStale                               string
	linesFrom, allLines, someLines, manual                           string
	// Apps & sites
	routes, moreRoutes, follow, fastest, directRoute, siteOff, allow, block, custom string
	pickGroup, pickCountry, pickLine, frontApp                                      string
	categories                                                                      map[string]string
}

// category is a kind of site's name (api.SiteCategory.ID), as the Sites
// page says it.
func (t text) category(id string) string {
	if n := t.categories[id]; n != "" {
		return n
	}
	return id
}

// Words is the menu's wording for the commands other menus offer too (the
// Windows jump list), so the same command reads the same everywhere.
type Words struct {
	Rule, Global, Direct string // the modes' names
	Open, Quit           string // "Open Linker", "Quit Linker"
}

// WordsFor returns Words in lang, for the app called name.
func WordsFor(lang i18n.Lang, name string) Words {
	t := texts(lang, name)
	return Words{Rule: t.rule, Global: t.global, Direct: t.direct, Open: t.open, Quit: t.quit}
}

func texts(lang i18n.Lang, name string) text {
	if lang == i18n.ZhTW {
		return text{
			on: name + " 已連線 · ", off: name + " 已關閉", turnOn: "開啟 " + name, turnOff: "完全關閉 " + name, turnOffNote: "（使用它連接埠的程式會斷網）", turnOffTip: "使用它連接埠的程式會斷網，直到重新開啟。",
			sysProxy: "設為系統代理", tun: "增強模式", tunUnavailable: "（這台電腦不支援）", tunInstall: "（第一次開啟需要輸入管理員密碼）", tunUpgrade: "（開啟時會先更新 Linker Helper）",
			tunNeedsAdmin: "（需要管理員權限）", restartAdmin: "以管理員身分重新啟動…",
			mode: "出站模式", rule: "規則", global: "全域", direct: "直連", byPolicy: "（網路策略「%s」）",
			groups: "策略群組", moreGroups: "更多策略群組（%d 個）…", allMembers: "全部 %d 個…", test: "測速", timeout: "逾時",
			autoFastest: "自動選最快的", autoFallback: "依序使用第一個可用的", autoBalance: "連線分攤到各成員", autoSmart: "依網站自動挑最合適的", autoOther: "自動選擇",
			copyProxy: "複製終端機代理指令", open: "開啟 " + name, quit: "結束 " + name,
			helperStale: "⚠ 更新 Linker Helper（這一版需要；更新後自動重新連線）…",
			linesFrom:   "訂閱", allLines: "全部", someLines: "部分", manual: "手動新增",
			routes: "應用程式和網站", moreRoutes: "更多（%d 個）…", follow: "跟目前線路", fastest: "自動最快", directRoute: "直連",
			siteOff: "預設", allow: "不攔截", block: "攔截（不讓開啟）", custom: "自訂",
			pickGroup: "走這個策略群組", pickCountry: "固定從這裡出去", pickLine: "或者固定用這一條線路", frontApp: "目前的應用程式 · %s",
			categories: map[string]string{"ai": "AI 工具", "google": "Google", "streaming": "海外影音", "social": "海外社群", "telegram": "Telegram",
				"github": "GitHub", "microsoft": "微軟", "apple": "蘋果服務", "games": "Steam", "ads": "廣告和追蹤", "cn": "中國大陸網站", "ru": "俄羅斯網站", "ir": "伊朗網站"},
		}
	}
	if lang == i18n.Zh {
		return text{
			on: name + " 已连接 · ", off: name + " 已关闭", turnOn: "开启 " + name, turnOff: "彻底关闭 " + name, turnOffNote: "（用它端口的程序会断网）", turnOffTip: "用它端口的程序会断网，直到重新开启。",
			sysProxy: "设为系统代理", tun: "增强模式", tunUnavailable: "（这台电脑不支持）", tunInstall: "（首次开启需要输入管理员密码）", tunUpgrade: "（开启时会先升级 Linker Helper）",
			tunNeedsAdmin: "（需要管理员权限）", restartAdmin: "以管理员身份重新启动…",
			mode: "出站模式", rule: "规则", global: "全局", direct: "直连", byPolicy: "（网络策略「%s」）",
			groups: "策略组", moreGroups: "更多策略组（%d 个）…", allMembers: "全部 %d 个…", test: "测速", timeout: "超时",
			autoFastest: "自动选最快的", autoFallback: "按顺序用第一个可用的", autoBalance: "连接分摊到各成员", autoSmart: "按网站自动挑最合适的", autoOther: "自动选择",
			copyProxy: "复制终端代理命令", open: "打开 " + name, quit: "退出 " + name,
			helperStale: "⚠ 更新 Linker Helper（这一版需要；更新后自动重新连接）…",
			linesFrom:   "订阅", allLines: "全部", someLines: "部分", manual: "手动添加",
			routes: "应用和网站", moreRoutes: "更多（%d 个）…", follow: "跟当前线路", fastest: "自动最快", directRoute: "直连",
			siteOff: "默认", allow: "不拦截", block: "拦截（不让打开）", custom: "自定义",
			pickGroup: "走这个策略组", pickCountry: "固定从这里出去", pickLine: "或者固定用这一条线路", frontApp: "当前应用 · %s",
			categories: map[string]string{"ai": "AI 工具", "google": "Google", "streaming": "海外影音", "social": "海外社交", "telegram": "Telegram",
				"github": "GitHub", "microsoft": "微软", "apple": "苹果服务", "games": "Steam", "ads": "广告和跟踪", "cn": "国内网站", "ru": "俄罗斯网站", "ir": "伊朗网站"},
		}
	}
	return text{
		on: name + " is on · ", off: name + " is off", turnOn: "Turn On " + name, turnOff: "Turn Off " + name, turnOffNote: " (apps using its port lose the network)", turnOffTip: "Apps using its port lose the network until it is on again.",
		sysProxy: "Set as System Proxy", tun: "Enhanced Mode", tunUnavailable: " (not available on this computer)", tunInstall: " (asks for the administrator password the first time)", tunUpgrade: " (upgrades the Linker Helper first)",
		tunNeedsAdmin: " (needs administrator rights)", restartAdmin: "Restart as Administrator…",
		mode: "Outbound Mode", rule: "Rule", global: "Global", direct: "Direct", byPolicy: " (network policy “%s”)",
		groups: "Policy Groups", moreGroups: "More Policy Groups (%d)…", allMembers: "All %d…", test: "Test Latency", timeout: "timeout",
		autoFastest: "Picks the fastest automatically", autoFallback: "Uses the first that works, in order", autoBalance: "Spreads connections over the members", autoSmart: "Picks the best for each site automatically", autoOther: "Picked automatically",
		copyProxy: "Copy Terminal Proxy Command", open: "Open " + name, quit: "Quit " + name,
		helperStale: "⚠ Update Linker Helper (this version needs it; reconnects by itself)…",
		linesFrom:   "Subscription", allLines: "All", someLines: "Some", manual: "Added by hand",
		routes: "Apps & Sites", moreRoutes: "More (%d)…", follow: "Current line", fastest: "Fastest", directRoute: "Direct",
		siteOff: "Default", allow: "Allow", block: "Block (don't open)", custom: "Custom",
		pickGroup: "Through a policy group", pickCountry: "Always leave from", pickLine: "Or always this line", frontApp: "Current App · %s",
		categories: map[string]string{"ai": "AI tools", "google": "Google", "streaming": "Video and music", "social": "Social", "telegram": "Telegram",
			"github": "GitHub", "microsoft": "Microsoft", "apple": "Apple services", "games": "Steam", "ads": "Ads and trackers", "cn": "Mainland China sites", "ru": "Russian sites", "ir": "Iranian sites"},
	}
}

// Dump renders a model as indented text, one item per line ("(x)" a
// checked radio, "[x]" a checked box, "~" disabled), for tests and for
// reviewing the menu without a Mac.
func Dump(m Model) string {
	var b strings.Builder
	var walk func(items []Item, depth int)
	walk = func(items []Item, depth int) {
		for _, it := range items {
			pad := strings.Repeat("    ", depth)
			mark := ""
			switch it.Kind {
			case Separator:
				b.WriteString(pad + "----\n")
				continue
			case Radio:
				mark = "( ) "
				if it.Checked {
					mark = "(x) "
				}
			case Check:
				mark = "[ ] "
				if it.Checked {
					mark = "[x] "
				}
			case Submenu:
				mark = "> "
			}
			if it.Disabled {
				mark = "~ " + mark
			}
			b.WriteString(pad + mark + it.Label + "\n")
			walk(it.Items, depth+1)
		}
	}
	walk(m.Items, 0)
	return b.String()
}

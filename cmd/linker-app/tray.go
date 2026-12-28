package main

import (
	"context"
	"errors"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/traymenu"
)

// tray is the menu-bar (tray) icon and its menu. What the menu shows is
// decided by internal/traymenu from the daemon's state; this only draws it
// and sends clicks to the Service, the same calls the window makes. It
// looks again every second, so changes made in the window, the CLI or by
// an agent show up within a second. Drawing runs on the UI thread, so it
// is kept cheap there: at most one draw waits at a time (it draws the
// newest model); when only labels changed (a latency, the speed) the
// drawn items are relabelled in place; and the whole menu, which with
// many lines and groups is thousands of native items, is rebuilt only when
// its shape changed (traymenu.Model.Shape): on macOS when it is about to
// be shown, elsewhere at most every rebuildGap unless a click asked for it.
//
// "Apps & sites" needs the apps and sites lists, which cost more to make
// than the status (open connections, the rules): those are read every
// routesEvery and after a choice made in the menu, not every second.
type tray struct {
	app  *application.App
	svc  *daemon.Service
	menu *application.Menu
	icon *application.SystemTray
	show func(page string)

	mu     sync.Mutex // guards the fields below (refresh runs on a ticker and after clicks)
	next   *traymenu.Model
	queued bool // a draw is waiting on the UI thread; it draws next
	// drawing: a draw is running (on the UI thread, with mu released
	// around menu calls); a draw that comes in meanwhile leaves it the
	// newest model.
	drawing bool
	force   bool          // a click asked: rebuild now if needed
	stale   bool          // a click moved a check mark and the state did not follow: rebuild
	shape   string        // the drawn menu's shape
	built   time.Time     // the last rebuild
	cost    time.Duration // how long it took
	latest  traymenu.Model

	// onShow: the menu's shape is brought up to date as it is about to be
	// shown (watchMenu), not while it is closed. Set before the first draw.
	onShow bool
	// showing: that rebuild is running (UI thread only).
	showing bool

	// Owned by the running draw (paint) on the UI thread, not guarded by mu.
	labels []string                // the drawn items' labels, as traymenu.Model.Labels lists them
	items  []*application.MenuItem // the drawn items, in the same order
	// subs are the submenus of the drawn menu and old those of the menu
	// before it, kept until the next rebuild like Wails keeps the old
	// top-level items (a click on a row of a menu that was just replaced
	// still finds its item). See releaseSubmenus. Not on macOS, where
	// retired holds the replaced menus' items instead (retire).
	subs, old []*application.Menu
	retired   traymenu.Retired[*application.MenuItem]
	title     string
	steady    bool // the title has its fixed-width font (steadyTitle)
	tip       string

	routesMu sync.Mutex // guards the cached lists below
	apps     []api.AppInfo
	sites    api.Sites
	regions  map[string]api.Region
	appsAt   time.Time // when they were read; zero reads them again
	front    string    // the last app in front other than this one
}

// liveTitle: the tray's title may change while Linker runs (the speed next
// to the macOS menu bar icon). Not on Linux, where nothing shows it beside
// the icon and Wails' SetLabel panics, ending the app, until its tray is on
// D-Bus: a first draw that came before that did so on about every second
// start with the core running, and without a session bus every start would.
// There the title is Linker's name, set once before the tray runs.
const liveTitle = runtime.GOOS != "linux"

// routesEvery is how often the tray reads the apps and sites lists.
const routesEvery = 5 * time.Second

func newTray(app *application.App, svc *daemon.Service, show func(page string)) *tray {
	t := &tray{app: app, svc: svc, menu: app.NewMenu(), show: show}
	t.icon = app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		t.icon.SetTemplateIcon(trayIcon) // a menu bar glyph that follows light and dark
	} else {
		// Windows and Linux have no template icons: show the app's own icon,
		// and open the window on a left click (the menu is on the right).
		t.icon.SetIcon(appIcon)
		t.icon.OnClick(func() { show("") })
	}
	if !liveTitle {
		t.icon.SetLabel(appName()) // before the tray runs: only kept for its start
	}
	t.icon.SetMenu(t.menu)
	t.onShow = watchMenu(t.beforeShow)
	t.refresh()
	go func() {
		for range time.Tick(time.Second) {
			t.update(false)
		}
	}()
	return t
}

// rebuildGap is the least time between two rebuilds not asked for by a
// click: ten times what the last one took, at least 3 seconds, at most a
// minute. Labels are updated in place meanwhile.
func (t *tray) rebuildGap() time.Duration {
	return min(max(10*t.cost, 3*time.Second), time.Minute)
}

// model reads the daemon's state into a menu model.
func (t *tray) model() traymenu.Model {
	st := t.svc.Status()
	in := traymenu.Input{Status: st, Delays: t.svc.Delays().Delays, ShowSpeed: t.svc.MenuBarSpeed(),
		GOOS: runtime.GOOS, Lang: appLang(), Name: appName()}
	if st.Running {
		in.Traffic = t.svc.Traffic()
	}
	in.Apps, in.Sites, in.Regions, in.AppsAt = t.routes()
	in.Front = t.frontApp()
	return traymenu.Build(in)
}

// frontApp is the app in front for "Current App". While this app is in
// front (its window, or the menu if opening it brings this app forward),
// it is the app that was in front before, so the row does not change
// under an open menu.
func (t *tray) frontApp() string {
	f := frontApp()
	t.routesMu.Lock()
	defer t.routesMu.Unlock()
	if f != "" && f != ownBundle() {
		t.front = f
	}
	return t.front
}

// ownBundle is this app's bundle path (".../Linker.app"), or "".
var ownBundle = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if i := strings.Index(exe, ".app/"); i >= 0 {
		return exe[:i+len(".app")]
	}
	return ""
})

// routes are the apps, sites and line regions, read again when older than
// routesEvery.
func (t *tray) routes() ([]api.AppInfo, *api.Sites, map[string]api.Region, time.Time) {
	t.routesMu.Lock()
	defer t.routesMu.Unlock()
	if now := time.Now(); now.Sub(t.appsAt) >= routesEvery {
		t.apps, t.sites, t.regions, t.appsAt = t.svc.Apps().Apps, t.svc.Sites(), t.svc.Regions(), now
	}
	sites := t.sites
	return t.apps, &sites, t.regions, t.appsAt
}

// refresh shows the current state at once (after a click, a new language).
func (t *tray) refresh() { t.update(true) }

// update reads the state and has the UI thread draw it. If a draw is
// already waiting, that one draws this newer model instead: draws never
// pile up behind a slow one.
func (t *tray) update(force bool) {
	m := t.model()
	t.mu.Lock()
	t.next, t.latest = &m, m
	t.force = t.force || force
	if t.queued {
		t.mu.Unlock()
		return
	}
	t.queued = true
	t.mu.Unlock()
	application.InvokeAsync(t.draw)
}

// draw runs on the UI thread. It holds t.mu only to take the newest model
// and to note what it drew, never across a menu call: Wails menu calls can
// run the UI thread's message loop (on Windows while a menu is open), and
// a draw (or anything else that takes t.mu) handled there must not wait on
// this one. A draw that comes in meanwhile returns at once; this one draws
// the model it left.
func (t *tray) draw() {
	t.mu.Lock()
	if t.drawing {
		t.mu.Unlock()
		return
	}
	t.drawing = true
	for t.next != nil {
		m, force, shape, stale := *t.next, t.force, t.shape, t.stale
		t.next, t.queued, t.force = nil, false, false
		// Menu.Update rebuilds every native item, which redraws an open
		// menu and its submenus and, for a large menu, keeps the UI thread
		// busy: once a second that made menus flicker and lose the click,
		// and could leave Linker unresponsive. Relabel in place when only
		// labels changed (the speed, a latency); rebuild when the shape
		// did, not more often than rebuildGap unless a click asked.
		var step traymenu.DrawStep
		if t.onShow {
			step = traymenu.PlanClosed(shape, m.Shape(), stale)
		} else {
			if stale {
				shape = "" // what is drawn is not what was drawn
			}
			step = traymenu.PlanDraw(shape, m.Shape(), force, time.Since(t.built), t.rebuildGap())
		}
		if step == traymenu.DrawRebuild {
			t.stale = false
		}
		t.mu.Unlock()
		t.paint(m, step)
		t.mu.Lock()
	}
	t.drawing = false
	t.mu.Unlock()
}

// beforeShow brings the menu up to date with the newest model as it is
// about to come on screen. It runs on the UI thread and, like draw, waits
// for nothing: the model was made by update.
func (t *tray) beforeShow() {
	t.mu.Lock()
	if t.drawing || t.shape == "" {
		t.mu.Unlock()
		return
	}
	t.drawing = true
	m := t.latest
	step := traymenu.PlanShow(t.shape, m.Shape(), t.stale)
	if step == traymenu.DrawRebuild {
		t.stale = false
	}
	t.mu.Unlock()
	t.showing = true
	t.paint(m, step)
	t.showing = false
	t.mu.Lock()
	t.drawing = false
	again := t.next != nil // a draw that came meanwhile returned at once
	t.mu.Unlock()
	if again {
		application.InvokeAsync(t.draw)
	}
}

// paint draws m on the menu and the icon. Only draw and beforeShow call it,
// one at a time on the UI thread (t.drawing), so the drawn state (items,
// labels, shape, title, tooltip) is their own while it runs.
func (t *tray) paint(m traymenu.Model, step traymenu.DrawStep) {
	switch step {
	case traymenu.DrawRebuild:
		start := time.Now()
		t.retire()
		t.menu.Clear()
		t.items = t.items[:0]
		t.add(t.menu, m.Items)
		t.menu.Update()
		cost := time.Since(start)
		if cost > 500*time.Millisecond {
			log.Printf("tray: rebuilding the menu (%d items) took %v", len(t.items), cost.Round(time.Millisecond))
		}
		t.labels = m.Labels()
		t.mu.Lock()
		t.shape, t.built, t.cost = m.Shape(), time.Now(), cost
		t.mu.Unlock()
	case traymenu.DrawLabels:
		t.relabel(m.Labels())
	}
	if liveTitle && m.Title != t.title {
		if !t.steady && m.Title != "" {
			t.steady = steadyTitle()
		}
		t.icon.SetLabel(m.Title)
		t.title = m.Title
	}
	if m.Tooltip != t.tip {
		t.icon.SetTooltip(m.Tooltip)
		t.tip = m.Tooltip
	}
}

// retire takes the drawn items out of use before the menu is drawn again.
//
// On macOS Wails (v3.1.0) holds a reference of its own on every native item
// it creates and drops it only in MenuItem.Destroy (or when the same item is
// drawn again): Menu.Clear leaves the replaced ones, those of submenus too,
// in memory for good. So they are destroyed here, which also takes their IDs,
// and those of the items in their submenus, out of Wails' table. Not at once:
// the menu may be open and show them, and a click on a row of the menu just
// replaced looks its item up a moment later (see traymenu.Retired). Destroy
// releases each native item once: it forgets the pointer. What Wails still
// leaks is the C string of each title it creates an item with, one more
// reason to rebuild only when the shape changed (traymenu.PlanDraw).
//
// Elsewhere the native menu is the system's to free, and only the IDs of
// submenu items are left behind (releaseSubmenus).
func (t *tray) retire() {
	if runtime.GOOS != "darwin" {
		releaseSubmenus(t.old)
		t.old, t.subs = t.subs, nil
		return
	}
	// A menu about to be shown is not on screen yet, though its run loop
	// may already be the one of an open menu.
	for _, it := range t.retired.Add(menuItems(t.menu), !t.showing && menuOpen()) {
		it.Destroy()
	}
}

// menuItems are the items of menu itself, without those of its submenus.
func menuItems(menu *application.Menu) []*application.MenuItem {
	var out []*application.MenuItem
	for i := 0; ; i++ {
		it := menu.ItemAt(i)
		if it == nil {
			return out
		}
		out = append(out, it)
	}
}

// releaseSubmenus lets go of the items of submenus no longer drawn.
// Menu.Clear on the tray menu releases only its own items: Wails keeps
// every item in a global table by ID, and a submenu's items stayed there
// for good, so each rebuild of a menu with many lines and groups leaked
// thousands of items (#239: the Windows app grew past 1.3 GB in a day).
// Clear on a submenu removes its items from that table. A submenu with a
// native menu of its own (Linux) only sets them aside on the first Clear,
// so it is cleared twice; Clear makes no native calls.
func releaseSubmenus(subs []*application.Menu) {
	for _, m := range subs {
		m.Clear()
		m.Clear()
	}
}

// relabel sets the labels that changed on the drawn items.
func (t *tray) relabel(labels []string) {
	if len(labels) != len(t.items) || len(labels) != len(t.labels) {
		return // not drawn from this shape; the next rebuild fixes it
	}
	for i, l := range labels {
		if l != t.labels[i] {
			t.items[i].SetLabel(l)
			t.labels[i] = l
		}
	}
}

// add draws items into menu.
func (t *tray) add(menu *application.Menu, items []traymenu.Item) {
	for _, it := range items {
		var mi *application.MenuItem
		switch it.Kind {
		case traymenu.Separator:
			menu.AddSeparator()
			continue
		case traymenu.Submenu:
			sub := menu.AddSubmenu(it.Label)
			if runtime.GOOS != "darwin" {
				t.subs = append(t.subs, sub)
			}
			t.add(sub, it.Items)
			continue
		case traymenu.Check:
			mi = menu.AddCheckbox(it.Label, it.Checked)
		case traymenu.Radio:
			mi = menu.AddRadio(it.Label, it.Checked)
		default:
			mi = menu.Add(it.Label)
		}
		mi.SetEnabled(!it.Disabled && it.Kind != traymenu.Label)
		if it.Tooltip != "" {
			mi.SetTooltip(it.Tooltip)
		}
		t.items = append(t.items, mi)
		if it.Action.Kind != "" {
			act := it.Action
			mi.OnClick(func(*application.Context) { go t.run(act) })
		}
	}
}

// rereadRoutes makes the next refresh read the apps and sites again, so a
// choice made in the menu shows at once.
func (t *tray) rereadRoutes() {
	t.routesMu.Lock()
	t.appsAt = time.Time{}
	t.routesMu.Unlock()
}

// run carries out a menu action through the Service, then shows the new
// state at once.
func (t *tray) run(a traymenu.Action) {
	var err error
	switch a.Kind {
	case traymenu.ActToggleCore:
		if a.On {
			_, err = t.svc.Start(api.StartRequest{SystemProxy: true})
		} else {
			_, err = t.svc.Stop()
		}
	case traymenu.ActSystemProxy:
		_, err = t.svc.SetSystemProxy(api.SystemProxyRequest{Enabled: a.On})
	case traymenu.ActTUN:
		_, err = t.svc.SetTUN(api.TUNRequest{Enabled: a.On})
	case traymenu.ActElevate:
		err = restartAsAdmin()
		if errors.Is(err, elevation.ErrCancelled) {
			err = errors.New(i18n.Pick(appLang(),
				"Enhanced mode needs administrator rights; nothing was changed.",
				"增强模式需要管理员权限；没有做任何更改。",
				"增強模式需要管理員權限；沒有做任何變更。"))
		} else if errors.Is(err, elevation.ErrUnsupported) {
			err = errors.New(i18n.Pick(appLang(),
				"Restarting as administrator is only available on Windows.",
				"以管理员身份重新启动仅适用于 Windows。",
				"以管理員身分重新啟動僅適用於 Windows。"))
		}
	case traymenu.ActHelper:
		err = t.svc.InstallHelper()
	case traymenu.ActMode:
		_, err = t.svc.SetMode(api.ModeRequest{Mode: a.Mode})
	case traymenu.ActSelect:
		_, err = t.svc.Select(api.SelectRequest{Group: a.Group, Member: a.Member})
	case traymenu.ActLinesFrom:
		_, err = t.svc.SetLinesFrom(api.LinesFromRequest{Source: a.Source})
	case traymenu.ActRouteApp:
		_, err = t.svc.RouteApp(api.AppRoute{Name: a.App, Via: a.Via})
		t.rereadRoutes()
	case traymenu.ActRouteSite:
		_, err = t.svc.RouteSite(api.SiteRouteRequest{Category: a.Category, Domain: a.Domain, Exact: a.Exact, List: a.List, Via: a.Via})
		t.rereadRoutes()
	case traymenu.ActTest:
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, err = t.svc.Test(ctx, api.TestRequest{Group: a.Group})
		cancel()
	case traymenu.ActCopy:
		application.InvokeAsync(func() { t.app.Clipboard.SetText(a.Text) })
	case traymenu.ActOpen:
		application.InvokeAsync(func() { t.show(a.Page) })
	case traymenu.ActQuit:
		application.InvokeAsync(func() { t.app.Quit() })
		return
	}
	if err != nil {
		// The click already moved the check mark and the state did not
		// follow: have the menu drawn again from the state.
		t.mu.Lock()
		t.stale = true
		t.mu.Unlock()
	}
	// Windows: turning enhanced mode on launched an elevated Linker and this
	// one is quitting; that is not a failure to report.
	var ae *api.Error
	if errors.As(err, &ae) && ae.ReasonCode == api.ReasonAdminRestarting {
		err = nil
	}
	if err != nil {
		application.InvokeAsync(func() {
			t.app.Dialog.Error().SetTitle(appName()).SetMessage(err.Error()).Show()
		})
	}
	t.refresh()
}

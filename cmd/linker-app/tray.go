package main

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/traymenu"
)

// tray is the menu-bar (tray) icon and its menu. What the menu shows is
// decided by internal/traymenu from the daemon's state; this only draws it
// and sends clicks to the Service, the same calls the window makes. It
// looks again every second, so changes made in the window, the CLI or by
// an agent show up within a second; the menu is rebuilt only when its
// content changed (traymenu.Model.Key), and otherwise just the speed line
// and the title are updated (Windows and Linux redraw it, see traymenu.Redraw).
type tray struct {
	app  *application.App
	svc  *daemon.Service
	menu *application.Menu
	icon *application.SystemTray
	show func(page string)
	lang i18n.Lang

	mu    sync.Mutex // guards the fields below (refresh runs on a ticker and after clicks)
	key   string
	title string
	tip   string
	speed *application.MenuItem
}

func newTray(app *application.App, svc *daemon.Service, show func(page string)) *tray {
	t := &tray{app: app, svc: svc, menu: app.NewMenu(), show: show, lang: systemLang()}
	t.icon = app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		t.icon.SetTemplateIcon(trayIcon) // a menu bar glyph that follows light and dark
	} else {
		// Windows and Linux have no template icons: show the app's own icon,
		// and open the window on a left click (the menu is on the right).
		t.icon.SetIcon(appIcon)
		t.icon.OnClick(func() { show("") })
	}
	t.icon.SetMenu(t.menu)
	t.refresh()
	go func() {
		for range time.Tick(time.Second) {
			t.refresh()
		}
	}()
	return t
}

// model reads the daemon's state into a menu model.
func (t *tray) model() traymenu.Model {
	st := t.svc.Status()
	in := traymenu.Input{Status: st, Delays: t.svc.Delays().Delays, ShowSpeed: t.svc.MenuBarSpeed(),
		GOOS: runtime.GOOS, Lang: t.lang, Name: appName()}
	if st.Running {
		in.Traffic = t.svc.Traffic()
	}
	return traymenu.Build(in)
}

func (t *tray) refresh() {
	m := t.model()
	application.InvokeAsync(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		k := m.Key()
		changed := k != t.key
		if changed {
			t.key = k
			// Only Destroy releases the old items, those of submenus too:
			// Clear leaves every one of them behind. Elsewhere Destroy
			// would touch native items of a menu that may be open.
			if runtime.GOOS == "darwin" {
				t.menu.Destroy()
			} else {
				t.menu.Clear()
			}
			t.speed = nil
			t.add(t.menu, m.Items)
		} else if it, ok := m.Find(traymenu.SpeedID); ok && t.speed != nil {
			t.speed.SetLabel(it.Label)
		}
		if m.Title != t.title {
			t.icon.SetLabel(m.Title)
			t.title = m.Title
		}
		if m.Tooltip != t.tip {
			t.icon.SetTooltip(m.Tooltip)
			t.tip = m.Tooltip
		}
		if traymenu.Redraw(runtime.GOOS, changed) {
			t.menu.Update()
		}
	})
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
			t.add(menu.AddSubmenu(it.Label), it.Items)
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
		if it.ID == traymenu.SpeedID {
			t.speed = mi
		}
		if it.Action.Kind != "" {
			act := it.Action
			mi.OnClick(func(*application.Context) { go t.run(act) })
		}
	}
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
	case traymenu.ActMode:
		_, err = t.svc.SetMode(api.ModeRequest{Mode: a.Mode})
	case traymenu.ActSelect:
		_, err = t.svc.Select(api.SelectRequest{Group: a.Group, Member: a.Member})
	case traymenu.ActLinesFrom:
		_, err = t.svc.SetLinesFrom(api.LinesFromRequest{Source: a.Source})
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
		t.key = ""
		t.mu.Unlock()
		application.InvokeAsync(func() {
			t.app.Dialog.Error().SetTitle(appName()).SetMessage(err.Error()).Show()
		})
	}
	t.refresh()
}

package main

import (
	"fmt"
	"log"
	"net/url"
	"slices"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/daemon"
)

// mainWindow owns the app's one window. It may not exist: started silently
// at login, or closed in lightweight mode (the web view freed, only the
// tray and the core left), it is built when it is next shown.
type mainWindow struct {
	app  *application.App
	svc  *daemon.Service
	opts application.WebviewWindowOptions
	// place remembers the window's size, position and maximised state
	// between launches (#292); nil leaves the default geometry.
	place *windowPlace

	// st is the window, whether one is being built or the last one is
	// still being destroyed, and a show that came meanwhile (appshell.WinState). It
	// never waits: ensure and show run on the UI thread too (tray clicks,
	// InvokeAsync), where building pumps messages and can re-enter (#212)
	// and where a closed window is destroyed.
	st appshell.WinState[*application.WebviewWindow]
	// dock hides the macOS Dock icon while the window is closed, when the
	// person chose so (HideDockIcon).
	dock *appshell.Dock
}

// The main window's size before it has been resized, and its minimum. The
// default height fits Home's bottom cards (the quickest lines and the
// apps online, #292) on a 1080p screen; the size the window is left at is
// remembered from then on.
const (
	defaultWinW = 1120
	defaultWinH = 860
	minWinW     = 860
	minWinH     = 560
)

// trayWait is how long a silent start waits for a tray to show up.
const trayWait = 5 * time.Second

// waitForTray reports whether a tray shows up within d.
func waitForTray(d time.Duration) bool {
	for end := time.Now().Add(d); ; time.Sleep(250 * time.Millisecond) {
		if trayShown() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// startHidden reports whether the app was opened at login to start
// silently (the login entry passes autostart.HiddenArg).
func startHidden(args []string) bool { return slices.Contains(args, autostart.HiddenArg) }

// current is the window if it exists.
func (m *mainWindow) current() *application.WebviewWindow { return m.st.Current() }

// ensure returns the window, building it (hidden or not, on page when
// given) if there is none. built says it was just built. While another
// call is building it (possibly further up this same thread's stack), or
// the last one is still being destroyed, ensure returns nil at once rather
// than wait; a call that wants the window shown (not hidden) is noted and
// shown by whoever finishes.
func (m *mainWindow) ensure(hidden bool, page string) (w *application.WebviewWindow, built bool) {
	w, act := m.st.Begin(!hidden, page)
	if act != appshell.Build {
		return w, false
	}
	o := m.opts
	o.Hidden = hidden
	if page != "" {
		o.URL = "/#" + url.PathEscape(page) // the UI opens the page in the hash
	}
	if m.place != nil {
		o = m.place.options(o, m.place.screens(m.app))
	}
	w = m.app.Window.NewWithOptions(o)
	if m.place != nil {
		m.place.watch(w, func() bool { return m.current() == w })
	}
	// Closing the window keeps Linker running in the tray (menu bar): it
	// hides, or in lightweight mode it goes, freeing its web view. A Linux
	// desktop that shows no tray icons (plain GNOME) would leave no way
	// back to the window, and none to quit: there, closing it quits.
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !trayShown() {
			e.Cancel() // retain the only repair/retry window until quit succeeds
			go m.app.Quit()
			return
		}
		m.dockGone()
		if m.svc.LightweightWindow() {
			// From here on, a show is noted rather than build a second
			// window of the same name; it is done once this one is gone.
			m.st.Closing(w)
			// Hooks run before Wails destroys the window, off the UI
			// thread: end the page there while the view exists.
			var ended bool
			application.InvokeSync(func() { ended = freeWebView(w.NativeWindow()) })
			log.Printf("window closed (lightweight mode): web view freed (web process ended: %v); the tray and the core keep running", ended)
			// Wails destroys the window after this hook, on the UI thread.
			go func() {
				for i := 0; i < 250; i++ {
					if _, ok := m.app.Window.GetByName(m.opts.Name); !ok {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if show, page := m.st.Destroyed(w); show {
					application.InvokeAsync(func() { m.show(page) })
				}
			}()
			return
		}
		w.Hide()
		e.Cancel()
	})
	// Coming back to the window looks for a newer release (at most every
	// few minutes; off with update reminders off), so the update card is
	// current when the person looks. Never on the UI thread: it may wait
	// on the network.
	for _, ev := range []events.WindowEventType{events.Common.WindowShow, events.Common.WindowFocus} {
		w.OnWindowEvent(ev, func(*application.WindowEvent) { go m.svc.CheckUpdateOnShow() })
	}
	if present, page := m.st.Built(w); present {
		// A show arrived while building (re-entered on this thread, or
		// from another): it wants the window up, on its page if it named
		// one (the window opened on the builder's page).
		m.present(w, page == "", page)
	}
	return w, true
}

// show brings the window up, building it if needed, on page (a page id
// such as "policies") when given; a window already built switches pages on
// a "linker-go" event. When the window cannot be had now (being built, or
// the last one still going) the show is done once it can.
func (m *mainWindow) show(page string) {
	if w, built := m.ensure(false, page); w != nil {
		m.present(w, built, page)
	}
}

// present shows and focuses w, switching it to page when given (a window
// just built opened on its page already). With the Dock icon hidden, the
// icon comes back first, then the app is activated in a later turn of
// the main thread, so the window comes to the front with the keyboard.
func (m *mainWindow) present(w *application.WebviewWindow, built bool, page string) {
	if m.dock != nil && m.dock.WindowShown() == appshell.DockShowFront {
		application.InvokeAsync(func() {
			setDockIcon(true)
			application.InvokeAsync(func() {
				activateApp()
				m.reveal(w, built, page)
			})
		})
		return
	}
	m.reveal(w, built, page)
}

// dockGone hides the Dock icon as the window closes or hides, when the
// setting is on. Never waits: the change is done on the main thread later.
func (m *mainWindow) dockGone() {
	if m.dock != nil && m.dock.WindowGone(m.svc.HideDockIcon()) == appshell.DockHide {
		application.InvokeAsync(func() { setDockIcon(false) })
	}
}

// dockSetting follows the setting: turned off while the icon is hidden,
// the icon comes back (the window stays closed).
func (m *mainWindow) dockSetting(hide bool) {
	if m.dock != nil && m.dock.SettingChanged(hide) == appshell.DockShow {
		application.InvokeAsync(func() { setDockIcon(true) })
	}
}

// reveal shows and focuses w (present without the Dock).
func (m *mainWindow) reveal(w *application.WebviewWindow, built bool, page string) {
	w.Show()
	w.Focus()
	if page != "" && !built {
		w.ExecJS(fmt.Sprintf(`window.dispatchEvent(new CustomEvent("linker-go", {detail: %q}))`, page))
	}
}

// toggle uses the current window, rebuilding it after lightweight close or
// silent start when necessary.
func (m *mainWindow) toggle() {
	if w := m.current(); w != nil && w.IsVisible() {
		w.Hide()
		m.dockGone()
		return
	}
	m.show("")
}

// inFront reports whether the window exists, shows and has the focus.
func (m *mainWindow) inFront() bool {
	w := m.current()
	return w != nil && w.IsVisible() && w.IsFocused()
}

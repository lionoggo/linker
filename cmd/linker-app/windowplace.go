package main

import (
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/chenhg5/linker/internal/appshell"
)

// windowPlace remembers the main window's geometry between launches
// (#292): the size it was last left at, whether it was maximised, and its
// position while that is on a screen that still exists. It is kept in
// <home>/window.json.
type windowPlace struct {
	path                   string
	defW, defH, minW, minH int

	mu    sync.Mutex
	place appshell.WindowPlace
	timer *time.Timer
}

func newWindowPlace(home string, defW, defH, minW, minH int) *windowPlace {
	path := filepath.Join(home, "window.json")
	return &windowPlace{
		path:  path,
		place: appshell.LoadWindowPlace(path),
		defW:  defW, defH: defH, minW: minW, minH: minH,
	}
}

// screens returns the work areas of the screens that exist now, in the
// window's coordinates.
func (p *windowPlace) screens(app *application.App) []appshell.Rect {
	if app == nil || app.Screen == nil {
		return nil
	}
	var out []appshell.Rect
	for _, s := range app.Screen.GetAll() {
		if s == nil {
			continue
		}
		w := s.WorkArea
		if w.Width <= 0 || w.Height <= 0 {
			w = s.Bounds
		}
		if w.Width <= 0 || w.Height <= 0 {
			continue
		}
		out = append(out, appshell.Rect{X: w.X, Y: w.Y, Width: w.Width, Height: w.Height})
	}
	return out
}

// options applies the remembered geometry to the options a window is
// about to be built with: its size, its position when that is on a
// screen that exists (else it opens centred), and maximised when that is
// how it was left.
func (p *windowPlace) options(o application.WebviewWindowOptions, screens []appshell.Rect) application.WebviewWindowOptions {
	p.mu.Lock()
	saved := p.place
	p.mu.Unlock()
	r := saved.Resolve(screens, p.defW, p.defH, p.minW, p.minH)
	o.Width, o.Height = r.Width, r.Height
	if r.Position {
		o.InitialPosition = application.WindowXY
		o.X, o.Y = r.X, r.Y
	} else {
		o.InitialPosition = application.WindowCentered
	}
	if r.Maximised {
		o.StartState = application.WindowStateMaximised
	}
	return o
}

// watch remembers the window's geometry as it is resized, moved,
// maximised and restored. alive says whether w is still the app's window
// (it may have been closed and freed in lightweight mode meanwhile).
func (p *windowPlace) watch(w *application.WebviewWindow, alive func() bool) {
	changed := func(*application.WindowEvent) { p.afterChange(w, alive) }
	for _, ev := range []events.WindowEventType{
		events.Common.WindowDidResize,
		events.Common.WindowDidMove,
		events.Common.WindowMaximise,
		events.Common.WindowUnMaximise,
		events.Common.WindowRestore,
	} {
		w.OnWindowEvent(ev, changed)
	}
}

// afterChange reads the geometry a moment later: a drag or a live resize
// emits a burst of events and only where it ends counts.
func (p *windowPlace) afterChange(w *application.WebviewWindow, alive func() bool) {
	p.mu.Lock()
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(400*time.Millisecond, func() { p.capture(w, alive) })
	p.mu.Unlock()
}

// capture reads the window's geometry, off the UI thread, and writes it
// to disk when it changed. While maximised the window's size is the
// screen's, not its own: only the maximised flag is recorded then, so
// un-maximising (now or after the next launch) gives back the size the
// person chose.
func (p *windowPlace) capture(w *application.WebviewWindow, alive func() bool) {
	if alive != nil && !alive() {
		return
	}
	p.mu.Lock()
	prev := p.place
	p.mu.Unlock()
	next := appshell.WindowPlace{Maximised: w.IsMaximised()}
	if next.Maximised {
		next.Width, next.Height = prev.Width, prev.Height
		next.Position, next.X, next.Y = prev.Position, prev.X, prev.Y
	} else {
		width, height := w.Size()
		if width <= 0 || height <= 0 {
			return // being destroyed
		}
		x, y := w.Position()
		next.Width, next.Height = width, height
		next.Position, next.X, next.Y = true, x, y
	}
	if next == prev {
		return
	}
	p.mu.Lock()
	p.place = next
	p.mu.Unlock()
	if err := appshell.SaveWindowPlace(p.path, next); err != nil {
		log.Printf("remember window geometry: %v", err)
	}
}

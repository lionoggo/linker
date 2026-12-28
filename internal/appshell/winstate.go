// Package appshell holds the desktop app's (cmd/linker-app) logic that
// does not need Wails, so it can be tested on every platform: the main
// window's life (WinState) and the UI-thread watchdog (Watchdog).
package appshell

import "sync"

// Action is what a caller of WinState.Begin does next.
type Action int

const (
	// Use: the window exists; use it.
	Use Action = iota
	// Build: there is none and nobody is building one; the caller
	// builds it now and then calls Built.
	Build
	// Deferred: a window is being built, or the last one is still being
	// destroyed. Nothing to wait for: a show is noted (pending) and done by
	// whoever finishes (Built or Destroyed).
	Deferred
)

// WinState is the main window's life, apart from Wails so it can be
// tested: the window (W's zero value: none), whether one is being built,
// whether the last one is still being destroyed, and a show that arrived
// meanwhile. No method waits, so it is safe on the UI thread: building
// pumps that thread's messages on Windows and can re-enter (#212), and
// destroying a window needs that thread too.
type WinState[W comparable] struct {
	mu       sync.Mutex
	w        W
	building bool
	// going: the last window was closed in lightweight mode and is not
	// destroyed yet; no new one (same name) is built until it is.
	going bool
	// pending is a show that came while building or going; pendingPage
	// the last page it asked for.
	pending     bool
	pendingPage string
}

// Current is the window, or the zero value.
func (s *WinState[W]) Current() W {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w
}

// Begin starts getting the window. show says the caller wants it on
// screen (on page when given): when the window cannot be had now, that is
// noted and done later.
func (s *WinState[W]) Begin(show bool, page string) (W, Action) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero W
	switch {
	case s.going || s.building:
		if show {
			s.pending = true
			if page != "" {
				s.pendingPage = page
			}
		}
		return zero, Deferred
	case s.w != zero:
		return s.w, Use
	}
	s.building = true
	return zero, Build
}

// Built records the window just built. present says a show arrived while
// building: the caller shows w, on page when given.
func (s *WinState[W]) Built(w W) (present bool, page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.w, s.building = w, false
	present, page = s.pending, s.pendingPage
	s.pending, s.pendingPage = false, ""
	return present, page
}

// Closing records that w is being closed in lightweight mode: until
// destroyed, no new window is built.
func (s *WinState[W]) Closing(w W) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.w == w {
		s.going = true
	}
}

// Destroyed records that w is gone. show says a show arrived meanwhile:
// the caller builds and shows a new window, on page when given.
func (s *WinState[W]) Destroyed(w W) (show bool, page string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero W
	if s.w == w {
		s.w = zero
	}
	s.going = false
	show, page = s.pending, s.pendingPage
	s.pending, s.pendingPage = false, ""
	return show, page
}

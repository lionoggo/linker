package appshell

import "testing"

// win stands for a Wails window.
type win struct{ id int }

// fakeShell drives a WinState the way cmd/linker-app does, counting the
// windows it builds and what it shows, with a hook to run re-entrant
// calls while a window is being built (Windows pumps messages there).
type fakeShell struct {
	st      WinState[*win]
	builds  int
	shown   []string // page shown ("" for none), one per present
	onBuild func()
}

func (f *fakeShell) ensure(hidden bool, page string) (*win, bool) {
	w, act := f.st.Begin(!hidden, page)
	if act != Build {
		return w, false
	}
	f.builds++
	if f.onBuild != nil {
		hook := f.onBuild
		f.onBuild = nil
		hook() // a tray click handled while building
	}
	w = &win{f.builds}
	if present, page := f.st.Built(w); present {
		f.shown = append(f.shown, page)
	}
	return w, true
}

func (f *fakeShell) show(page string) {
	if w, _ := f.ensure(false, page); w != nil {
		f.shown = append(f.shown, page)
	}
}

func TestWinStateReentryWhileBuilding(t *testing.T) {
	f := &fakeShell{}
	f.onBuild = func() {
		// Re-entered on the same thread while the first build runs: no
		// second window, no wait; the show is done when the build ends.
		f.show("rules")
		f.show("")
	}
	f.show("")
	if f.builds != 1 {
		t.Fatalf("built %d windows", f.builds)
	}
	if len(f.shown) != 2 || f.shown[0] != "rules" || f.shown[1] != "" {
		t.Fatalf("shown %q", f.shown)
	}
}

func TestWinStateManyShowsOneWindow(t *testing.T) {
	f := &fakeShell{}
	for i := 0; i < 5; i++ {
		f.show("")
	}
	if f.builds != 1 || len(f.shown) != 5 {
		t.Fatalf("builds %d shown %d", f.builds, len(f.shown))
	}
}

func TestWinStateShowWhileGoing(t *testing.T) {
	f := &fakeShell{}
	f.show("")
	first := f.st.Current()
	f.st.Closing(first) // closed in lightweight mode
	// Shown before the old window is destroyed: nothing built, no wait.
	f.show("policies")
	f.show("rules")
	if f.builds != 1 || len(f.shown) != 1 {
		t.Fatalf("while going: builds %d shown %q", f.builds, f.shown)
	}
	if w, act := f.st.Begin(false, ""); w != nil || act != Deferred {
		t.Fatalf("hidden begin while going: %v %v", w, act)
	}
	show, page := f.st.Destroyed(first)
	if !show || page != "rules" {
		t.Fatalf("destroyed: show %v page %q", show, page)
	}
	if f.st.Current() != nil {
		t.Fatal("the destroyed window is still current")
	}
	f.show(page) // what the destroying goroutine does next
	if f.builds != 2 || f.st.Current() == first {
		t.Fatalf("builds %d", f.builds)
	}
	// Nothing pending any more.
	if show, _ := f.st.Destroyed(&win{99}); show {
		t.Fatal("a show was left pending")
	}
}

func TestWinStateGoneWithoutShow(t *testing.T) {
	f := &fakeShell{}
	f.show("")
	w := f.st.Current()
	f.st.Closing(w)
	if show, _ := f.st.Destroyed(w); show {
		t.Fatal("nothing asked to show")
	}
	if f.st.Current() != nil {
		t.Fatal("still current")
	}
}

func TestWinStateHiddenDoesNotShow(t *testing.T) {
	f := &fakeShell{}
	f.onBuild = func() {
		// A hidden ensure (silent start) re-entered while building: noted
		// as nothing; it must not bring the window up.
		if w, _ := f.ensure(true, ""); w != nil {
			t.Error("a window while building")
		}
	}
	if w, built := f.ensure(true, ""); w == nil || !built {
		t.Fatal("not built")
	}
	if len(f.shown) != 0 {
		t.Fatalf("shown %q", f.shown)
	}
}

// The elevation prompt's owner: while the window cannot be had (being
// built or going), the caller gets none at once (HWND 0), not a wait.
func TestWinStateElevationOwnerDoesNotWait(t *testing.T) {
	f := &fakeShell{}
	var got *win
	f.onBuild = func() { got, _ = f.ensure(false, "") }
	f.show("")
	if got != nil {
		t.Fatal("got a window while building")
	}
	w := f.st.Current()
	f.st.Closing(w)
	if got, _ := f.ensure(false, ""); got != nil {
		t.Fatal("got a window while going")
	}
}

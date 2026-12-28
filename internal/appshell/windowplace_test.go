package appshell

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWindowPlaceResolveDefaults(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}}
	got := WindowPlace{}.Resolve(screens, 1120, 860, 860, 560)
	if got.Width != 1120 || got.Height != 860 {
		t.Errorf("size = %dx%d, want 1120x860", got.Width, got.Height)
	}
	if got.Position {
		t.Errorf("position = (%d,%d), want none: opens centred", got.X, got.Y)
	}
	if got.Maximised {
		t.Error("maximised = true, want false")
	}
}

func TestWindowPlaceResolveRemembersSize(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}}
	got := WindowPlace{Width: 1400, Height: 900}.Resolve(screens, 1120, 860, 860, 560)
	if got.Width != 1400 || got.Height != 900 {
		t.Errorf("size = %dx%d, want 1400x900", got.Width, got.Height)
	}
}

func TestWindowPlaceResolveClampsSize(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1366, Height: 728}}
	small := WindowPlace{Width: 300, Height: 200}.Resolve(screens, 1120, 860, 860, 560)
	if small.Width != 860 || small.Height != 560 {
		t.Errorf("tiny size = %dx%d, want min 860x560", small.Width, small.Height)
	}
	huge := WindowPlace{Width: 3000, Height: 2000}.Resolve(screens, 1120, 860, 860, 560)
	if huge.Width != 1366 || huge.Height != 728 {
		t.Errorf("huge size = %dx%d, want clamped to 1366x728", huge.Width, huge.Height)
	}
}

func TestWindowPlaceResolveKeepsPositionOnExistingScreen(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}, {X: 1920, Y: 0, Width: 1920, Height: 1040}}
	got := WindowPlace{Width: 1000, Height: 700, Position: true, X: 2100, Y: 120}.Resolve(screens, 1120, 860, 860, 560)
	if !got.Position || got.X != 2100 || got.Y != 120 {
		t.Errorf("position = (%d,%d) %v, want (2100,120) kept on the second screen", got.X, got.Y, got.Position)
	}
}

func TestWindowPlaceResolveDropsPositionWhenMonitorGone(t *testing.T) {
	// Saved on a monitor to the right that is not there any more.
	now := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}}
	got := WindowPlace{Width: 1300, Height: 800, Position: true, X: 2100, Y: 120}.Resolve(now, 1120, 860, 860, 560)
	if got.Position {
		t.Errorf("position = (%d,%d), want none: that monitor is gone, so open centred", got.X, got.Y)
	}
	if got.Width != 1300 || got.Height != 800 {
		t.Errorf("size = %dx%d, want 1300x800 kept", got.Width, got.Height)
	}
}

func TestWindowPlaceResolveClampsPositionIntoWorkArea(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}}
	// Corner is on the screen but most of the window hangs off the right
	// and bottom; it is pulled back in.
	got := WindowPlace{Width: 1000, Height: 700, Position: true, X: 1800, Y: 1000}.Resolve(screens, 1120, 860, 860, 560)
	if !got.Position {
		t.Fatal("position dropped, want clamped")
	}
	if got.X != 920 || got.Y != 340 {
		t.Errorf("position = (%d,%d), want (920,340)", got.X, got.Y)
	}
	// A window larger than the work area starts at its top-left.
	big := WindowPlace{Width: 1000, Height: 700, Position: true, X: 800, Y: 500}.Resolve([]Rect{{X: 0, Y: 0, Width: 800, Height: 600}}, 1120, 860, 860, 560)
	if big.Width != 800 || big.Height != 600 || big.X != 0 || big.Y != 0 {
		t.Errorf("big window = %dx%d at (%d,%d), want 800x600 at (0,0)", big.Width, big.Height, big.X, big.Y)
	}
}

func TestWindowPlaceResolveRemembersMaximised(t *testing.T) {
	screens := []Rect{{X: 0, Y: 0, Width: 1920, Height: 1040}}
	got := WindowPlace{Width: 1300, Height: 800, Position: true, X: 100, Y: 80, Maximised: true}.Resolve(screens, 1120, 860, 860, 560)
	if !got.Maximised {
		t.Error("maximised = false, want true")
	}
	if got.Width != 1300 || got.Height != 800 || got.X != 100 || got.Y != 80 {
		t.Errorf("normal geometry lost under maximised: %+v", got)
	}
}

func TestWindowPlaceResolveNoScreens(t *testing.T) {
	// Before screens are known: defaults, no position, size not clamped.
	got := WindowPlace{Width: 1500, Height: 950, Position: true, X: 100, Y: 100}.Resolve(nil, 1120, 860, 860, 560)
	if got.Width != 1500 || got.Height != 950 {
		t.Errorf("size = %dx%d, want 1500x950", got.Width, got.Height)
	}
	if got.Position {
		t.Error("position kept without screens, want centred")
	}
}

func TestWindowPlaceFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "window.json")
	want := WindowPlace{Width: 1234, Height: 777, Position: true, X: -40, Y: 55, Maximised: true}
	if err := SaveWindowPlace(path, want); err != nil {
		t.Fatalf("SaveWindowPlace: %v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no POSIX permission bits: os.WriteFile leaves the
	// file with its default attributes there.
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	if got := LoadWindowPlace(path); got != want {
		t.Errorf("LoadWindowPlace = %+v, want %+v", got, want)
	}
}

func TestWindowPlaceFileMissingOrCorrupt(t *testing.T) {
	dir := t.TempDir()
	if got := LoadWindowPlace(filepath.Join(dir, "absent.json")); got != (WindowPlace{}) {
		t.Errorf("missing file = %+v, want zero", got)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadWindowPlace(bad); got != (WindowPlace{}) {
		t.Errorf("corrupt file = %+v, want zero", got)
	}
}

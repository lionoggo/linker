package appshell

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// WindowPlace is the main window's geometry remembered between launches
// (#292): the size it was last left at, whether it was maximised, and the
// position it was last at. The position is only put back when a screen
// that exists now still holds it: a monitor that was unplugged since last
// time must not leave the window opening off screen.
type WindowPlace struct {
	Width     int  `json:"width,omitempty"`
	Height    int  `json:"height,omitempty"`
	Position  bool `json:"position,omitempty"`
	X         int  `json:"x,omitempty"`
	Y         int  `json:"y,omitempty"`
	Maximised bool `json:"maximised,omitempty"`
}

// Rect is a screen's work area (or a window's frame), in the same
// coordinates as the window's position and size.
type Rect struct {
	X, Y, Width, Height int
}

// contains reports whether the point (x, y) is on the rectangle.
func (r Rect) contains(x, y int) bool {
	return x >= r.X && y >= r.Y && x < r.X+r.Width && y < r.Y+r.Height
}

// Resolve returns the place to open a window at, given the work areas of
// the screens that exist now and the default and minimum sizes:
//
//   - the size is the remembered one, made at least the minimum and at
//     most the largest screen's work area;
//   - the position is kept only when its top-left corner is on one of
//     the screens now (then it is kept on that screen); otherwise
//     Position is false and the window opens centred;
//   - the maximised state is remembered as it was.
func (p WindowPlace) Resolve(screens []Rect, defW, defH, minW, minH int) WindowPlace {
	out := WindowPlace{Maximised: p.Maximised}
	maxW, maxH := 0, 0
	for _, s := range screens {
		if s.Width > maxW {
			maxW = s.Width
		}
		if s.Height > maxH {
			maxH = s.Height
		}
	}
	out.Width = size(p.Width, defW, minW, maxW)
	out.Height = size(p.Height, defH, minH, maxH)
	if p.Position {
		for _, s := range screens {
			if !s.contains(p.X, p.Y) {
				continue
			}
			// Keep the window on this screen: its top-left corner
			// stays on the screen's work area even if the screen got
			// smaller than the window's size.
			out.Position = true
			out.X = clamp(p.X, s.X, s.X+max(0, s.Width-out.Width))
			out.Y = clamp(p.Y, s.Y, s.Y+max(0, s.Height-out.Height))
			break
		}
	}
	return out
}

// size picks the remembered value when it is set, else the default, and
// keeps it within [min, max] (max 0: no screens known, no upper bound).
func size(saved, def, min, max int) int {
	v := saved
	if v <= 0 {
		v = def
	}
	if v < min {
		v = min
	}
	if max > 0 && v > max {
		v = max
	}
	return v
}

func clamp(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// LoadWindowPlace reads the remembered window place from path. A missing
// or unreadable file is the zero value, which Resolve turns into the
// default size, centred.
func LoadWindowPlace(path string) WindowPlace {
	b, err := os.ReadFile(path)
	if err != nil {
		return WindowPlace{}
	}
	var p WindowPlace
	if json.Unmarshal(b, &p) != nil {
		return WindowPlace{}
	}
	return p
}

// SaveWindowPlace writes p to path (atomically, mode 0600; the directory
// is created when missing).
func SaveWindowPlace(path string, p WindowPlace) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

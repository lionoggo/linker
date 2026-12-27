// Package glass decides what the macOS app's glass sidebar does: whether it
// is offered, and whether it shows. The window work is in cmd/linker-app.
package glass

import "strings"

// Why a sidebar that was asked to be glass stays solid.
const (
	HeldTransparency = "transparency" // "Reduce transparency" is on
	HeldContrast     = "contrast"     // "Increase contrast" is on
	HeldUnavailable  = "unavailable"  // the web view could not be made clear
)

// System is what the computer offers right now.
type System struct {
	Supported          bool // macOS 26 or later with the glass view
	ReduceTransparency bool
	IncreaseContrast   bool
}

// State is what the page is told.
type State struct {
	Available bool   `json:"available"` // offer the switch
	Clear     bool   `json:"clear"`     // the sidebar shows the glass
	Held      string `json:"held"`      // why it stays solid although wanted
}

// Plan says what to do when the person wants glass (or not).
func Plan(want bool, sys System) State {
	s := State{Available: sys.Supported}
	switch {
	case !sys.Supported:
	case sys.ReduceTransparency:
		s.Held = HeldTransparency
	case sys.IncreaseContrast:
		s.Held = HeldContrast
	default:
		s.Clear = want
	}
	return s
}

// Failed is the state after the window could not be made clear.
func Failed() State { return State{Available: true, Held: HeldUnavailable} }

// Parse reads the page's message "linker-glass:<0|1>:<theme>".
func Parse(message string) (want bool, theme string, ok bool) {
	rest, ok := strings.CutPrefix(message, "linker-glass:")
	if !ok {
		return false, "", false
	}
	on, theme, ok := strings.Cut(rest, ":")
	if !ok || (on != "0" && on != "1") {
		return false, "", false
	}
	if theme != "light" && theme != "dark" {
		theme = "system"
	}
	return on == "1", theme, true
}

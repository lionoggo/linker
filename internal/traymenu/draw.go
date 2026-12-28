package traymenu

import "time"

// DrawStep is what drawing a new model does to the drawn menu.
type DrawStep int

const (
	// DrawLabels relabels the drawn items in place (the shape is the
	// same), or, when a rebuild is due but waits, as far as it can.
	DrawLabels DrawStep = iota
	// DrawRebuild clears the menu and draws it again.
	DrawRebuild
	// DrawWait leaves the menu's items as they are until it is next shown.
	DrawWait
)

// PlanClosed is PlanDraw where the app is told when the menu is about to be
// shown (macOS), for a draw that is not that moment: only the first menu is
// built, and a new shape waits to be shown. Every rebuild there costs memory
// that does not come back (Wails v3.1.0 never frees the C string of an
// item's title), so a menu nobody looks at is not rebuilt. The front app, the
// recent apps and the like change its shape many times an hour.
func PlanClosed(drawnShape, shape string, stale bool) DrawStep {
	switch {
	case drawnShape == "":
		return DrawRebuild
	case stale || shape != drawnShape:
		return DrawWait
	}
	return DrawLabels
}

// PlanShow is what the menu about to be shown needs: rebuilt when its shape
// is not the newest model's, or when what is drawn is not what was drawn
// (stale: a click moved a check mark and the state did not follow).
func PlanShow(drawnShape, shape string, stale bool) DrawStep {
	if stale || shape != drawnShape {
		return DrawRebuild
	}
	return DrawLabels
}

// PlanDraw decides how to draw a model of shape over a menu drawn with
// drawnShape: relabel in place when only labels changed; rebuild when the
// shape did, but not again within gap of the last rebuild (since) unless
// a click asked (force). A rebuild that waits leaves the old shape, and a
// later draw catches up.
func PlanDraw(drawnShape, shape string, force bool, since, gap time.Duration) DrawStep {
	if shape != drawnShape && (force || since >= gap) {
		return DrawRebuild
	}
	return DrawLabels
}

// Retired holds the items of menus that were replaced, one generation per
// menu, until they can be freed.
type Retired[T any] struct{ gens [][]T }

// Add takes the items of the menu being replaced and returns those to free
// now. The newest generation is always kept: a click on one of its rows may
// still be on its way. While a menu is open (open) nothing is freed, since
// the one on screen may be any of them; what waited is freed by the first
// rebuild after it closed.
func (r *Retired[T]) Add(items []T, open bool) (free []T) {
	r.gens = append(r.gens, items)
	if open {
		return nil
	}
	last := len(r.gens) - 1
	for _, g := range r.gens[:last] {
		free = append(free, g...)
	}
	r.gens = [][]T{r.gens[last]}
	return free
}

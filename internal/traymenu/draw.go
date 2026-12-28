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
)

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

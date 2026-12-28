package traymenu

import (
	"slices"
	"testing"
	"time"
)

func TestPlanDraw(t *testing.T) {
	for _, tc := range []struct {
		name         string
		drawn, shape string
		force        bool
		since, gap   time.Duration
		want         DrawStep
	}{
		{"same shape: labels", "a", "a", false, time.Hour, time.Second, DrawLabels},
		{"same shape, clicked: still labels", "a", "a", true, 0, time.Second, DrawLabels},
		{"new shape, gap passed: rebuild", "a", "b", false, 3 * time.Second, 3 * time.Second, DrawRebuild},
		{"new shape within the gap: wait", "a", "b", false, time.Second, 3 * time.Second, DrawLabels},
		{"new shape within the gap, clicked: rebuild", "a", "b", true, time.Second, 3 * time.Second, DrawRebuild},
		{"first draw", "", "a", false, time.Hour, time.Second, DrawRebuild},
	} {
		if got := PlanDraw(tc.drawn, tc.shape, tc.force, tc.since, tc.gap); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

// Where showing the menu is watched, a closed menu is built once and then
// only when it is about to be shown.
func TestPlanOnShow(t *testing.T) {
	for _, tc := range []struct {
		name         string
		drawn, shape string
		stale        bool
		closed, show DrawStep
	}{
		{"same shape", "a", "a", false, DrawLabels, DrawLabels},
		{"new shape", "a", "b", false, DrawWait, DrawRebuild},
		{"a check mark the state did not follow", "a", "a", true, DrawWait, DrawRebuild},
	} {
		if got := PlanClosed(tc.drawn, tc.shape, tc.stale); got != tc.closed {
			t.Errorf("%s, closed: %v", tc.name, got)
		}
		if got := PlanShow(tc.drawn, tc.shape, tc.stale); got != tc.show {
			t.Errorf("%s, shown: %v", tc.name, got)
		}
	}
	if got := PlanClosed("", "a", false); got != DrawRebuild {
		t.Errorf("first draw: %v", got)
	}
}

// A replaced menu's items are freed once each, never the newest ones and
// never while a menu is open.
func TestRetired(t *testing.T) {
	var r Retired[int]
	for i, tc := range []struct {
		items []int
		open  bool
		free  []int
	}{
		{nil, false, nil}, // the first draw replaces nothing
		{[]int{1, 2}, false, nil},
		{[]int{3}, false, []int{1, 2}},
		{[]int{4}, true, nil},
		{[]int{5, 6}, true, nil},
		{[]int{7}, false, []int{3, 4, 5, 6}},
		{[]int{8}, false, []int{7}},
	} {
		if got := r.Add(tc.items, tc.open); !slices.Equal(got, tc.free) {
			t.Errorf("rebuild %d frees %v, want %v", i+1, got, tc.free)
		}
	}
}

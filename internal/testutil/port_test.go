package testutil

import "testing"

// Ports come from below the dynamic range, free, and never twice.
func TestFreePortStableAndDistinct(t *testing.T) {
	seen := map[int]bool{}
	for range 50 {
		p := FreePort(t)
		if p < stableLow || p >= stableHigh {
			t.Errorf("port %d is outside [%d, %d)", p, stableLow, stableHigh)
		}
		if seen[p] {
			t.Errorf("port %d given twice", p)
		}
		seen[p] = true
		if err := bothFree(p); err != nil {
			t.Errorf("port %d: %v", p, err)
		}
	}
}

//go:build !windows

package jumplist

import (
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

// Elsewhere Set and Clear do nothing and say so with a nil error.
func TestSetClearNoop(t *testing.T) {
	if err := Set(testAppID, "linker", Tasks(i18n.En, "Linker")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := Clear(testAppID); err != nil {
		t.Fatalf("Clear: %v", err)
	}
}

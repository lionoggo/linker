package autostart

import (
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestRunKeyMissing: a user without a Run key (a new profile, a clean CI
// runner) has no login item, and turning one on creates the key.
func TestRunKeyMissing(t *testing.T) {
	parent := `Software\LinkerTest-` + strconv.Itoa(os.Getpid())
	oldKey, oldLabel := runKey, Label
	runKey, Label = parent+`\Run`, "dev.linker.app.test"
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, runKey)
		_ = registry.DeleteKey(registry.CURRENT_USER, parent)
		runKey, Label = oldKey, oldLabel
	})

	if on, err := Enabled(); err != nil || on {
		t.Fatalf("Enabled with no Run key = (%v, %v), want (false, nil)", on, err)
	}
	if err := Set(false, "", false); err != nil {
		t.Fatalf("Set(false) with no Run key: %v", err)
	}
	if err := Set(true, `C:\Program Files\Linker\Linker.exe`, true); err != nil {
		t.Fatalf("Set(true) with no Run key: %v", err)
	}
	if on, err := Enabled(); err != nil || !on {
		t.Fatalf("Enabled after Set(true) = (%v, %v), want (true, nil)", on, err)
	}
	if err := Set(false, "", false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	if on, err := Enabled(); err != nil || on {
		t.Fatalf("Enabled after Set(false) = (%v, %v), want (false, nil)", on, err)
	}
}

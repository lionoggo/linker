//go:build windows

package instance

import (
	"errors"
	"strings"
	"testing"
)

// One mutex per home, whatever the path's case or form; another home has
// another. (TestLockFreedWhenTheHolderDies covers a mutex held by another
// process: the named mutex is taken before the file lock.)
func TestMutexName(t *testing.T) {
	a := mutexName(`C:\Users\me\AppData\Roaming\linker`)
	b := mutexName(`c:\users\ME\AppData\Roaming\linker\`)
	c := mutexName(`C:\Users\me\AppData\Roaming\linker-preview`)
	if a != b || a == c || !strings.HasPrefix(a, `Local\Linker-`) {
		t.Fatalf("%s %s %s", a, b, c)
	}
}

// A named mutex this process already holds for a home is reported, and
// freed by Release.
func TestMutexHeld(t *testing.T) {
	home := t.TempDir()
	l, _, err := Acquire(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Acquire(home); !errors.Is(err, ErrHeld) {
		t.Fatalf("second acquire: %v", err)
	}
	l.Release()
	if l2, _, err := Acquire(home); err != nil {
		t.Fatalf("after release: %v", err)
	} else {
		l2.Release()
	}
}

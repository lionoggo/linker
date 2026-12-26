//go:build linux

package main

import (
	"os"
	"testing"
)

// The soak's counters read /proc: this process has open files and
// threads, a process that is gone counts nothing.
func TestSoakCounters(t *testing.T) {
	self := []int{os.Getpid()}
	f, err := os.Open(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	before := openFDs(self)
	f.Close()
	if before < 1 || openFDs(self) != before-1 {
		t.Fatalf("open files: %d, then %d after closing one", before, openFDs(self))
	}
	if threads(self) < 1 {
		t.Fatal("no threads")
	}
	if n := openFDs([]int{1 << 30}) + threads([]int{1 << 30}); n != 0 {
		t.Fatalf("a missing process counted %d", n)
	}
	if last(nil).Goroutines != -1 {
		t.Fatal("no samples should say goroutines are unknown")
	}
}

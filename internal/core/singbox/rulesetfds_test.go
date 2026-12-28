//go:build darwin || linux

package singbox

import (
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openFDs counts this process's descriptors. It asks for each number:
// /dev/fd leaves out kqueue's on macOS.
func openFDs() int {
	n := 0
	for fd := range uintptr(20000) {
		if _, err := unix.FcntlInt(fd, unix.F_GETFD, 0); err == nil {
			n++
		}
	}
	return n
}

// settledFDs waits for the count to come down to limit: what closes a
// descriptor may still be finishing. It returns the last count.
func settledFDs(limit int) int {
	n := openFDs()
	for end := time.Now().Add(3 * time.Second); n > limit && time.Now().Before(end); n = openFDs() {
		time.Sleep(50 * time.Millisecond)
	}
	return n
}

// Every rule-set file is watched, on macOS with a descriptor for each file
// and folder. Starting the core again must close them: fsnotify before
// 1.10 kept them all, and a Linker that restarts its core for weeks runs
// out.
func TestRestartClosesRuleSetWatchers(t *testing.T) {
	before := openFDs()
	r := startRuleSets(t, 10, nil)
	running := openFDs()
	for range 5 {
		if err := r.c.Start(r.cfg); err != nil {
			t.Fatal(err)
		}
	}
	if n := settledFDs(running); n > running {
		t.Errorf("%d descriptors after 5 restarts, %d before them", n, running)
	}
	if err := r.c.Stop(); err != nil {
		t.Fatal(err)
	}
	if n := settledFDs(before); n > before {
		t.Errorf("%d descriptors after the core stopped, %d before it started", n, before)
	}
}

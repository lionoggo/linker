//go:build darwin || linux

package singbox

import (
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/chenhg5/linker/internal/procstat"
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

// Updating rule sets over and over keeps nothing: not a descriptor, nor
// more than noise of memory. LINKER_RULESET_UPDATES=1000 makes it a longer
// run (50 otherwise).
func TestRuleSetUpdatesKeepNothing(t *testing.T) {
	updates := 50
	if n, err := strconv.Atoi(os.Getenv("LINKER_RULESET_UPDATES")); err == nil {
		updates = n
	}
	const lists = 10
	r := startRuleSets(t, lists, nil)
	var data [2][]byte
	for i := range data {
		rnd := rand.New(rand.NewPCG(uint64(i), 1))
		domains := make([]string, 20000)
		for j := range domains {
			domains[j] = fmt.Sprintf("%x.example%d.com", rnd.Uint64(), rnd.IntN(50))
		}
		data[i] = domainSet(t, domains...)
	}
	round := func(n int) {
		var wg sync.WaitGroup
		for i := range lists {
			wg.Go(func() {
				if err := r.swap(t, i, data[n%2]); err != nil {
					t.Errorf("round %d, list %d: %v", n, i, err)
				}
			})
		}
		wg.Wait()
	}
	live := func() float64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return float64(m.HeapAlloc) / 1e6
	}
	round(0)
	round(1)
	fds, heap := openFDs(), live()
	t.Logf("after %4d updates: %d descriptors, %.2f MB live, %.1f MB footprint", 2*lists, fds, heap, float64(procstat.Self().Memory)/1e6)
	rounds := updates / lists
	for n := 1; n <= rounds; n++ {
		round(n + 1)
		if n%max(rounds/10, 1) == 0 {
			t.Logf("after %4d updates: %d descriptors, %.2f MB live, %.1f MB footprint", (n+2)*lists, openFDs(), live(), float64(procstat.Self().Memory)/1e6)
		}
	}
	if n := settledFDs(fds); n > fds {
		t.Errorf("%d descriptors, %d before %d updates", n, fds, updates)
	}
	if now := live(); now > heap+1 {
		t.Errorf("%.2f MB live, %.2f MB before %d updates", now, heap, updates)
	}
	if left, err := os.ReadDir(r.stage); err != nil || len(left) > 0 {
		t.Errorf("staged files left: %v %v", left, err)
	}
}

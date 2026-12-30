package singbox

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/ruleset"
)

// How long the real core keeps a rule set file open after a change: a new
// copy is renamed over it again and again while the core loads it.
func TestDiagCoreHoldsFile(t *testing.T) {
	for _, size := range []int{1, 1000, 200000} {
		r := startRuleSets(t, 1, nil)
		var refused int
		var longest, probeOpen time.Duration
		for i := range 40 {
			ds := make([]string, size)
			for j := range ds {
				ds[j] = fmt.Sprintf("d%d-%d.example", i, j)
			}
			data := binarySet(t, ruleset.SetRule{Domain: ds})
			tmp := r.paths[0] + ".tmp"
			// Land in the moment the core reads the copy before: its
			// watcher waits 100 ms.
			for range 60 {
				if err := os.WriteFile(tmp, data, 0o600); err != nil {
					t.Fatal(err)
				}
				start := time.Now()
				err := os.Rename(tmp, r.paths[0])
				for err != nil && time.Since(start) < 5*time.Second {
					refused++
					time.Sleep(time.Millisecond)
					err = os.Rename(tmp, r.paths[0])
				}
				if err != nil {
					t.Fatal(err)
				}
				longest = max(longest, time.Since(start))
				time.Sleep(100*time.Millisecond + time.Duration(i%10)*time.Millisecond/2)
				if size > 1000 {
					break
				}
				if refused > 50 {
					break
				}
				if i > 3 {
					break
				}
			}
			_ = probeOpen
		}
		last := fmt.Sprintf("d39-%d.example", size-1)
		end := time.Now().Add(5 * time.Second)
		for !r.matches(t, 0, last) && time.Now().Before(end) {
			time.Sleep(20 * time.Millisecond)
		}
		t.Logf("DIAG real core, %d domains: %d refused renames, longest wait %v, last copy in use %v", size, refused, longest, r.matches(t, 0, last))
	}
}

package dual

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// logRemote is a helper whose log can be read after a cursor.
type logRemote struct {
	fake
	mu    sync.Mutex
	ring  *core.LogRing
	level string
}

func (r *logRemote) Logs(_ context.Context, since int64, level string) ([]core.NumberedLine, int64, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.level = level
	l, n := r.ring.Since(since, level)
	return l, n, r.ring.Boot, nil
}

// restart is a new helper: a new ring, numbered from 1 again.
func (r *logRemote) restart() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ring = core.NewLogRing(100, 1<<20)
}

// In enhanced mode the helper's lines are read and passed on, each once,
// at the level asked; in normal mode they are not read, and lines from
// before enhanced mode are not replayed. After a helper restart its new
// lines are read even when it already logged past the old cursor.
func TestHelperLogsFollowEnhancedMode(t *testing.T) {
	old := LogPollInterval
	LogPollInterval = 10 * time.Millisecond
	defer func() { LogPollInterval = old }()
	remote := &logRemote{ring: core.NewLogRing(100, 1<<20)}
	d := New(&fake{}, remote)
	var mu sync.Mutex
	var got []string
	d.SetLogSink(func(l core.LogLine) {
		mu.Lock()
		got = append(got, l.Text)
		mu.Unlock()
	})
	defer d.SetLogSink(nil)
	d.SetLogLevel("warn")
	waitFor := func(n int) []string {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			mu.Lock()
			out := append([]string(nil), got...)
			mu.Unlock()
			if len(out) >= n || time.Now().After(deadline) {
				time.Sleep(30 * time.Millisecond)
				mu.Lock()
				defer mu.Unlock()
				return append([]string(nil), got...)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	remote.ring.Add(core.LogLine{Time: time.Now(), Level: "error", Text: "while local"})
	time.Sleep(50 * time.Millisecond)
	if g := waitFor(0); len(g) != 0 {
		t.Fatalf("read in normal mode: %v", g)
	}
	time.Sleep(5 * time.Millisecond)
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	remote.mu.Lock()
	remote.ring.Add(core.LogLine{Time: time.Now(), Level: "info", Text: "below warn"})
	remote.ring.Add(core.LogLine{Time: time.Now(), Level: "warn", Text: "in enhanced mode"})
	remote.mu.Unlock()
	if g := waitFor(1); len(g) != 1 || g[0] != "in enhanced mode" {
		t.Fatalf("got %v", g)
	}
	remote.mu.Lock()
	lv := remote.level
	remote.mu.Unlock()
	if lv != "warn" {
		t.Fatalf("asked the helper for %q", lv)
	}
	// A restarted helper that logged more lines than the old cursor.
	remote.restart()
	remote.mu.Lock()
	for _, s := range []string{"new 1", "new 2", "new 3"} {
		remote.ring.Add(core.LogLine{Time: time.Now(), Level: "error", Text: s})
	}
	remote.mu.Unlock()
	if g := waitFor(4); len(g) != 4 || g[3] != "new 3" {
		t.Fatalf("after restart: %v", g)
	}
}

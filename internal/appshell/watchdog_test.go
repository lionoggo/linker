package appshell

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeUI struct {
	queue []func()
}

func (u *fakeUI) post(fn func()) { u.queue = append(u.queue, fn) }
func (u *fakeUI) run() {
	for _, fn := range u.queue {
		fn()
	}
	u.queue = nil
}

func TestWatchdog(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ui := &fakeUI{}
	var reports []time.Duration
	d := &Watchdog{Every: WatchEvery, Limit: WatchLimit, Gap: WatchGap, Post: ui.post,
		Report: func(s time.Duration) { reports = append(reports, s) }, Now: func() time.Time { return now }}
	step := func(n int, answer bool) {
		for i := 0; i < n; i++ {
			d.Tick()
			if answer {
				ui.run()
			}
			now = now.Add(WatchEvery)
		}
	}
	// A thread that answers: no report, one heartbeat at a time.
	step(20, true)
	if len(reports) != 0 {
		t.Fatalf("reports for a working thread: %v", reports)
	}
	// Stuck: one report after the limit, however long it stays stuck,
	// and no pile of heartbeats meanwhile.
	step(30, false)
	if len(reports) != 1 || reports[0] < WatchLimit {
		t.Fatalf("stuck: %v", reports)
	}
	if len(ui.queue) != 1 {
		t.Fatalf("%d heartbeats queued", len(ui.queue))
	}
	// Answers again, then sticks again soon: not reported within the gap.
	ui.run()
	step(1, true)
	step(20, false)
	if len(reports) != 1 {
		t.Fatalf("reported again within the gap: %v", reports)
	}
	// Past the gap a new hang is reported.
	ui.run()
	now = now.Add(WatchGap)
	step(10, false)
	if len(reports) != 2 {
		t.Fatalf("after the gap: %v", reports)
	}
}

func TestWriteHang(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hang.log")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := WriteHang(path, at, 31*time.Second); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	s := string(b)
	if !strings.HasPrefix(s, "=== 2026-01-02T03:04:05Z: the UI thread has not answered for 31s ===\n") || !strings.Contains(s, "goroutine ") || !strings.Contains(s, "TestWriteHang") {
		t.Fatalf("report:\n%.400s", s)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("mode %v", fi.Mode())
	}
	// Past the limit the oldest reports go; the newest stays whole.
	big := strings.Repeat("x", HangLogMax)
	if err := appendHang(path, "=== old ===\n", []byte(big)); err != nil {
		t.Fatal(err)
	}
	if err := appendHang(path, "=== new ===\n", []byte("stacks")); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if len(b) > HangLogMax || !strings.HasSuffix(string(b), "=== new ===\nstacks\n") || strings.Contains(string(b), "2026-01-02") {
		t.Fatalf("after trimming: %d bytes, ends %q", len(b), b[max(0, len(b)-40):])
	}
}

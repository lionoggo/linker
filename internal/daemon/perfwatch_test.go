package daemon

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

const mb = 1 << 20

// series is one sample every perfEvery from t0, the memory mem(i) MB.
func series(t0 time.Time, n int, mem func(i int) uint64) []api.MemoryPoint {
	out := make([]api.MemoryPoint, n)
	for i := range out {
		out[i] = api.MemoryPoint{At: t0.Add(time.Duration(i) * perfEvery), Memory: mem(i) * mb}
	}
	return out
}

func TestJudgeMemory(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	halfHour := int(growWindow/perfEvery) + 1
	steady := func(int) uint64 { return 120 }
	climb := func(i int) uint64 { return 100 + uint64(i)*2 } // +360 MB in 30 min
	cases := []struct {
		name   string
		points []api.MemoryPoint
		quiet  time.Time
		kind   string
		from   uint64
	}{
		{"nothing", nil, time.Time{}, "", 0},
		{"steady", series(t0, halfHour, steady), time.Time{}, "", 0},
		{"climbing", series(t0, halfHour, climb), time.Time{}, "growing", 100 * mb},
		// The garbage collector's saw: 200 to 400 MB at first, never below
		// 401 MB late. Measured from the first part's highest, not lowest.
		{"a saw that settles a little higher", series(t0, halfHour, func(i int) uint64 {
			if i >= halfHour-60 {
				return 401
			}
			return 200 + uint64(i%2)*200
		}), time.Time{}, "", 0},
		{"climbing, not half an hour yet", series(t0, halfHour-10, climb), time.Time{}, "", 0},
		{"climbing since the core started", series(t0, halfHour, climb), t0.Add(time.Minute), "", 0},
		{"too little", series(t0, halfHour, func(i int) uint64 { return 100 + uint64(i)/8 }), time.Time{}, "", 0},
		{"a step that goes back", series(t0, halfHour, func(i int) uint64 {
			if i > 150 && i < 170 {
				return 400
			}
			return 100
		}), time.Time{}, "", 0},
		{"a spike late in the window", series(t0, halfHour, func(i int) uint64 {
			if i == halfHour-5 {
				return 100
			}
			return 100 + uint64(i)*2
		}), time.Time{}, "", 0},
		{"high", series(t0, 3, func(int) uint64 { return 1100 }), time.Time{}, "high", 0},
		{"high once", series(t0, 3, func(i int) uint64 { return 900 + uint64(i%2)*300 }), time.Time{}, "", 0},
	}
	for _, c := range cases {
		kind, from, _ := judgeMemory(c.points, c.quiet)
		if kind != c.kind || from != c.from {
			t.Errorf("%s: %q from %d MB, want %q from %d MB", c.name, kind, from/mb, c.kind, c.from/mb)
		}
	}
}

// An alert is raised once, kept while it holds and dropped after.
func TestPerfWatchAlert(t *testing.T) {
	var w perfWatch
	t0 := time.Unix(1_000_000, 0)
	raised := 0
	for i, p := range series(t0, 6, func(i int) uint64 { return []uint64{100, 1100, 1100, 1100, 1100, 100}[i] }) {
		a := w.add(p)
		if a != nil {
			raised++
			if a.Kind != "high" || i != 3 {
				t.Fatalf("sample %d raised %+v", i, a)
			}
		}
		up, _, _ := w.snapshot(false)
		if (up != nil) != (i == 3 || i == 4) {
			t.Fatalf("sample %d: alert %+v", i, up)
		}
	}
	if raised != 1 {
		t.Fatalf("raised %d times", raised)
	}
	for _, p := range series(t0.Add(time.Hour), perfKeep+5, func(int) uint64 { return 10 }) {
		w.add(p)
	}
	if _, h, _ := w.snapshot(true); len(h) != perfKeep {
		t.Fatalf("kept %d samples", len(h))
	}
}

// Memory hovering at a line raises its alert once, not at every crossing.
func TestPerfWatchHovering(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	var w perfWatch
	raised := 0
	for _, p := range series(t0, 60, func(i int) uint64 { return []uint64{1030, 1050, 1070, 1010}[i%4] }) {
		if w.add(p) != nil {
			raised++
		}
	}
	if raised != 1 {
		t.Fatalf("high raised %d times", raised)
	}
	if w.add(api.MemoryPoint{At: t0.Add(time.Hour), Memory: 800 * mb}); w.alert != nil {
		t.Fatalf("still up: %+v", w.alert)
	}

	// Growing: up after half an hour of climbing; the late part dipping
	// back and forth does not drop it while memory stays above where the
	// window's first part peaked.
	w = perfWatch{}
	raised = 0
	halfHour := int(growWindow/perfEvery) + 1
	for i, p := range series(t0, halfHour+120, func(i int) uint64 {
		if i < halfHour {
			return 100 + uint64(i)*2
		}
		return 300 + uint64(i%2)*200
	}) {
		if a := w.add(p); a != nil {
			raised++
			if a.Kind != "growing" || i < halfHour-5 {
				t.Fatalf("sample %d raised %+v", i, a)
			}
		}
	}
	if raised != 1 || w.alert == nil {
		t.Fatalf("growing raised %d times, up %+v", raised, w.alert)
	}
	if w.add(api.MemoryPoint{At: t0.Add(2 * time.Hour), Memory: 150 * mb}); w.alert != nil {
		t.Fatalf("still up: %+v", w.alert)
	}
}

type startCore struct {
	nopCore
	running bool
	fail    bool
}

func (c *startCore) Running() bool { return c.running }
func (c *startCore) Start([]byte) error {
	if c.fail {
		c.running = false
		return errors.New("bind: address already in use")
	}
	c.running = true
	return nil
}

// Each start of the core is recorded: a first start, a restart, one that
// failed; at most maxCoreStarts are kept.
func TestCoreStartsRecorded(t *testing.T) {
	c := &startCore{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	start := func() error { return s.timeStart(func() error { return s.core.Start(nil) }) }
	_ = start()
	_ = start()
	c.fail = true
	if err := start(); err == nil {
		t.Fatal("no error")
	}
	got := s.Performance(context.Background(), false).CoreStarts
	if len(got) != 3 || got[0].Reload || !got[1].Reload || got[1].Failed || !got[2].Failed || got[0].Enhanced || got[0].At.IsZero() {
		t.Fatalf("starts: %+v", got)
	}
	for range maxCoreStarts {
		_ = start()
	}
	if got := s.Performance(context.Background(), false).CoreStarts; len(got) != maxCoreStarts {
		t.Fatalf("kept %d", len(got))
	}
}

func TestMemText(t *testing.T) {
	for n, want := range map[uint64]string{512 << 10: "512 KB", 812 * mb: "812 MB", 1400 * mb: "1.4 GB"} {
		if got := memText(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

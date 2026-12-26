package daemon

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// slowCore takes long to start, as a reload in enhanced mode does
// (seconds with wintun on Windows), and counts the starts. Status asks
// Running without the service's lock, so the flag is atomic.
type slowCore struct {
	fakeCore
	delay  time.Duration
	starts *atomic.Int32
	up     *atomic.Bool
}

func (c slowCore) Start([]byte) error {
	c.starts.Add(1)
	time.Sleep(c.delay)
	c.up.Store(true)
	return nil
}
func (c slowCore) Stop() error   { c.up.Store(false); return nil }
func (c slowCore) Running() bool { return c.up.Load() }

func newSlowModeService(t *testing.T, delay time.Duration) (*Service, *atomic.Int32) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(groupProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	on, up := true, &atomic.Bool{}
	up.Store(true)
	starts := &atomic.Int32{}
	s, err := New(Config{Home: home, Core: slowCore{fakeCore: fakeCore{on: &on}, delay: delay, starts: starts, up: up}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, starts
}

// Quick clicks on Home's mode control (#88): each SetMode reloaded the
// core while holding the lock, so five clicks queued five reloads and the
// status waited behind all of them until the app showed its reconnect
// screen. Now a newer choice replaces the waiting ones: at most the
// running reload and one more, the last choice wins, and the status
// waits for no queued reload.
func TestSetModeCoalescesQuickClicks(t *testing.T) {
	const reload = 300 * time.Millisecond
	s, starts := newSlowModeService(t, reload)
	modes := []string{profile.ModeGlobal, profile.ModeDirect, profile.ModeGlobal, profile.ModeDirect, profile.ModeGlobal}
	var wg sync.WaitGroup
	results := make([]api.Change, len(modes))
	errs := make([]error, len(modes))
	for i, m := range modes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = s.SetMode(api.ModeRequest{Mode: m})
		}()
		time.Sleep(20 * time.Millisecond) // clicks a moment apart, in order
	}
	t0 := time.Now()
	st := s.Status()
	took := time.Since(t0)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("click %d: %v", i, err)
		}
	}
	if n := starts.Load(); n > 2 {
		t.Errorf("%d reloads for %d clicks, want at most 2", n, len(modes))
	}
	if s.prof.Mode != profile.ModeGlobal {
		t.Errorf("mode %q, want the last choice (global)", s.prof.Mode)
	}
	// The status waits at most for the reload running when it asked.
	if took > 2*reload {
		t.Errorf("status took %v behind queued reloads (one takes %v)", took, reload)
	}
	if st.Mode == "" {
		t.Errorf("status: %+v", st)
	}
	// Every click gets an answer; the last says what was applied.
	if last := results[len(results)-1]; !last.Applied || last.SummaryArgs["mode"] != profile.ModeGlobal {
		t.Errorf("last click: %+v", last)
	}
}

// The mode already in effect is not applied again: no reload.
func TestSetModeSameModeNoReload(t *testing.T) {
	s, starts := newSlowModeService(t, 0)
	if _, err := s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal}); err != nil {
		t.Fatal(err)
	}
	before := starts.Load()
	ch, err := s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal})
	if err != nil {
		t.Fatal(err)
	}
	if starts.Load() != before || ch.Changed || !ch.Applied || ch.Reloaded {
		t.Fatalf("same mode: %+v, starts %d -> %d", ch, before, starts.Load())
	}
}

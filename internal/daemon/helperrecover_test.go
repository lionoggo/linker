package daemon

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/profile"
)

// restartingHelper is the Linker Helper's core that can restart (losing
// its core), be away, and fail starts.
type restartingHelper struct {
	atomicCore
	away   *atomic.Bool  // not answering (between processes)
	fail   *atomic.Int32 // starts left to fail
	starts *atomic.Int32
}

func (h restartingHelper) Ping(context.Context) error {
	if h.away.Load() {
		return errors.New("dial unix: connect: connection refused")
	}
	return nil
}

func (h restartingHelper) Running() bool { return !h.away.Load() && h.on.Load() }

func (h restartingHelper) Start(cfg []byte) error {
	h.starts.Add(1)
	if h.fail.Load() > 0 {
		h.fail.Add(-1)
		return errors.New("tun: permission denied")
	}
	return h.atomicCore.Start(cfg)
}

// restart is the Helper exiting and launchd starting it again: no core.
func (h restartingHelper) restart() { h.on.Store(false) }

type recoverFixture struct {
	s      *Service
	h      restartingHelper
	local  *atomic.Bool
	now    time.Time
	events func(code string) int
}

func newRecoverFixture(t *testing.T) *recoverFixture {
	t.Helper()
	var on, away, local atomic.Bool
	var fail, starts atomic.Int32
	h := restartingHelper{atomicCore: atomicCore{on: &on}, away: &away, fail: &fail, starts: &starts}
	s, err := New(Config{Home: t.TempDir(), Core: dual.New(atomicCore{on: &local}, h), SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.prof.TUN = true
	s.mu.Unlock()
	if _, err := s.Start(api.StartRequest{}); err != nil || !on.Load() {
		t.Fatalf("start in the Helper: %v", err)
	}
	f := &recoverFixture{s: s, h: h, local: &local, now: time.Now()}
	f.events = func(code string) int {
		n := 0
		for _, e := range s.Events(300).Events {
			if e.Code == code {
				n++
			}
		}
		return n
	}
	return f
}

// look is one WatchHelper tick, at+d after the last.
func (f *recoverFixture) look(d time.Duration, woke bool) {
	f.now = f.now.Add(d)
	f.s.checkHelper(context.Background(), woke, f.now)
}

func (f *recoverFixture) recovery() *api.HelperRecovery {
	f.s.mu.Lock()
	defer f.s.mu.Unlock()
	return f.s.hrec.status(f.s.core.Running())
}

// The Helper restarts (away a moment, then up with no core): Linker waits
// while it is away, then starts the core again in it, once, and says so.
func TestHelperRestartReconnects(t *testing.T) {
	f := newRecoverFixture(t)
	f.look(5*time.Second, false) // running: nothing to do
	if f.h.starts.Load() != 1 || f.recovery() != nil {
		t.Fatalf("while running: %d starts, %+v", f.h.starts.Load(), f.recovery())
	}
	f.h.restart()
	f.h.away.Store(true)
	f.look(5*time.Second, false)
	if r := f.recovery(); r == nil || r.State != "reconnecting" || f.h.starts.Load() != 1 {
		t.Fatalf("Helper away: %+v, %d starts", r, f.h.starts.Load())
	}
	if st := f.s.Status(); st.HelperRecovery == nil || st.HelperRecovery.State != "reconnecting" {
		t.Fatalf("status while away: %+v", st.HelperRecovery)
	}
	f.h.away.Store(false) // launchd started it again, with no core
	f.look(5*time.Second, false)
	if !f.h.on.Load() || f.h.starts.Load() != 2 || f.local.Load() || f.recovery() != nil {
		t.Fatalf("reconnect: helper %v local %v starts %d, %+v", f.h.on.Load(), f.local.Load(), f.h.starts.Load(), f.recovery())
	}
	if f.events(api.EvHelperRecovered) != 1 || f.s.Status().HelperRecovery != nil {
		t.Fatalf("recovered events %d, status %+v", f.events(api.EvHelperRecovered), f.s.Status().HelperRecovery)
	}
	f.look(5*time.Second, false)
	if f.h.starts.Load() != 2 {
		t.Fatal("started again while running")
	}
}

// Failed starts back off, then Linker gives up and says why; a wake tries
// again at once, and Connect clears it.
func TestHelperRestartBacksOffGivesUpAndRetriesOnWake(t *testing.T) {
	f := newRecoverFixture(t)
	f.h.fail.Store(100)
	f.h.restart()
	f.look(5*time.Second, false) // try 1 fails
	if f.h.starts.Load() != 2 {
		t.Fatalf("first try: %d starts", f.h.starts.Load())
	}
	f.look(time.Second, false) // within the pause: no try
	if f.h.starts.Load() != 2 {
		t.Fatal("tried again within the pause")
	}
	for i := 0; i < 10; i++ {
		f.look(time.Minute, false)
	}
	if got := f.h.starts.Load() - 1; got != helperRecoverTries {
		t.Fatalf("%d tries, want %d", got, helperRecoverTries)
	}
	r := f.recovery()
	if r == nil || r.State != "failed" || r.Error == "" || f.events(api.EvHelperGaveUp) != 1 {
		t.Fatalf("gave up: %+v, events %d", r, f.events(api.EvHelperGaveUp))
	}
	f.look(time.Hour, false)
	if f.h.starts.Load()-1 != helperRecoverTries {
		t.Fatal("tried after giving up")
	}
	// The computer wakes: one more round, at once.
	f.h.fail.Store(0)
	f.look(5*time.Second, true)
	if !f.h.on.Load() || f.recovery() != nil || f.events(api.EvHelperRecovered) != 1 {
		t.Fatalf("after wake: helper %v, %+v", f.h.on.Load(), f.recovery())
	}
}

// A stop the person made, and a switch out of the Helper, are never
// undone; a Helper that never ran the core since Linker started is left
// to the start that said why.
func TestHelperRestartRespectsStopAndSwitch(t *testing.T) {
	f := newRecoverFixture(t)
	if _, err := f.s.Stop(); err != nil {
		t.Fatal(err)
	}
	f.look(5*time.Second, false)
	f.look(5*time.Second, true)
	if f.h.on.Load() || f.h.starts.Load() != 1 || f.recovery() != nil {
		t.Fatalf("after stop: helper %v, %d starts, %+v", f.h.on.Load(), f.h.starts.Load(), f.recovery())
	}

	// Enhanced mode off and Linker started again: the core runs in Linker
	// (while it ran, it stayed in the Helper; see wantRemote).
	g := newRecoverFixture(t)
	if _, err := g.s.Stop(); err != nil {
		t.Fatal(err)
	}
	g.s.mu.Lock()
	g.s.prof.TUN = false
	g.s.mu.Unlock()
	if _, err := g.s.Start(api.StartRequest{}); err != nil || !g.local.Load() {
		t.Fatalf("restart in Linker: %v", err)
	}
	g.h.restart()
	g.look(5*time.Second, false)
	if g.h.starts.Load() != 1 || g.recovery() != nil {
		t.Fatalf("local core: helper starts %d, %+v", g.h.starts.Load(), g.recovery())
	}

	// A start of the person's own that failed said why: it is not
	// repeated behind their back.
	h := newRecoverFixture(t)
	h.h.restart()
	h.h.fail.Store(1)
	if _, err := h.s.Start(api.StartRequest{}); err == nil {
		t.Fatal("the failing start worked")
	}
	h.look(5*time.Second, false)
	h.look(5*time.Second, true)
	if h.h.starts.Load() != 2 || h.recovery() != nil {
		t.Fatalf("after a failed start: %d starts, %+v", h.h.starts.Load(), h.recovery())
	}
}

// WatchHelper notices a wake by the wall clock jumping.
func TestWatchHelperLooksAndStops(t *testing.T) {
	old := helperRecoverEvery
	helperRecoverEvery = 20 * time.Millisecond
	defer func() { helperRecoverEvery = old }()
	f := newRecoverFixture(t)
	f.h.restart()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.s.WatchHelper(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for !f.h.on.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if !f.h.on.Load() {
		t.Fatal("WatchHelper did not reconnect")
	}
}

// namedHelperFixture is Linker on in enhanced mode with named DNS, its core
// in a Linker Helper.
func namedHelperFixture(t *testing.T) (*Service, *namedTestCore) {
	t.Helper()
	helper := &namedTestCore{supported: true}
	s, err := New(Config{Home: t.TempDir(), Core: dual.New(&namedTestCore{}, helper), SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.TUN = true
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || !helper.running {
		t.Fatalf("start in the Helper: %v", err)
	}
	s.bg.wg.Wait()
	return s, helper
}

// A core Linker stopped on purpose stays stopped: the watchers leave it
// alone when named DNS could not be reloaded, also after the computer woke
// and once the core would start. A core lost for another reason comes back.
func TestWatchersLeaveACoreStoppedOnPurpose(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	look := func(s *Service) {
		for i := range 4 {
			now = now.Add(time.Hour)
			s.checkHelper(ctx, i%2 == 1, now)
		}
	}
	// The fixture core has no port to answer on, so the watchdog would
	// reload it as soon as it runs: only for cores that must stay stopped.
	watchdog := func(s *Service) {
		for range 2 * watchdogMisses {
			now = now.Add(time.Hour)
			s.checkCore(ctx, now)
		}
	}

	t.Run("named DNS not reloaded", func(t *testing.T) {
		s, helper := namedHelperFixture(t)
		helper.startErr = errors.New("fixture rejected the configuration")
		policies := []profile.DNSPolicy{{Match: "other.test", Resolver: "work"}}
		if _, err := s.PatchSettings(api.SettingsPatch{DNSPolicy: &policies}); err == nil || helper.running || !s.dnsReloadSuspended {
			t.Fatalf("fixture: %v, running %t", err, helper.running)
		}
		helper.startErr = nil
		starts := helper.starts
		look(s)
		watchdog(s)
		if helper.starts != starts || helper.running || s.Status().HelperRecovery != nil {
			t.Fatalf("a watcher started it again: %d starts, %+v", helper.starts-starts, s.Status().HelperRecovery)
		}
		// Turned on again by the person: it runs, and is watched again.
		if _, err := s.Start(api.StartRequest{}); err != nil || !helper.running {
			t.Fatalf("start: %v", err)
		}
		s.bg.wg.Wait()
		starts, helper.running = helper.starts, false
		look(s)
		if !helper.running || helper.starts != starts+1 {
			t.Fatalf("a lost core did not come back: %d starts", helper.starts-starts)
		}
	})

	t.Run("quitting", func(t *testing.T) {
		f := newRecoverFixture(t)
		if err := f.s.PrepareQuit(); err != nil {
			t.Fatal(err)
		}
		starts := f.h.starts.Load()
		f.look(time.Hour, false)
		f.look(time.Hour, true)
		watchdog(f.s)
		if f.h.on.Load() || f.h.starts.Load() != starts || f.recovery() != nil {
			t.Fatalf("started again while quitting: %d starts, %+v", f.h.starts.Load()-starts, f.recovery())
		}
	})

	t.Run("lost", func(t *testing.T) {
		s, helper := namedHelperFixture(t)
		starts := helper.starts
		helper.running = false // the Helper restarted
		look(s)
		if !helper.running || helper.starts != starts+1 || s.dnsReloadSuspended {
			t.Fatalf("not reconnected: %d starts, suspended %t", helper.starts-starts, s.dnsReloadSuspended)
		}
	})
}

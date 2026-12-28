package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/power"
)

type testPowerLease struct {
	done chan struct{}
	once sync.Once
}

func (l *testPowerLease) Done() <-chan struct{} { return l.done }
func (l *testPowerLease) Close() error          { l.once.Do(func() { close(l.done) }); return nil }

type powerTestCore struct {
	fakeCore
	on       atomic.Bool
	identity atomic.Value
	report   atomic.Pointer[power.LidState]
	keep     func(context.Context) (core.GatewayLidLease, error)
}

func (c *powerTestCore) Running() bool                    { return c.on.Load() }
func (c *powerTestCore) Start([]byte) error               { c.on.Store(true); return nil }
func (c *powerTestCore) Stop() error                      { c.on.Store(false); return nil }
func (c *powerTestCore) UseRemote(bool) error             { return nil }
func (c *powerTestCore) Remoted() bool                    { return true }
func (c *powerTestCore) HelperReady(context.Context) bool { return true }
func (c *powerTestCore) GatewayPowerHealth(context.Context) (core.GatewayPowerHealth, error) {
	id, _ := c.identity.Load().(string)
	return core.GatewayPowerHealth{Running: c.Running(), Identity: id}, nil
}
func (c *powerTestCore) KeepGatewayLid(ctx context.Context) (core.GatewayLidLease, error) {
	if c.keep == nil {
		return nil, core.ErrHelperTooOld
	}
	return c.keep(ctx)
}
func powerService(t *testing.T) (*Service, *powerTestCore) {
	c := new(powerTestCore)
	c.on.Store(true)
	c.identity.Store("helper-v1")
	s := gatewayService(t, c)
	s.prof.TUN, s.st.LANGateway = true, true
	s.lanGW.started = true
	s.lanGW.forwarding = core.ForwardingOn
	return s, c
}
func waitPowerDone(t *testing.T, l power.Lease) {
	t.Helper()
	select {
	case <-l.Done():
	case <-time.After(time.Second):
		t.Fatal("power lease not released")
	}
}
func TestGatewayPowerLifecycleAndDryRun(t *testing.T) {
	s, c := powerService(t)
	var leases []*testPowerLease
	s.gatewayPower.acquireIdle = func() (power.Lease, error) {
		l := &testPowerLease{done: make(chan struct{})}
		leases = append(leases, l)
		return l, nil
	}
	yes := true
	ch, err := s.SetGatewayPower(api.GatewayPowerSet{KeepAwake: &yes, DryRun: true})
	if err != nil || !ch.Changed || s.st.GatewayKeepAwake || len(leases) != 0 {
		t.Fatal("dry run applied")
	}
	_, _ = s.SetGatewayPower(api.GatewayPowerSet{KeepAwake: &yes})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := new(powerWorker)
	w.step(ctx, s)
	if len(leases) != 1 || !gatewayStatus(s).KeepAwake.Held {
		t.Fatal("active gateway not held")
	}
	// Lifecycle callbacks cancel an epoch without waiting for OS/Helper I/O.
	if _, err = s.Stop(); err != nil {
		t.Fatal(err)
	}
	waitPowerDone(t, leases[0])
	w.step(ctx, s)
	if gatewayStatus(s).KeepAwake.Held {
		t.Fatal("stopped core still reported held")
	}
	c.on.Store(true)
	s.lanGW.started = true
	s.lanGW.forwarding = core.ForwardingOn
	s.mu.Lock()
	s.syncGatewayPowerLocked()
	s.mu.Unlock()
	w.step(ctx, s)
	if len(leases) != 2 {
		t.Fatal("restarted gateway not held")
	}
	s.mu.Lock()
	s.st.HelperCore = true
	s.mu.Unlock()
	s.Shutdown()
	waitPowerDone(t, leases[1])
	w.retireAll()
	w.releaseRetired(true)
}
func TestGatewayPowerBackoff(t *testing.T) {
	s, _ := powerService(t)
	s.st.GatewayKeepAwake = true
	tries := 0
	s.gatewayPower.acquireIdle = func() (power.Lease, error) { tries++; return nil, power.ErrUnsupported }
	now := time.Unix(100, 0)
	w := &powerWorker{now: func() time.Time { return now }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.step(ctx, s)
	if tries != 1 {
		t.Fatal(tries)
	}
	for _, seconds := range []int64{1, 4} {
		now = time.Unix(100+seconds, 0)
		w.step(ctx, s)
	}
	if tries != 1 {
		t.Fatal("retry before 5 seconds")
	}
	now = time.Unix(105, 0)
	w.step(ctx, s)
	if tries != 2 {
		t.Fatal(tries)
	}
	now = time.Unix(114, 0)
	w.step(ctx, s)
	if tries != 2 {
		t.Fatal("retry before 10-second backoff")
	}
	now = time.Unix(115, 0)
	w.step(ctx, s)
	if tries != 3 {
		t.Fatal(tries)
	}
	var r powerRetry
	for i := 0; i < 20; i++ {
		r.fail(now)
		if r.next.Sub(now) > 5*time.Minute {
			t.Fatal("unbounded backoff")
		}
	}
	no := false
	_, _ = s.SetGatewayPower(api.GatewayPowerSet{KeepAwake: &no})
	w.step(ctx, s)
	yes := true
	_, _ = s.SetGatewayPower(api.GatewayPowerSet{KeepAwake: &yes})
	w.step(ctx, s)
	if tries != 4 {
		t.Fatal("setting change did not reset backoff")
	}
}
func TestGatewayPowerOldHelperOnlyRetriedAfterChange(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS lid control")
	}
	s, c := powerService(t)
	s.st.GatewayKeepLidAwake = true
	tries := 0
	c.keep = func(context.Context) (core.GatewayLidLease, error) { tries++; return nil, core.ErrHelperTooOld }
	now := time.Unix(100, 0)
	w := &powerWorker{now: func() time.Time { return now }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 10; i++ {
		w.step(ctx, s)
		now = now.Add(time.Minute)
	}
	if tries != 1 {
		t.Fatal("outdated Helper repeatedly asked", tries)
	}
	no, yes := false, true
	_, _ = s.SetGatewayPower(api.GatewayPowerSet{KeepLidAwake: &no})
	w.step(ctx, s)
	_, _ = s.SetGatewayPower(api.GatewayPowerSet{KeepLidAwake: &yes})
	w.step(ctx, s)
	if tries != 1 {
		t.Fatal("setting toggle retried unchanged old Helper")
	}
	c.identity.Store("helper-v2")
	now = now.Add(time.Minute)
	w.step(ctx, s)
	if tries != 2 {
		t.Fatal("changed Helper not retried")
	}
}
func watchPower(t *testing.T, s *Service) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.WatchGatewayPower(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(7 * time.Second):
			t.Error("power worker did not finish")
		}
	})
	return cancel
}
func assertPowerAPIFast(t *testing.T, s *Service) {
	t.Helper()
	srv := httptest.NewServer(Handler(s, "fixture"))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/status", nil)
	req.Header.Set("Authorization", "Bearer fixture")
	client := &http.Client{Timeout: 300 * time.Millisecond}
	start := time.Now()
	r, err := client.Do(req)
	if err != nil {
		t.Fatal("status blocked by sleep Helper", err)
	}
	r.Body.Close()
	if r.StatusCode != 200 || time.Since(start) > 300*time.Millisecond {
		t.Fatal("status not responsive", r.StatusCode)
	}
}
func TestGatewayPowerHungAcquireDoesNotBlockAPIOrStop(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS lid control")
	}
	s, c := powerService(t)
	started := make(chan struct{})
	var once sync.Once
	c.keep = func(ctx context.Context) (core.GatewayLidLease, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.st.GatewayKeepLidAwake = true
	watchPower(t, s)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("acquire did not begin")
	}
	assertPowerAPIFast(t, s)
	begin := time.Now()
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) > 300*time.Millisecond {
		t.Fatal("stop waited for sleep Helper")
	}
	assertPowerAPIFast(t, s)
}

type hungReleaseLease struct {
	testPowerLease
	release <-chan struct{}
}

func (l *hungReleaseLease) State() power.LidState { return power.LidState{Held: true} }
func (l *hungReleaseLease) Close() error          { <-l.release; return l.testPowerLease.Close() }
func TestGatewayPowerHungReleaseDoesNotBlockAPIOrStop(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS lid control")
	}
	s, c := powerService(t)
	release := make(chan struct{})
	defer close(release)
	l := &hungReleaseLease{testPowerLease: testPowerLease{done: make(chan struct{})}, release: release}
	acquired := make(chan struct{})
	var once sync.Once
	c.keep = func(context.Context) (core.GatewayLidLease, error) {
		once.Do(func() { close(acquired) })
		return l, nil
	}
	s.st.GatewayKeepLidAwake = true
	watchPower(t, s)
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("acquire did not begin")
	}
	begin := time.Now()
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) > 300*time.Millisecond {
		t.Fatal("stop waited for release acknowledgement")
	}
	assertPowerAPIFast(t, s)
}
func TestGatewayPowerHealthFailureBacksOff(t *testing.T) {
	// Independent retry machinery is shared by health/acquire/release. A
	// failure cannot cause a one-second retry loop, including after 5 minutes.
	var r powerRetry
	now := time.Unix(0, 0)
	for i, want := range []time.Duration{5, 10, 20, 40, 80, 160, 300, 300} {
		r.fail(now)
		if r.next.Sub(now) != want*time.Second {
			t.Fatalf("attempt %d: %v", i, r.next.Sub(now))
		}
		now = r.next
	}
}

func (c *powerTestCore) GatewaySleepState() power.LidState {
	if st := c.report.Load(); st != nil {
		return *st
	}
	return power.LidState{}
}
func TestGatewayPowerRecoveryReportVisibleWhenPreferenceOff(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS lid report")
	}
	s, c := powerService(t)
	for _, reason := range []string{"restore_failed", "recovery_unknown"} {
		c.report.Store(&power.LidState{Held: reason == "restore_failed", Reason: reason, Detail: "fixture recovery notice"})
		s.mu.Lock()
		_, st := s.gatewayPowerStatusLocked()
		s.mu.Unlock()
		if st.Enabled || st.Reason != reason {
			t.Fatalf("recovery problem hidden by off preference: %+v", st)
		}
	}
}

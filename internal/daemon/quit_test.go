package daemon

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

type quitCore struct {
	atomicCore
	stops        int
	fail         bool
	stopStarted  chan struct{}
	stopRelease  chan struct{}
	startStarted chan struct{}
	startRelease chan struct{}
}

func (c *quitCore) Start(config []byte) error {
	if c.startStarted != nil {
		close(c.startStarted)
		<-c.startRelease
	}
	return c.atomicCore.Start(config)
}

func (c *quitCore) Stop() error {
	c.stops++
	if c.stopStarted != nil {
		close(c.stopStarted)
		<-c.stopRelease
	}
	if c.fail {
		return errors.New("DNS restoration failed")
	}
	return c.atomicCore.Stop()
}

type quitProxy struct {
	nopProxy
	on, fail            bool
	installed, disabled string
	enableErr           bool
}

func (p *quitProxy) Enable(host string, port int) error {
	p.on = true
	p.installed = net.JoinHostPort(host, strconv.Itoa(port))
	if p.enableErr {
		return errors.New("new proxy write failed")
	}
	return nil
}
func (p *quitProxy) DisableOwned(host string, port int) error {
	p.disabled = net.JoinHostPort(host, strconv.Itoa(port))
	if p.fail {
		return errors.New("proxy restoration failed")
	}
	p.on = false
	return nil
}

func quitService(t *testing.T) (*Service, *quitCore, *quitProxy) {
	t.Helper()
	var on atomic.Bool
	c := &quitCore{atomicCore: atomicCore{on: &on}}
	p := &quitProxy{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: p})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	s.bg.wg.Wait()
	return s, c, p
}

func TestPrepareQuitWaitsForRecoveryAndPreservesNextLaunch(t *testing.T) {
	s, c, p := quitService(t)
	installed := p.installed
	s.mu.Lock()
	s.prof.Listen = "127.0.0.1:6550"
	s.mu.Unlock()
	if err := s.PrepareQuit(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || p.on || p.disabled != installed || !s.st.Running || !s.st.ResumeSystemProxy {
		t.Fatal("quit lost recovery or next-launch intent")
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	if c.stops != 1 {
		t.Fatalf("shutdown repeated prepared stop: %d", c.stops)
	}
}

func TestFailedProxyRecoveryDoesNotStopCore(t *testing.T) {
	s, c, p := quitService(t)
	p.fail = true
	if err := s.PrepareQuit(); err == nil {
		t.Fatal("proxy failure lost")
	}
	if !c.Running() || c.stops != 0 || (s.quitNet == quitNetPrepared) {
		t.Fatal("failed recovery stopped core or prepared quit")
	}
	p.fail = false
	if err := s.PrepareQuit(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || p.on || !s.st.ResumeSystemProxy {
		t.Fatal("retry did not finish")
	}
}

func TestFailedCoreRecoveryKeepsRetryAndProxyIntent(t *testing.T) {
	s, c, _ := quitService(t)
	c.fail = true
	if err := s.PrepareQuit(); err == nil {
		t.Fatal("core recovery failure lost")
	}
	if !c.Running() || (s.quitNet == quitNetPrepared) || !s.st.Running {
		t.Fatal("failed recovery marked core stopped")
	}
	c.fail = false
	if err := s.PrepareQuit(); err != nil {
		t.Fatal(err)
	}
	if !s.st.ResumeSystemProxy {
		t.Fatal("retry lost original proxy intent")
	}
}

func TestShutdownReturnsRecoveryError(t *testing.T) {
	s, c, _ := quitService(t)
	c.fail = true
	if err := s.Shutdown(); err == nil {
		t.Fatal("shutdown swallowed recovery failure")
	}
	if !c.Running() {
		t.Fatal("failed shutdown stopped provider")
	}
}

func TestPreparedQuitRejectsAQueuedCoreStart(t *testing.T) {
	s, c, _ := quitService(t)
	c.stopStarted, c.stopRelease = make(chan struct{}), make(chan struct{})
	quitDone := make(chan error, 1)
	go func() { quitDone <- s.PrepareQuit() }()
	select {
	case <-c.stopStarted:
	case <-time.After(time.Second):
		t.Fatal("stop did not start")
	}
	startDone := make(chan error, 1)
	go func() { _, err := s.Start(api.StartRequest{}); startDone <- err }()
	close(c.stopRelease)
	if err := <-quitDone; err != nil {
		t.Fatal(err)
	}
	if err := <-startDone; err == nil {
		t.Fatal("core restarted after successful quit preparation")
	}
	if c.Running() {
		t.Fatal("queued start left a core behind")
	}
}

func TestProxyRetargetCleansOldOwnershipBeforeNewWrites(t *testing.T) {
	s, _, p := quitService(t)
	old := s.st.SystemProxyServer
	s.mu.Lock()
	s.prof.Listen = "127.0.0.1:6550"
	s.mu.Unlock()
	p.fail = true
	s.proxyMu.Lock()
	err := s.enableSystemProxy()
	s.proxyMu.Unlock()
	if err == nil || s.st.SystemProxyServer != old || p.installed != old {
		t.Fatal("failed old recovery lost ownership or enabled a new proxy")
	}
	p.fail = false
	p.enableErr = true
	s.proxyMu.Lock()
	err = s.enableSystemProxy()
	s.proxyMu.Unlock()
	if err == nil || p.disabled != old || s.st.SystemProxyServer != "127.0.0.1:6550" {
		t.Fatal("partial new write lost its new ownership")
	}
	p.enableErr = false
	if _, err = s.Stop(); err != nil {
		t.Fatal(err)
	}
	if p.disabled != "127.0.0.1:6550" || p.on {
		t.Fatal("partial retarget was not cleaned")
	}
}

func TestProxyJournalFailurePreventsOSWrites(t *testing.T) {
	var on atomic.Bool
	p := &quitProxy{}
	s, err := New(Config{Home: t.TempDir(), Core: atomicCore{on: &on}, SystemProxy: p})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.saveState()
	s.mu.Unlock()
	before, err := os.ReadFile(s.statePath())
	if err != nil {
		t.Fatal(err)
	}
	held := s.home + "-held"
	if err = os.Rename(s.home, held); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.home, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(s.home); os.Rename(held, s.home) })
	s.proxyMu.Lock()
	err = s.enableSystemProxy()
	s.proxyMu.Unlock()
	if err == nil || p.installed != "" || s.st.SystemProxy {
		t.Fatal("OS write followed a failed ownership journal")
	}
	after, err := os.ReadFile(filepath.Join(held, "state.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("old journal was damaged")
	}
}

func TestRestartTimeoutCancelsLateRecovery(t *testing.T) {
	s, c, p := quitService(t)
	c.stopStarted, c.stopRelease = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- s.prepareRestartForApp(20 * time.Millisecond) }()
	select {
	case <-c.stopStarted:
	case <-time.After(time.Second):
		t.Fatal("restart did not prepare recovery")
	}
	if err := <-done; err == nil {
		t.Fatal("stuck restart preparation was accepted")
	}
	if err := s.PrepareRestartForApp(); err == nil {
		t.Fatal("accepted a second restart while late cancellation was pending")
	}
	if err := s.PrepareQuit(); err == nil {
		t.Fatal("accepted normal quit while late cancellation was pending")
	}
	close(c.stopRelease)
	deadline := time.Now().Add(time.Second)
	restored := false
	for time.Now().Before(deadline) {
		s.proxyMu.Lock()
		s.mu.Lock()
		restored = c.Running() && p.on && !(s.quitNet == quitNetPrepared)
		s.mu.Unlock()
		s.proxyMu.Unlock()
		if restored {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !restored {
		t.Fatal("late preparation left retained app stopped")
	}
	s.bg.wg.Wait()
}

func TestCancelRestartReportsProxyRecoveryFailure(t *testing.T) {
	s, c, p := quitService(t)
	s.setLifecycle(lifeRestarting)
	if err := s.prepareQuitNetwork(); err != nil {
		t.Fatal(err)
	}
	p.enableErr = true
	if err := s.CancelRestart(); err == nil {
		t.Fatal("proxy recovery warning was reported as successful cancellation")
	}
	if !c.Running() || s.restartInProgress() {
		t.Fatal("cancel did not finish restoring the core and release its marker")
	}
	s.bg.wg.Wait()
}

func TestRestartDeadlineIncludesFailedPreparationCancellation(t *testing.T) {
	s, c, p := quitService(t)
	held := s.home + "-held"
	if err := os.Rename(s.home, held); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.home, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	c.startStarted, c.startRelease = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- s.prepareRestartForApp(20 * time.Millisecond) }()
	select {
	case <-c.startStarted:
	case <-time.After(time.Second):
		t.Fatal("cancellation did not start")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("slow cancellation accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation escaped restart deadline")
	}
	if !s.restartInProgress() {
		t.Fatal("cancellation released marker early")
	}
	os.Remove(s.home)
	if err := os.Rename(held, s.home); err != nil {
		t.Fatal(err)
	}
	close(c.startRelease)
	deadline := time.Now().Add(time.Second)
	for s.restartInProgress() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	s.proxyMu.Lock()
	alive := c.Running() && p.on
	s.proxyMu.Unlock()
	if !alive || s.restartInProgress() {
		t.Fatal("late cancellation did not complete exactly once")
	}
	s.bg.wg.Wait()
}

// A failed core stop after the proxy was turned off must not leave the
// person with neither: the proxy points at the still running core again.
func TestFailedCoreStopTurnsTheProxyBackOn(t *testing.T) {
	s, c, p := quitService(t)
	c.fail = true
	if err := s.PrepareQuit(); err == nil {
		t.Fatal("core recovery failure lost")
	}
	if !c.Running() || !p.on || !s.st.SystemProxy {
		t.Fatalf("core running %t, proxy on %t, owned %t", c.Running(), p.on, s.st.SystemProxy)
	}
}

// Quit Anyway and a session ending go through Shutdown: the core stops even
// when the system proxy cannot be restored.
func TestShutdownStopsTheCoreWhenProxyRecoveryFails(t *testing.T) {
	s, c, p := quitService(t)
	p.fail = true
	if err := s.Shutdown(); err == nil {
		t.Fatal("proxy failure not reported")
	}
	if c.Running() || c.stops != 1 {
		t.Fatalf("forced stop left the core running (stops %d)", c.stops)
	}
	if !s.st.Running || !s.st.ResumeSystemProxy {
		t.Fatal("next-launch intent lost")
	}
}

// A plain stop keeps the core when the proxy cannot be restored; a forced
// stop does not.
func TestForceStopIgnoresProxyRecoveryFailure(t *testing.T) {
	s, c, p := quitService(t)
	p.fail = true
	if _, err := s.Stop(); err == nil || !c.Running() {
		t.Fatal("plain stop did not keep the core")
	}
	if _, err := s.ForceStop(); err == nil || c.Running() {
		t.Fatalf("forced stop: err %v, running %t", err, c.Running())
	}
}

// Restart is the way out of a stuck daemon: with the profile lock held it
// goes ahead unprepared instead of waiting, and cancelling it leaves the
// stuck state alone.
func TestRestartProceedsWhenTheDaemonIsStuck(t *testing.T) {
	s, c, _ := quitService(t)
	old := restartProbe
	restartProbe = 50 * time.Millisecond
	defer func() { restartProbe = old }()
	s.mu.Lock()
	done := make(chan error, 1)
	go func() { done <- s.prepareRestartForApp(time.Second) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stuck daemon blocked the restart: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("restart waited on the stuck daemon")
	}
	if !s.restartInProgress() {
		t.Fatal("restart not marked")
	}
	if err := s.CancelRestart(); err != nil {
		t.Fatal(err)
	}
	s.mu.Unlock()
	if s.restartInProgress() || !c.Running() || c.stops != 0 {
		t.Fatal("cancelling an unprepared restart touched the core")
	}
}

func TestLifecyclePhasesRejectOverlaps(t *testing.T) {
	s, _, _ := quitService(t)
	s.setLifecycle(lifeQuitting)
	if err := s.PrepareRestartForApp(); err == nil {
		t.Fatal("restart accepted during quit")
	}
	if err := s.CancelRestart(); err == nil {
		t.Fatal("cancel accepted during quit")
	}
	s.setLifecycle(lifeCancelling)
	if err := s.PrepareQuit(); err == nil {
		t.Fatal("quit accepted during cancellation")
	}
	s.setLifecycle(lifeRunning)
}

type foreignProxy struct {
	quitProxy
	server string
}

func (p *foreignProxy) Get() (sysproxy.Status, error) {
	return sysproxy.Status{Enabled: true, Server: p.server}, nil
}

// The system proxy reads as Linker's only while it points at Linker's own
// endpoint; another app that took it over owns it.
func TestStatusOwnedNeedsLinkersEndpoint(t *testing.T) {
	var on atomic.Bool
	p := &foreignProxy{}
	s, err := New(Config{Home: t.TempDir(), Core: &quitCore{atomicCore: atomicCore{on: &on}}, SystemProxy: p})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	p.server = s.st.SystemProxyServer
	if st := s.Status(); st.SystemProxy == nil || !st.SystemProxy.Owned {
		t.Fatalf("Linker's endpoint not owned: %+v", st.SystemProxy)
	}
	s.forgetSystemProxy()
	// Not 127.0.0.1:7890: that is Linker's own default listener, which the
	// test daemon gets whenever the port is free (as on CI).
	p.server = "192.0.2.1:7890"
	if st := s.Status(); st.SystemProxy == nil || st.SystemProxy.Owned {
		t.Fatalf("another app's proxy read as owned: %+v", st.SystemProxy)
	}
}

func TestSameEndpoint(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"127.0.0.1:6152", "127.0.0.1:6152", true},
		{"[::ffff:127.0.0.1]:6152", "127.0.0.1:6152", true},
		{"LocalHost:6152", "localhost:6152", true},
		{"127.0.0.1:7890", "127.0.0.1:6152", false},
		{"127.0.0.2:6152", "127.0.0.1:6152", false},
		{":", "127.0.0.1:6152", false},
	} {
		if got := sameEndpoint(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s: %t", c.a, c.b, got)
		}
	}
}

// A routine save with nothing changed leaves state.json alone; a durable
// save always rewrites it.
func TestSaveStateSkipsUnchangedWrites(t *testing.T) {
	s, _, _ := quitService(t)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saveState()
	before, err := os.Stat(s.statePath())
	if err != nil {
		t.Fatal(err)
	}
	s.saveState()
	after, _ := os.Stat(s.statePath())
	if !os.SameFile(before, after) {
		t.Fatal("an unchanged state was rewritten")
	}
	s.st.Selected = map[string]string{"Proxy": "jp"}
	s.saveState()
	changed, _ := os.Stat(s.statePath())
	if os.SameFile(after, changed) {
		t.Fatal("a changed state was not written")
	}
	if err := s.writeStateLocked(); err != nil {
		t.Fatal(err)
	}
	durable, _ := os.Stat(s.statePath())
	if os.SameFile(changed, durable) {
		t.Fatal("a durable save skipped the write")
	}
}

// Restart probes the proxy lock too: a stop stuck in networksetup holds
// only proxyMu.
func TestRestartProbeSeesAHeldProxyLock(t *testing.T) {
	s, _, _ := quitService(t)
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if s.responsive(30 * time.Millisecond) {
		t.Fatal("a held proxy lock read as responsive")
	}
}

// After a prepared quit, a stop from the CLI or MCP keeps the next
// launch's intent.
func TestStopAfterPreparedQuitKeepsIntent(t *testing.T) {
	s, _, _ := quitService(t)
	if err := s.PrepareQuit(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stop(); err == nil {
		t.Fatal("stop accepted after a prepared quit")
	}
	if !s.st.Running {
		t.Fatal("next-launch intent lost")
	}
}

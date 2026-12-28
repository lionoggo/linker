package main

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuitWaitsForRecoveryWithoutBlockingTheUI(t *testing.T) {
	q := &quitController{}
	release, done := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	q.configure(func() error { calls.Add(1); <-release; return nil }, func() { close(done) }, nil)
	if q.shouldQuit() || q.shouldQuit() {
		t.Fatal("quit allowed before cleanup")
	}
	select {
	case <-done:
		t.Fatal("terminated early")
	default:
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not finish")
	}
	if calls.Load() != 1 || !q.shouldQuit() {
		t.Fatal("quit did not reuse successful preparation")
	}
}

func TestQuitRecoveryFailureCanRetry(t *testing.T) {
	q := &quitController{}
	failed, done := make(chan error, 1), make(chan struct{})
	var calls atomic.Int32
	q.configure(func() error {
		if calls.Add(1) == 1 {
			return errors.New("DNS restore failed")
		}
		return nil
	}, func() { close(done) }, func(e error) { failed <- e })
	if q.shouldQuit() {
		t.Fatal("unprepared quit allowed")
	}
	select {
	case <-failed:
	case <-time.After(time.Second):
		t.Fatal("failure not reported")
	}
	select {
	case <-done:
		t.Fatal("failed recovery terminated app")
	default:
	}
	if q.shouldQuit() {
		t.Fatal("retry allowed without cleanup")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("retry did not finish")
	}
}

func TestUpdateQuitBypassesNormalStop(t *testing.T) {
	q := &quitController{}
	q.configure(func() error { t.Fatal("update stopped handed-off core"); return nil }, func() {}, nil)
	q.allow()
	if !q.shouldQuit() {
		t.Fatal("update handoff blocked")
	}
}

func TestSessionEndingQuitsWithoutWaiting(t *testing.T) {
	q := &quitController{sessionEnding: func() bool { return true }}
	q.configure(func() error { t.Fatal("session end waited for preparation"); return nil }, func() {}, nil)
	if !q.shouldQuit() {
		t.Fatal("logout or shutdown was cancelled")
	}
}

// A quit disarms the crash guardian before anything else, whatever way it
// takes; only a quit given up arms it again.
func TestQuitDisarmsTheGuardian(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	note := func(s string) func() {
		return func() { mu.Lock(); seen = append(seen, s); mu.Unlock() }
	}
	got := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(seen, " ") }
	failed, done := make(chan struct{}), make(chan struct{})
	fail := true
	q := &quitController{leaving: note("leaving"), staying: note("staying")}
	q.configure(func() error {
		note("prepare")()
		if fail {
			return errors.New("DNS restore failed")
		}
		return nil
	}, func() { close(done) }, func(error) { close(failed) })
	q.shouldQuit()
	<-failed
	if g := got(); g != "leaving prepare staying" {
		t.Fatalf("a failed quit: %s", g)
	}
	fail = false
	q.shouldQuit()
	<-done
	if g := got(); g != "leaving prepare staying leaving prepare" {
		t.Fatalf("a retried quit: %s", g)
	}

	// Without preparation: before the daemon is up, after allow (an update,
	// a restart, Quit Anyway), and at logout or shutdown.
	allowed := &quitController{}
	allowed.configure(func() error { return nil }, func() {}, nil)
	allowed.allow()
	ending := &quitController{sessionEnding: func() bool { return true }}
	ending.configure(func() error { return nil }, func() {}, nil)
	for name, q := range map[string]*quitController{"early": {}, "allowed": allowed, "session ending": ending} {
		left := false
		q.leaving = func() { left = true }
		if !q.shouldQuit() || !left {
			t.Errorf("%s: guardian still armed", name)
		}
	}
}

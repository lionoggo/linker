package appshell

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The shell guardian, run for real: "q" ends it; the pipe closing
// without "q" runs the relaunch command, unless the app was up too short.
func TestGuardScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /bin/sh; Windows uses RunGuard")
	}
	run := func(t *testing.T, minUp time.Duration, quit bool) bool {
		t.Helper()
		marker := filepath.Join(t.TempDir(), "relaunched")
		g, err := StartGuard(GuardCommand(minUp, []string{"touch", marker}))
		if err != nil {
			t.Fatal(err)
		}
		if quit {
			g.Disarm()
			g.Disarm() // twice is fine
		} else {
			g.mu.Lock()
			g.w.Close() // what the app dying does
			g.mu.Unlock()
		}
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(marker); err == nil {
				return true
			}
			time.Sleep(20 * time.Millisecond)
		}
		return false
	}
	if !run(t, 0, false) {
		t.Error("a death did not relaunch")
	}
	if run(t, 0, true) {
		t.Error("a quit relaunched")
	}
	if run(t, time.Hour, false) {
		t.Error("a death right after starting relaunched")
	}
}

// The script survives arguments with spaces and quotes: they are passed,
// never pasted into the script.
func TestGuardScriptKeepsArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /bin/sh")
	}
	dir := filepath.Join(t.TempDir(), `Linker "Preview" $(x).app`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "it's here")
	cmd := GuardCommand(0, []string{"touch", marker})
	cmd.Stdin = strings.NewReader("")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}
}

func TestRunGuard(t *testing.T) {
	calls := 0
	relaunch := func() error { calls++; return nil }
	for _, in := range []string{"q\n", "q"} {
		if err := RunGuard(strings.NewReader(in), 0, relaunch); err != nil || calls != 0 {
			t.Fatalf("%q: relaunched", in)
		}
	}
	if err := RunGuard(strings.NewReader(""), time.Hour, relaunch); err != nil || calls != 0 {
		t.Fatal("relaunched right after starting")
	}
	if err := RunGuard(strings.NewReader(""), 0, relaunch); err != nil || calls != 1 {
		t.Fatal("a death did not relaunch")
	}
	boom := errors.New("boom")
	if err := RunGuard(strings.NewReader(""), 0, func() error { return boom }); err != boom {
		t.Fatalf("error: %v", err)
	}
	var nilGuard *Guard
	nilGuard.Disarm()
}

// TestGuardRelaunchesAfterPanic: a process that arms the guardian and then
// panics in a goroutine (what a panic inside the core does to the app) is
// started again; one that disarms first and exits is not.
func TestGuardRelaunchesAfterPanic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /bin/sh")
	}
	if marker := os.Getenv("LINKER_GUARD_CHILD"); marker != "" {
		g, err := StartGuard(GuardCommand(0, []string{"touch", marker}))
		if err != nil {
			os.Exit(3)
		}
		if os.Getenv("LINKER_GUARD_QUIT") != "" {
			g.Disarm()
			os.Exit(0)
		}
		done := make(chan struct{})
		go func() { panic("the core crashed") }()
		<-done
	}
	for _, quit := range []bool{false, true} {
		marker := filepath.Join(t.TempDir(), "relaunched")
		cmd := exec.Command(os.Args[0], "-test.run=^TestGuardRelaunchesAfterPanic$")
		cmd.Env = append(os.Environ(), "LINKER_GUARD_CHILD="+marker)
		if quit {
			cmd.Env = append(cmd.Env, "LINKER_GUARD_QUIT=1")
		}
		err := cmd.Run()
		if quit != (err == nil) {
			t.Fatalf("quit=%v: child ended with %v", quit, err)
		}
		relaunched := false
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(marker); err == nil {
				relaunched = true
				break
			}
		}
		if relaunched == quit {
			t.Errorf("quit=%v: relaunched=%v", quit, relaunched)
		}
	}
}

// pipeGuard records what reaches a guardian's pipe.
type pipeGuard struct {
	strings.Builder
	closed bool
}

func (p *pipeGuard) Close() error { p.closed = true; return nil }

// A quit disarms, a quit given up arms a new guardian, and one that starts
// while a quit begins is told to go at once.
func TestGuardian(t *testing.T) {
	var started []*pipeGuard
	during := func() {}
	start := func() (*Guard, error) {
		p := &pipeGuard{}
		started = append(started, p)
		during()
		return &Guard{w: p}, nil
	}
	left := func(i int) bool { return started[i].String() == "q\n" && started[i].closed }

	var k Guardian
	k.Disarm() // never armed: a start that fails exits the same way
	if err := k.Rearm(); err != nil || len(started) != 0 {
		t.Fatalf("rearmed what was never armed: %v, %d started", err, len(started))
	}
	if err := k.Arm(start); err != nil || len(started) != 1 || left(0) {
		t.Fatalf("arm: %v, %d started", err, len(started))
	}
	if err := k.Rearm(); err != nil || len(started) != 1 {
		t.Fatalf("a second guardian beside the first: %v, %d started", err, len(started))
	}
	k.Disarm()
	k.Disarm()
	if !left(0) {
		t.Fatalf("a quit left the guardian armed: %q", started[0])
	}
	if err := k.Rearm(); err != nil || len(started) != 2 || left(1) {
		t.Fatalf("a quit given up: %v, %d started", err, len(started))
	}
	k.Disarm()
	during = k.Disarm
	if err := k.Rearm(); err != nil || len(started) != 3 || !left(2) {
		t.Fatalf("a quit while the guardian starts left it armed: %v", err)
	}
	boom := errors.New("boom")
	if err := new(Guardian).Arm(func() (*Guard, error) { return nil, boom }); err != boom {
		t.Fatalf("error: %v", err)
	}
}

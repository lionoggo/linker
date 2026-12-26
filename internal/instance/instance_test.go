package instance

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestAcquireTwiceAndRelease(t *testing.T) {
	home := t.TempDir()
	l, _, err := Acquire(home)
	if err != nil {
		t.Fatal(err)
	}
	_, h, err := Acquire(home)
	if !errors.Is(err, ErrHeld) {
		t.Fatalf("second acquire: %v", err)
	}
	if h.PID != os.Getpid() || h.Exe == "" || h.Start.IsZero() {
		t.Fatalf("holder %+v", h)
	}
	l.Release()
	l2, _, err := Acquire(home)
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	l2.Release()
}

// Another folder is another Linker.
func TestHomesAreSeparate(t *testing.T) {
	a, _, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Release()
	b, _, err := Acquire(t.TempDir())
	if err != nil {
		t.Fatalf("another home: %v", err)
	}
	b.Release()
}

// TestHelperProcess holds the lock of LINKER_INSTANCE_HOME until stdin
// closes or it is killed (a child of the tests below).
func TestHelperProcess(t *testing.T) {
	home := os.Getenv("LINKER_INSTANCE_HOME")
	if home == "" {
		t.Skip("helper process only")
	}
	if _, _, err := Acquire(home); err != nil {
		os.Stdout.WriteString("error " + err.Error() + "\n")
		os.Exit(1)
	}
	os.Stdout.WriteString("held\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(0)
}

func holdInChild(t *testing.T, home string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "LINKER_INSTANCE_HOME="+home)
	stdin, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "held" {
		t.Fatalf("child: %q %v", line, err)
	}
	return cmd
}

// A Linker that was killed never blocks the next: the OS frees its lock.
func TestLockFreedWhenTheHolderDies(t *testing.T) {
	home := t.TempDir()
	child := holdInChild(t, home)
	_, h, err := Acquire(home)
	if !errors.Is(err, ErrHeld) || h.PID != child.Process.Pid {
		t.Fatalf("while the child holds it: %v, holder %+v", err, h)
	}
	if !Alive(h.PID) {
		t.Fatal("holder not alive")
	}
	if exe, ok := ExeOf(h.PID); !ok || !sameExe(exe, h.Exe) {
		t.Fatalf("holder exe %q %v, recorded %q", exe, ok, h.Exe)
	}
	_ = child.Process.Kill()
	_ = child.Wait()
	l, err := WaitFree(home, 5*time.Second)
	if err != nil {
		t.Fatalf("after the holder died: %v", err)
	}
	l.Release()
	if Alive(h.PID) {
		t.Fatal("killed child still alive")
	}
}

// End ends a hung holder of ours; then the lock is free.
func TestEndAHungHolder(t *testing.T) {
	home := t.TempDir()
	child := holdInChild(t, home)
	self, _ := os.Executable()
	_, h, _ := Acquire(home)
	v := Decide(h, Probe{Answers: func() bool { return false }, Alive: Alive, Exe: ExeOf, Self: self})
	if v != Hung {
		t.Fatalf("verdict %v", v)
	}
	if err := End(h.PID, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	_ = child.Wait()
	l, err := WaitFree(home, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	l.Release()
}

func TestDecide(t *testing.T) {
	const self = "/Applications/Linker.app/Contents/MacOS/linker-app"
	alive := func(pids ...int) func(int) bool {
		return func(p int) bool {
			for _, x := range pids {
				if x == p {
					return true
				}
			}
			return false
		}
	}
	exes := map[int]string{10: self, 11: "/usr/bin/other", 12: self}
	exe := func(p int) (string, bool) { e, ok := exes[p]; return e, ok }
	no := func() bool { return false }
	yes := func() bool { return true }
	for _, c := range []struct {
		name string
		h    Holder
		p    Probe
		want Verdict
	}{
		{"answers", Holder{PID: 10, Exe: self}, Probe{Answers: yes, Alive: alive(10), Exe: exe, Self: self}, Forward},
		{"hung", Holder{PID: 10, Exe: self}, Probe{Answers: no, Alive: alive(10), Exe: exe, Self: self}, Hung},
		{"dead", Holder{PID: 10, Exe: self}, Probe{Answers: no, Alive: alive(), Exe: exe, Self: self}, Gone},
		{"no holder record", Holder{}, Probe{Answers: no, Alive: alive(10), Exe: exe, Self: self}, Gone},
		{"pid reused by another program", Holder{PID: 11, Exe: self}, Probe{Answers: no, Alive: alive(11), Exe: exe, Self: self}, Foreign},
		{"exe unknown", Holder{PID: 13, Exe: self}, Probe{Answers: no, Alive: alive(13), Exe: exe, Self: self}, Foreign},
		{"another Linker build", Holder{PID: 12, Exe: "/Applications/Linker Preview.app/Contents/MacOS/linker-app"}, Probe{Answers: no, Alive: alive(12), Exe: exe, Self: self}, Foreign},
	} {
		if got := Decide(c.h, c.p); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

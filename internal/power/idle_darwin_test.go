//go:build darwin && !ios

package power

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Explicit native opt-in: ordinary unit tests never acquire host assertions.
// The subprocess variant checks -w cleanup after SIGKILL, not just Go defer.
func TestNativeIdleSleep(t *testing.T) {
	if os.Getenv("LINKER_NATIVE_POWER_TEST") != "1" {
		t.Skip("native power test is opt-in")
	}
	if os.Getenv("LINKER_NATIVE_POWER_CHILD") == "1" {
		l, err := AcquireIdle()
		if err != nil {
			os.Exit(2)
		}
		fmt.Println(l.(*processLease).cmd.Process.Pid)
		select {}
	}
	capture := func(name string) {
		if dir := os.Getenv("LINKER_NATIVE_POWER_ARTIFACT_DIR"); dir != "" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for suffix, args := range map[string][]string{"assertions": {"-g", "assertions"}, "settings": {"-g"}} {
				b, err := exec.Command("/usr/bin/pmset", args...).Output()
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(dir, name+"-"+suffix+".txt"), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	before, err := (SystemSleep{}).Read()
	if err != nil {
		t.Fatal(err)
	}
	capture("before")
	defer func() {
		after, err := (SystemSleep{}).Read()
		if err != nil || after != before {
			t.Errorf("SleepDisabled changed: %v -> %v (%v)", before, after, err)
		}
		capture("after")
	}()
	assertions := func() string {
		b, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	wait := func(pid int, want bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			present := strings.Contains(assertions(), fmt.Sprintf("pid %d(caffeinate)", pid))
			if present == want {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("caffeinate assertion pid=%d present != %v", pid, want)
	}
	l, err := AcquireIdle()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	pid := l.(*processLease).cmd.Process.Pid
	wait(pid, true)
	capture("during")
	t.Log("normal hold acquired", pid)
	if err = l.Close(); err != nil {
		t.Fatal(err)
	}
	wait(pid, false)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeIdleSleep$")
	c.Env = append(os.Environ(), "LINKER_NATIVE_POWER_CHILD=1")
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	scanner := bufio.NewScanner(out)
	if !scanner.Scan() {
		t.Fatal("child did not report assertion")
	}
	pid, err = strconv.Atoi(scanner.Text())
	if err != nil {
		t.Fatal(err)
	}
	wait(pid, true)
	if err = c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wait(pid, false)
	t.Log("SIGKILL cleanup verified", pid)
}

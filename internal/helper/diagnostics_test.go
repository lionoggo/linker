package helper

import (
	"context"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// A real child process models the managed plist's discarded stderr. In
// particular an asynchronous panic is not an HTTP handler panic to recover.
func TestManagedHelperDiagnostics(t *testing.T) {
	for _, mode := range []string{"old-log-only", "panic", "return-error", "crash-log-unavailable"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestManagedHelperDiagnosticsChild$")
			cmd.Env = append(os.Environ(), "GOTRACEBACK=single", "LINKER_TEST_MANAGED_LOG="+mode, "LINKER_TEST_MANAGED_LOG_DIR="+dir)
			cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
			err := cmd.Run()
			var exit *exec.ExitError
			wantExit := 2
			if mode == "return-error" {
				wantExit = 1
			} else if mode == "crash-log-unavailable" {
				wantExit = 0
			}
			if (wantExit == 0 && err != nil) || (wantExit != 0 && (!errors.As(err, &exit) || exit.ExitCode() != wantExit)) {
				t.Fatalf("child exit = %v, want %d", err, wantExit)
			}
			b, err := os.ReadFile(filepath.Join(dir, "helper.log"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), "managed-helper-test-start") {
				t.Fatal("ordinary Helper log was lost")
			}
			if mode == "old-log-only" {
				if strings.Contains(string(b), "panic:") {
					t.Fatal("control unexpectedly captured the runtime panic")
				}
				if _, err := os.Stat(filepath.Join(dir, "crash.log")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("control unexpectedly created a crash log")
				}
				return
			}
			if !strings.Contains(string(b), "starting pid ") || !strings.Contains(string(b), "revision ") {
				t.Fatal("Helper process identity was not logged")
			}
			if mode == "crash-log-unavailable" {
				if !strings.Contains(string(b), "opening crash log:") || !strings.Contains(string(b), "stopped normally") {
					t.Fatal("diagnostic failure did not preserve and log a normal run")
				}
				return
			}
			crash, err := os.ReadFile(filepath.Join(dir, "crash.log"))
			if err != nil {
				t.Fatal(err)
			}
			if mode == "panic" && (!strings.Contains(string(crash), "panic: managed-helper-test-panic") ||
				!strings.Contains(string(crash), "diagnostics_test.go")) {
				t.Fatal("uncaught goroutine panic and traceback were lost")
			}
			if mode == "return-error" && !strings.Contains(string(b), "stopped with error: managed-helper-test-error") {
				t.Fatal("returned Helper error was lost")
			}
			for _, name := range []string{"helper.log", "crash.log"} {
				fi, err := os.Stat(filepath.Join(dir, name))
				if err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600) {
					t.Fatalf("%s is not private", name)
				}
			}
		})
	}
}

func TestManagedHelperDiagnosticsChild(t *testing.T) {
	mode, dir := os.Getenv("LINKER_TEST_MANAGED_LOG"), os.Getenv("LINKER_TEST_MANAGED_LOG_DIR")
	if mode == "" {
		return
	}
	run := func() error {
		log.Print("managed-helper-test-start")
		if mode == "return-error" {
			return errors.New("managed-helper-test-error")
		}
		if mode == "crash-log-unavailable" {
			return nil
		}
		go func() { panic("managed-helper-test-panic") }()
		select {}
	}
	if mode == "old-log-only" {
		f, err := os.OpenFile(filepath.Join(dir, "helper.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		log.SetOutput(f)
		_ = run()
	} else {
		if mode == "crash-log-unavailable" {
			if err := os.Mkdir(filepath.Join(dir, "crash.log"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if err := WithManagedDiagnostics(dir, run); err != nil {
			os.Exit(1)
		}
		return
	}
	t.Fatal("child unexpectedly returned")
}

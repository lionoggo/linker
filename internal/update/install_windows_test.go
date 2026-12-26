package update

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary play the downloaded update: started with
// FinishUpdateArg, it runs the finishing role and exits, as Linker.exe
// does.
func TestMain(m *testing.M) {
	// Started again by a finished update (TestInstallWindowsRelaunches):
	// remove the update as the app does, and say so.
	if marker := os.Getenv(relaunchMarkerEnv); marker != "" && os.Getenv(FinishedUpdateEnv) != "" {
		path := os.Getenv(FinishedUpdateEnv)
		removed := removeWhenFree(path, 60, time.Second)
		os.WriteFile(marker, []byte(fmt.Sprintf("%s %v", path, removed)), 0o600)
		os.Exit(0)
	}
	if IsFinishArgs(os.Args[1:]) {
		if err := FinishWindows(os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// relaunchMarkerEnv names the file the relaunched test binary writes.
const relaunchMarkerEnv = "LINKER_TEST_RELAUNCH_MARKER"

// endedPid is the pid of a process that has already ended.
func endedPid(t *testing.T) int {
	t.Helper()
	done := exec.Command(os.Args[0], "-test.run=^$")
	if err := done.Run(); err != nil {
		t.Fatal(err)
	}
	return done.ProcessState.Pid()
}

// TestInstallWindowsReplacesExe runs a real update: the "downloaded"
// executable (this test binary) finishes it itself, without any script
// host. Once the (already finished) process is gone, its copy takes the
// old one's place, the backup goes and older downloads are removed
// (#242, #294).
func TestInstallWindowsReplacesExe(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "Linker.exe")
	updates := filepath.Join(dir, "updates")
	newExe := filepath.Join(updates, "Linker_v9.9.9_windows_amd64.exe")
	stale := filepath.Join(updates, "Linker_v0.0.1_windows_amd64.exe")
	if err := os.MkdirAll(updates, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyTo(self, newExe); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(newExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallWindows(newExe, exe, endedPid(t), false); err != nil {
		t.Fatalf("InstallWindows: %v", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		b, _ := os.ReadFile(exe)
		if bytes.Equal(b, want) {
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(updates, "finish-update.log"))
			t.Fatalf("exe not replaced (%d bytes); log:\n%s", len(b), log)
		}
		time.Sleep(200 * time.Millisecond)
	}
	// The finishing role cleans up after the copy; give it a moment.
	deadline = time.Now().Add(10 * time.Second)
	for {
		_, oldErr := os.Stat(exe + ".old")
		_, staleErr := os.Stat(stale)
		_, readyErr := os.Stat(newExe + ".started")
		if os.IsNotExist(oldErr) && os.IsNotExist(staleErr) && os.IsNotExist(readyErr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("left behind: .old %v, stale download %v, ready file %v", oldErr, staleErr, readyErr)
		}
		time.Sleep(200 * time.Millisecond)
	}
	log, _ := os.ReadFile(filepath.Join(updates, "finish-update.log"))
	if !strings.Contains(string(log), "update: installed") {
		t.Errorf("finish-update.log:\n%s", log)
	}
}

// TestInstallWindowsReportsUnstartable: an update that cannot run keeps
// the app open with an error (#242).
func TestInstallWindowsReportsUnstartable(t *testing.T) {
	dir := t.TempDir()
	newExe := filepath.Join(dir, "Linker_v9.9.9_windows_amd64.exe")
	if err := os.WriteFile(newExe, []byte("not a program"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := InstallWindows(newExe, filepath.Join(dir, "Linker.exe"), endedPid(t), false)
	if err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Fatalf("err = %v", err)
	}
}

// TestInstallWindowsRelaunches: with relaunch the installed executable is
// started again, told which update finished it, and that update file is
// deleted once it has exited.
func TestInstallWindowsRelaunches(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "Linker.exe")
	newExe := filepath.Join(dir, "updates", "Linker_v9.9.9_windows_amd64.exe")
	if err := os.MkdirAll(filepath.Dir(newExe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := copyTo(self, newExe); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "relaunched")
	t.Setenv(relaunchMarkerEnv, marker)
	if err := InstallWindows(newExe, exe, endedPid(t), true); err != nil {
		t.Fatalf("InstallWindows: %v", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		if b, err := os.ReadFile(marker); err == nil && len(b) > 0 {
			if got := string(b); got != newExe+" true" {
				t.Fatalf("relaunched Linker reported %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(filepath.Dir(newExe), "finish-update.log"))
			t.Fatalf("not relaunched; log:\n%s", log)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if _, err := os.Stat(newExe); !os.IsNotExist(err) {
		t.Errorf("finished update left: %v", err)
	}
	if b, _ := os.ReadFile(exe); string(b) == "old" {
		t.Error("exe not replaced")
	}
}

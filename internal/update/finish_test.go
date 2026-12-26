package update

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestFinishArgsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	for _, a := range []finishArgs{
		{pid: 42, target: filepath.Join(dir, "Linker.exe"), ready: filepath.Join(dir, "u.started"), relaunch: true},
		{pid: 7, target: filepath.Join(dir, "Linker Preview.EXE"), ready: filepath.Join(dir, "r")},
	} {
		got, err := parseFinish(a.argv())
		if err != nil {
			t.Fatalf("parseFinish(%q): %v", a.argv(), err)
		}
		if !reflect.DeepEqual(got, a) {
			t.Fatalf("got %+v, want %+v", got, a)
		}
	}
}

func TestFinishArgsRejected(t *testing.T) {
	dir := t.TempDir()
	exe, ready := filepath.Join(dir, "Linker.exe"), filepath.Join(dir, "r")
	for name, args := range map[string][]string{
		"other mode":    {"--uninstall"},
		"no pid":        {FinishUpdateArg, "--target", exe, "--ready", ready},
		"relative exe":  {FinishUpdateArg, "--pid", "1", "--target", "Linker.exe", "--ready", ready},
		"not an exe":    {FinishUpdateArg, "--pid", "1", "--target", filepath.Join(dir, "profile.yaml"), "--ready", ready},
		"no ready file": {FinishUpdateArg, "--pid", "1", "--target", exe},
		"extra":         {FinishUpdateArg, "--pid", "1", "--target", exe, "--ready", ready, "more"},
		"unknown flag":  {FinishUpdateArg, "--pid", "1", "--target", exe, "--ready", ready, "--script", "x"},
	} {
		if _, err := parseFinish(args); err == nil {
			t.Errorf("%s: accepted %q", name, args)
		}
	}
}

func TestSwapExe(t *testing.T) {
	dir := t.TempDir()
	src, target := filepath.Join(dir, "new.exe"), filepath.Join(dir, "Linker.exe")
	os.WriteFile(src, []byte("new"), 0o600)
	os.WriteFile(target, []byte("old"), 0o600)
	os.WriteFile(target+".old", []byte("older"), 0o600)
	if err := swapExe(src, target, 3, time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatalf("target = %q", b)
	}
	for _, f := range []string{target + ".old", target + ".new"} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", f, err)
		}
	}
	if b, _ := os.ReadFile(src); string(b) != "new" {
		t.Errorf("source changed: %q", b)
	}
}

// TestSwapExeFailedCopyKeepsOld: when the update cannot be read, the old
// Linker is never touched.
func TestSwapExeFailedCopyKeepsOld(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "Linker.exe")
	os.WriteFile(target, []byte("old"), 0o600)
	if err := swapExe(filepath.Join(dir, "missing.exe"), target, 3, time.Millisecond); err == nil {
		t.Fatal("no error")
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatalf("target = %q", b)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

// TestSwapExeRestoresOld: when the copy cannot take target's place, the
// old Linker is put back.
func TestSwapExeRestoresOld(t *testing.T) {
	dir := t.TempDir()
	src, target := filepath.Join(dir, "new.exe"), filepath.Join(dir, "Linker.exe")
	os.WriteFile(src, []byte("new"), 0o600)
	os.WriteFile(target, []byte("old"), 0o600)
	placeExe = func(string, string) error { return os.ErrPermission }
	t.Cleanup(func() { placeExe = os.Rename })
	if err := swapExe(src, target, 3, time.Millisecond); err == nil {
		t.Fatal("no error")
	}
	if b, _ := os.ReadFile(target); string(b) != "old" {
		t.Fatalf("target = %q", b)
	}
	for _, f := range []string{target + ".old", target + ".new"} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", f, err)
		}
	}
}

func TestRemoveFinishedUpdate(t *testing.T) {
	dir := t.TempDir()
	upd := filepath.Join(dir, "Linker_v1.2.3_windows_amd64.exe")
	other := filepath.Join(dir, "profile.yaml")
	os.WriteFile(upd, []byte("x"), 0o600)
	os.WriteFile(other, []byte("x"), 0o600)
	if !removeWhenFree(upd, 2, time.Millisecond) {
		t.Fatal("not removed")
	}
	if _, err := os.Stat(upd); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
	t.Setenv(FinishedUpdateEnv, other)
	RemoveFinishedUpdate()
	if os.Getenv(FinishedUpdateEnv) != "" {
		t.Error("variable kept")
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a file that is no update was removed: %v", err)
	}
}

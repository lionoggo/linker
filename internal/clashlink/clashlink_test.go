package clashlink

import (
	"errors"
	"path/filepath"
	"testing"
)

// fakeSystem is a system whose handler the test controls.
type fakeSystem struct {
	id         string
	current    string
	restoreErr error
	currentErr error
	// async: TakeOver is confirmed only when the test says so.
	async    bool
	restored []string
}

func (f *fakeSystem) Supported() bool           { return true }
func (f *fakeSystem) ID() string                { return f.id }
func (f *fakeSystem) Current() (string, error)  { return f.current, f.currentErr }
func (f *fakeSystem) Snapshot() (string, error) { return f.current, nil }
func (f *fakeSystem) TakeOver() error {
	if !f.async {
		f.current = f.id
	}
	return nil
}
func (f *fakeSystem) Restore(s string) error {
	if f.restoreErr != nil {
		return f.restoreErr
	}
	f.restored = append(f.restored, s)
	f.current = s
	return nil
}

func open(t *testing.T, sys *fakeSystem) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clash-links.json")
	return Open(path, sys), path
}

func TestOnOffPutsBackThePrevious(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge"}
	m, _ := open(t, sys)
	if m.On() {
		t.Fatal("on before it was turned on")
	}
	if err := m.Set(true); err != nil || !m.On() || sys.current != "linker" {
		t.Fatalf("on: %v, current %q", err, sys.current)
	}
	if err := m.Set(false); err != nil || m.On() || sys.current != "clash-verge" {
		t.Fatalf("off: %v, current %q", err, sys.current)
	}
}

// 1. Off never overwrites a handler the person chose after Linker.
func TestOffKeepsANewerChoice(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge"}
	m, _ := open(t, sys)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	sys.current = "clashx" // chosen since
	if err := m.Set(false); err != nil {
		t.Fatal(err)
	}
	if sys.current != "clashx" || len(sys.restored) != 0 {
		t.Fatalf("a newer choice was overwritten: %q %v", sys.current, sys.restored)
	}
}

// 2. On or off is the system's, read again each time and at startup.
func TestOnFollowsTheSystem(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge"}
	m, path := open(t, sys)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	sys.current = "clashx"
	if m.On() {
		t.Fatal("still on after another app took the links")
	}
	if m.st != (State{}) {
		t.Fatalf("state kept: %+v", m.st)
	}
	// At startup too.
	sys.current = "clash-verge"
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	sys.current = "clashx"
	if Open(path, sys).On() {
		t.Fatal("on at startup after another app took the links")
	}
}

// 3. A previous app that is gone does not keep the switch on.
func TestOffWhenRestoreFails(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "uninstalled-app"}
	m, _ := open(t, sys)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	sys.restoreErr = errors.New("no such app")
	logged := false
	m.Log = func(string, ...any) { logged = true }
	if err := m.Set(false); err != nil {
		t.Fatalf("off failed: %v", err)
	}
	if m.On() || !logged {
		t.Fatalf("on %v, logged %v", m.On(), logged)
	}
	// Linker is still registered (the system kept it) but ignores the links.
	if sys.current != "linker" {
		t.Fatalf("current %q", sys.current)
	}
}

// 4. A takeover the system confirms later can still be undone.
func TestLateConfirmation(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge", async: true}
	m, path := open(t, sys)
	if err := m.Set(true); err == nil || m.On() {
		t.Fatalf("on before the system confirmed: %v", err)
	}
	sys.current = "linker" // the person allowed it
	m2 := Open(path, sys)  // even after a restart
	if !m2.On() {
		t.Fatal("not on after the system confirmed")
	}
	if err := m2.Set(false); err != nil || sys.current != "clash-verge" {
		t.Fatalf("off: %v, current %q", err, sys.current)
	}
}

// Linker moved: its old registration is renewed for the new place.
func TestMovedApp(t *testing.T) {
	sys := &fakeSystem{id: `"C:\old\Linker.exe" "%1"`, current: "clash-verge"}
	m, path := open(t, sys)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	sys.id = `"D:\new\Linker.exe" "%1"`
	if !Open(path, sys).On() || sys.current != sys.id {
		t.Fatalf("not renewed: current %q", sys.current)
	}
	_ = m
}

// Off while the system has not confirmed: a late confirmation is undone and
// never turns the switch on by itself.
func TestOffWhilePending(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge", async: true}
	m, path := open(t, sys)
	if err := m.Set(true); err == nil {
		t.Fatal("unconfirmed takeover reported as done")
	}
	if err := m.Set(false); err != nil || m.On() {
		t.Fatalf("off: %v", err)
	}
	sys.current = "linker" // the system confirms now
	if m.On() {
		t.Fatal("a late confirmation turned the switch on")
	}
	if sys.current != "clash-verge" {
		t.Fatalf("not put back: %q", sys.current)
	}
	if Open(path, sys).On() {
		t.Fatal("on after a restart")
	}
}

// Off when the system cannot be read keeps what to put back.
func TestOffWhenCurrentFails(t *testing.T) {
	sys := &fakeSystem{id: "linker", current: "clash-verge"}
	m, _ := open(t, sys)
	if err := m.Set(true); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	sys.currentErr = errors.New("xdg-mime failed")
	err := m.giveBack()
	m.mu.Unlock()
	if err == nil {
		t.Fatal("giveBack ignored the error")
	}
	sys.currentErr = nil
	if err := m.Set(false); err != nil || sys.current != "clash-verge" {
		t.Fatalf("off after the error: %v, current %q", err, sys.current)
	}
}

package helper

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func legacyPlistFor(uid int) string {
	return fmt.Sprintf(`<plist><dict><key>ProgramArguments</key><array>
		<string>/Library/PrivilegedHelperTools/dev.linker.helper</string>
		<string>helper</string><string>run</string>
		<string>--label</string><string>dev.linker.helper</string>
		<string>--owner-uid</string>
		<string>%d</string>
	</array></dict></plist>`, uid)
}

// The owner: an old install's --owner-uid wins (and is kept), then the
// owner file, then the user at the screen claims it once, logged.
func TestResolveOwner(t *testing.T) {
	dir := t.TempDir()
	var logs []string
	console := 501
	s := ownerSources{dir: filepath.Join(dir, "helper"), legacyPlist: filepath.Join(dir, "legacy.plist"),
		console: func() (int, error) { return console, nil },
		logf:    func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}

	// Nobody at the screen yet (login window): wait.
	console = 0
	if _, err := resolveOwner(s); !errors.Is(err, errNoConsoleUser) {
		t.Fatalf("login window: %v", err)
	}
	// First start: the user at the screen claims it, and it is logged.
	console = 501
	if uid, err := resolveOwner(s); err != nil || uid != 501 {
		t.Fatalf("claim: %d %v", uid, err)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "uid 501 claimed") {
		t.Fatalf("logs %q", logs)
	}
	// Later starts keep that owner, whoever is at the screen.
	console = 502
	if uid, _ := resolveOwner(s); uid != 501 || len(logs) != 1 {
		t.Fatalf("kept: %d, logs %q", uid, logs)
	}
	// An old install names another owner: it wins, without a claim.
	if err := os.WriteFile(s.legacyPlist, []byte(legacyPlistFor(503)), 0o644); err != nil {
		t.Fatal(err)
	}
	if uid, _ := resolveOwner(s); uid != 503 {
		t.Fatalf("legacy: %d", uid)
	}
	if uid, ok, _ := readOwnerFile(s.dir); !ok || uid != 503 {
		t.Fatalf("legacy owner not kept: %d", uid)
	}
	if !strings.Contains(logs[len(logs)-1], "uid 503, from the Linker Helper installed before") {
		t.Fatalf("logs %q", logs)
	}
	// After the migration removed the plist, the kept owner stays.
	os.Remove(s.legacyPlist)
	if uid, _ := resolveOwner(s); uid != 503 {
		t.Fatalf("after migration: %d", uid)
	}
	if fi, _ := os.Stat(filepath.Join(s.dir, OwnerFile)); fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("owner file mode %v", fi.Mode())
	}
	// A damaged owner file is an error, not a new claim.
	if err := os.WriteFile(filepath.Join(s.dir, OwnerFile), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveOwner(s); err == nil {
		t.Fatal("a damaged owner file was claimed over")
	}
}

// The old install is stopped, its plist and binary removed, its folder
// (recovery records) kept; nothing to do without one.
func TestMigrateLegacy(t *testing.T) {
	dir := t.TempDir()
	plist, bin, folder := filepath.Join(dir, "x.plist"), filepath.Join(dir, "x"), filepath.Join(dir, "folder")
	for _, f := range []string{plist, bin, filepath.Join(folder, "dns-backup.json")} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	running := true
	var booted []string
	l := legacyInstall{label: "dev.linker.helper", plist: plist, binary: bin,
		loaded:  func(string) bool { return running },
		bootout: func(t string) error { booted = append(booted, t); running = false; return nil },
		logf:    func(string, ...any) {}}
	if err := migrateLegacy(l); err != nil {
		t.Fatal(err)
	}
	if len(booted) != 1 || booted[0] != "system/dev.linker.helper" {
		t.Fatalf("bootout %v", booted)
	}
	for _, f := range []string{plist, bin} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s left", f)
		}
	}
	if _, err := os.Stat(filepath.Join(folder, "dns-backup.json")); err != nil {
		t.Fatal("the recovery record went with the old install")
	}
	// Nothing installed the old way: nothing happens.
	booted = nil
	if err := migrateLegacy(l); err != nil || booted != nil {
		t.Fatalf("again: %v %v", err, booted)
	}
	// A service that will not stop is an error (the plist stays).
	os.WriteFile(plist, []byte("x"), 0o644)
	running = true
	l.bootout = func(string) error { return errors.New("no") }
	if err := migrateLegacy(l); err == nil {
		t.Fatal("bootout failure not reported")
	}
	if _, err := os.Stat(plist); err != nil {
		t.Fatal("plist removed although the old Helper still runs")
	}
}

// At most one restart a minute, across processes (kept on disk).
func TestRestartGate(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	g := &restartGate{dir: dir, now: func() time.Time { return now }}
	if err := g.allow(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if err := (&restartGate{dir: dir, now: g.now}).allow(); err == nil {
		t.Fatal("a second restart within a minute was allowed")
	}
	now = now.Add(31 * time.Second)
	if err := g.allow(); err != nil {
		t.Fatalf("after a minute: %v", err)
	}
	// A clock set back does not lock restarts out for good.
	now = now.Add(-time.Hour)
	if err := g.allow(); err != nil {
		t.Fatalf("clock set back: %v", err)
	}
}

func TestRestartHandler(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	restarted := make(chan struct{}, 2)
	h := restartHandler(&restartGate{dir: dir, now: func() time.Time { return now }}, func() { restarted <- struct{}{} })
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/restart", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("first: %d", rec.Code)
	}
	select {
	case <-restarted:
	case <-time.After(2 * time.Second):
		t.Fatal("did not restart")
	}
	rec = httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodPost, "/restart", nil))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "try again in") {
		t.Fatalf("second: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-restarted:
		t.Fatal("restarted again within a minute")
	case <-time.After(400 * time.Millisecond):
	}
}

func TestDaemonLabel(t *testing.T) {
	if DaemonLabel(Label) != "dev.linker.helper.daemon" || DaemonLabel(PreviewLabel) != "dev.linker.helper.preview.daemon" {
		t.Fatal(DaemonLabel(Label), DaemonLabel(PreviewLabel))
	}
}

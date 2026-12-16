package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// The schedule's defaults, checks, dry run and keep count.
func TestAutoBackupSchedule(t *testing.T) {
	s, _ := newBackupService(t)
	a := s.AutoBackup()
	if !a.Supported || a.Enabled || a.Interval != "24h" || a.Keep != 7 || !a.OnlyWhenChanged || a.NextRun != nil {
		t.Fatalf("defaults: %+v", a)
	}
	for _, bad := range []api.AutoBackupPatch{{Interval: ptr("2h")}, {Keep: ptr(0)}, {Keep: ptr(101)}} {
		if _, err := s.SetAutoBackup(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if a, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true), Interval: ptr("6h"), DryRun: true}); err != nil || !a.Enabled || a.Interval != "6h" {
		t.Fatalf("dry run: %+v %v", a, err)
	}
	if s.AutoBackup().Enabled {
		t.Fatal("a dry run saved the schedule")
	}
	a, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true), Interval: ptr("12h"), Keep: ptr(3), OnlyWhenChanged: ptr(false)})
	if err != nil || !a.Enabled || a.Interval != "12h" || a.Keep != 3 || a.OnlyWhenChanged || a.NextRun == nil {
		t.Fatalf("set: %+v %v", a, err)
	}
	// Kept in state.json, not in the profile.
	b, _ := os.ReadFile(s.statePath())
	if !strings.Contains(string(b), `"auto_backup"`) {
		t.Fatalf("state: %s", b)
	}
	p, _ := os.ReadFile(s.profilePath())
	if strings.Contains(string(p), "auto_backup") || strings.Contains(string(p), "12h") {
		t.Fatalf("profile: %s", p)
	}
}

// Scheduled backups go to their own folder with their own keep count,
// skip an unchanged configuration, list as kind auto beside the recovery
// points (which they never push out), and preview like them.
func TestAutoBackupSavesKeepsAndSkips(t *testing.T) {
	s, _ := newBackupService(t)
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true), Keep: ptr(2)}); err != nil {
		t.Fatal(err)
	}
	before := len(points(t, s).Backups)
	info, err := s.autoBackup(false)
	if err != nil || info == nil || info.Kind != "auto" || !info.IncludesSecrets {
		t.Fatalf("first: %+v %v", info, err)
	}
	if fi, err := os.Stat(filepath.Join(s.home, "backups", "auto", info.ID+".json")); err != nil || (fi.Mode().Perm() != 0o600 && os.PathSeparator == '/') {
		t.Fatalf("file: %v %v", fi, err)
	}
	if again, err := s.autoBackup(false); err != nil || again != nil {
		t.Fatalf("unchanged was saved again: %+v %v", again, err)
	}
	for _, mode := range []string{"direct", "global", "rule"} {
		if _, err := s.SetMode(api.ModeRequest{Mode: mode}); err != nil {
			t.Fatal(err)
		}
		if info, err := s.autoBackup(false); err != nil || info == nil {
			t.Fatalf("after a change: %+v %v", info, err)
		}
	}
	a := s.AutoBackup()
	if a.Backups != 2 || a.LastRun == nil || a.LastCheck == nil {
		t.Fatalf("kept: %+v", a)
	}
	list := points(t, s).Backups
	var auto int
	var newest string
	for _, b := range list {
		if b.Kind == "auto" {
			auto++
			if newest == "" {
				newest = b.ID
			}
		}
	}
	// The mode changes made recovery points of their own; none was pushed out.
	if auto != 2 || len(list)-auto < before {
		t.Fatalf("list: %d auto of %d, %d recovery points before", auto, len(list), before)
	}
	if v, err := s.PreviewRestore(api.RestorePreviewRequest{BackupID: newest}); err != nil || !v.CanApply {
		t.Fatalf("preview a scheduled backup: %+v %v", v, err)
	}
	// Lowering the keep count prunes at once.
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Keep: ptr(1)}); err != nil {
		t.Fatal(err)
	}
	if n := s.AutoBackup().Backups; n != 1 {
		t.Fatalf("after keep 1: %d", n)
	}
	// Run now saves even when nothing changed.
	if r, err := s.RunAutoBackup(api.AutoBackupRun{}); err != nil || !r.Saved || r.Backup == nil {
		t.Fatalf("run: %+v %v", r, err)
	}
	if r, err := s.RunAutoBackup(api.AutoBackupRun{DryRun: true}); err != nil || r.Saved || !r.DryRun {
		t.Fatalf("dry run: %+v %v", r, err)
	}
}

// Scheduled failures are recorded each time but told once, after three
// in a row; a success clears them, and the next run of failures is told
// again. A failed "Back up now" is the caller's error only.
func TestAutoBackupFailuresNotifyOnce(t *testing.T) {
	s, _ := newBackupService(t)
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{OnlyWhenChanged: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.home, "backups", "auto")
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	failedNotes := func() int {
		n := 0
		for _, x := range s.Notifications(0).Recent {
			if x.Code == api.EvBackupFailed {
				n++
			}
		}
		return n
	}
	if _, err := s.RunAutoBackup(api.AutoBackupRun{}); err == nil {
		t.Fatal("saved into a file")
	}
	if a := s.AutoBackup(); a.Failures != 0 || a.LastError != "" || a.LastCheck != nil {
		t.Fatalf("a manual failure was counted: %+v", a)
	}
	for i := 1; i <= 5; i++ {
		if _, err := s.autoBackup(false); err == nil {
			t.Fatal("saved into a file")
		}
		want := 0
		if i >= autoBackupNotifyAfter {
			want = 1
		}
		if got := failedNotes(); got != want {
			t.Fatalf("after %d failures: %d notifications", i, got)
		}
	}
	if a := s.AutoBackup(); a.Failures != 5 || a.LastError == "" {
		t.Fatalf("recorded: %+v", a)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoBackup(false); err != nil {
		t.Fatal(err)
	}
	if a := s.AutoBackup(); a.Failures != 0 || a.LastError != "" {
		t.Fatalf("not cleared: %+v", a)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < autoBackupNotifyAfter; i++ {
		_, _ = s.autoBackup(false)
	}
	// A new run of failures is told again (one event per run; the
	// notification itself is also held to once an hour, like every other).
	told := 0
	for _, e := range s.Events(0).Events {
		if e.Code == api.EvBackupFailed {
			told++
		}
	}
	if told != 2 {
		t.Fatalf("a new run of failures: told %d times", told)
	}
}

// A failed scheduled backup is tried again within the hour, not a whole
// interval later.
func TestAutoBackupRetriesSooner(t *testing.T) {
	s, _ := newBackupService(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true), Interval: ptr("7d")}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.home, "backups", "auto")
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoBackup(false); err == nil {
		t.Fatal("saved into a file")
	}
	if n := s.AutoBackup().NextRun; n == nil || !n.Equal(now.Add(autoBackupRetry)) {
		t.Fatalf("next run after a failure: %v", n)
	}
	now = now.Add(autoBackupRetry)
	if !s.autoBackupDue() {
		t.Fatal("not retried after an hour")
	}
}

// One unreadable file among the scheduled backups neither fails the next
// backup nor stops retention nor hides the list.
func TestAutoBackupUnreadableFile(t *testing.T) {
	s, _ := newBackupService(t)
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Keep: ptr(1), OnlyWhenChanged: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoBackup(false); err != nil {
		t.Fatal(err)
	}
	bad := strings.Repeat("ab", 16)
	if err := os.WriteFile(filepath.Join(s.home, "backups", "auto", bad+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if info, err := s.autoBackup(false); err != nil || info == nil {
			t.Fatalf("with an unreadable file: %+v %v", info, err)
		}
	}
	a := s.AutoBackup()
	if a.Failures != 0 || a.LastError != "" {
		t.Fatalf("counted as failing: %+v", a)
	}
	l := points(t, s)
	auto := 0
	for _, b := range l.Backups {
		if b.Kind == "auto" {
			auto++
		}
	}
	if auto != 1 || len(l.Unreadable) != 1 || l.Unreadable[0] != bad {
		t.Fatalf("list: %d auto, unreadable %v", auto, l.Unreadable)
	}
}

// The schedule keeps wall-clock times: Go's monotonic reading stops while
// the computer sleeps.
func TestAutoBackupWallClock(t *testing.T) {
	s, _ := newBackupService(t)
	s.clock = time.Now // carries a monotonic reading
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoBackup(false); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	a := s.st.AutoBackup
	s.mu.Unlock()
	for _, v := range []time.Time{a.LastCheck, a.LastRun} {
		if strings.Contains(v.String(), "m=") {
			t.Fatalf("monotonic reading kept: %v", v)
		}
	}
}

// Due by the wall clock: at first, then an interval after the last
// check; never while off.
func TestAutoBackupDue(t *testing.T) {
	s, _ := newBackupService(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	if s.autoBackupDue() {
		t.Fatal("due while off")
	}
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true), Interval: ptr("6h")}); err != nil {
		t.Fatal(err)
	}
	if !s.autoBackupDue() {
		t.Fatal("not due at first")
	}
	if _, err := s.autoBackup(false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Hour)
	if s.autoBackupDue() {
		t.Fatal("due after 5 of 6 hours")
	}
	if n := s.AutoBackup().NextRun; n == nil || !n.Equal(time.Date(2026, 12, 3, 16, 0, 0, 0, time.UTC)) {
		t.Fatalf("next run %v", n)
	}
	now = now.Add(10 * time.Hour) // slept through it
	if !s.autoBackupDue() {
		t.Fatal("not due after sleeping past it")
	}
}

// The loop makes a due backup after its start delay.
func TestAutoBackupLoop(t *testing.T) {
	s, _ := newBackupService(t)
	s.autoBackupTimes = func() (time.Duration, time.Duration) { return 0, 10 * time.Millisecond }
	if _, err := s.SetAutoBackup(api.AutoBackupPatch{Enabled: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.AutoBackupLoop(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for s.AutoBackup().Backups == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if n := s.AutoBackup().Backups; n != 1 {
		t.Fatalf("%d backups", n)
	}
}

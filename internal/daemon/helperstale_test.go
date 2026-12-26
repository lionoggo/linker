package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/helperrev"
)

// versionedHelperCore runs in a Linker Helper of version *ver, counting
// core starts.
type versionedHelperCore struct {
	fakeCore
	ver    *string
	starts *int
}

func (versionedHelperCore) UseRemote(bool) error             { return nil }
func (versionedHelperCore) Remoted() bool                    { return true }
func (versionedHelperCore) HelperReady(context.Context) bool { return true }
func (c versionedHelperCore) HelperRevision() string         { return *c.ver }
func (c versionedHelperCore) Start(b []byte) error {
	*c.starts++
	return c.fakeCore.Start(b)
}

func newStaleService(t *testing.T, tun bool, helperVersion string) (*Service, *string, *int) {
	t.Helper()
	home := t.TempDir()
	prof := groupProfile
	if tun {
		prof += "tun: true\n"
	}
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	ver, starts := helperVersion, 0
	c := versionedHelperCore{fakeCore: fakeCore{on: &on}, ver: &ver, starts: &starts}
	install := func() error { ver = helperrev.Revision; return nil }
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}, InstallHelper: install})
	if err != nil {
		t.Fatal(err)
	}
	return s, &ver, &starts
}

// helper_stale says the core runs in an outdated Linker Helper: only with
// enhanced mode on and the core running.
func TestStatusHelperStale(t *testing.T) {
	for _, c := range []struct {
		name    string
		tun     bool
		version string
		stop    bool
		want    bool
	}{
		{"enhanced mode, outdated helper", true, "0.0.1", false, true},
		{"enhanced mode, helper of this revision", true, helperrev.Revision, false, false},
		{"normal mode, outdated helper", false, "0.0.1", false, false},
		{"stopped", true, "0.0.1", true, false},
	} {
		s, _, _ := newStaleService(t, c.tun, c.version)
		if c.stop {
			_, _ = s.Stop()
		}
		st := s.Status()
		if st.HelperStale != c.want {
			t.Errorf("%s: helper %q, helper_stale %v, want %v", c.name, st.Helper, st.HelperStale, c.want)
		}
	}
}

// The alert check writes one event about an outdated helper, not one per
// check.
func TestOutdatedHelperEventOnce(t *testing.T) {
	s, _, _ := newStaleService(t, true, "0.0.1")
	s.checkAlerts()
	s.checkAlerts()
	n := 0
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, "Linker Helper's code differs from this Linker's") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d events about the outdated helper", n)
	}
}

// Updating the helper while enhanced mode is on starts the core again in
// the new one, so this version's core (Linker's own groups) runs.
func TestInstallHelperReloadsAStaleCore(t *testing.T) {
	s, _, starts := newStaleService(t, true, "0.0.1")
	before := *starts
	if err := s.InstallHelper(); err != nil {
		t.Fatal(err)
	}
	if *starts != before+1 {
		t.Fatalf("core started %d times after the update", *starts-before)
	}
	if st := s.Status(); st.HelperStale || st.Helper != "ready" {
		t.Fatalf("after the update: helper %q, stale %v", st.Helper, st.HelperStale)
	}
	// Normal mode: nothing to reload.
	s, _, starts = newStaleService(t, false, "0.0.1")
	before = *starts
	if err := s.InstallHelper(); err != nil {
		t.Fatal(err)
	}
	if *starts != before {
		t.Fatal("core restarted in normal mode")
	}
}

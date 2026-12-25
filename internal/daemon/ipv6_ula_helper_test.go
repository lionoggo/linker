package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core/dual"
)

// ulaHelper advertises (or lacks) the public-IPv6 DNS filter capability
// that a new Linker Helper reports at /info.
type ulaHelper struct {
	namedTestCore
	ula    bool
	ulaErr error
	// failAfter makes every probe but the first failAfter ones go
	// unanswered (0: off).
	failAfter, probes int
}

func (h *ulaHelper) SupportsIPv6ULAContext(context.Context) (bool, error) {
	if h.probes++; h.failAfter > 0 && h.probes > h.failAfter {
		return false, errFixtureUnreachable
	}
	return h.ula, h.ulaErr
}

// oldHelper models a Helper from before the capability existed: its core
// accepts the config but never filters public IPv6 DNS answers.
type oldHelper struct{ namedTestCore }

func TestIPv6AllowULARejectsOldHelper(t *testing.T) {
	const y = `mode: rule
tun: true
ipv6: false
ipv6_allow_ula: true
rules: ["MATCH,DIRECT"]
`
	newService := func(t *testing.T, helper dual.Remote) (*Service, *dual.Core) {
		t.Helper()
		both := dual.New(&namedTestCore{}, helper)
		s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.PutProfile(api.Profile{YAML: y}); err != nil {
			t.Fatal(err)
		}
		return s, both
	}

	t.Run("old helper", func(t *testing.T) {
		helper := &oldHelper{namedTestCore: namedTestCore{running: true}}
		s, both := newService(t, helper)
		if _, err := s.Start(api.StartRequest{}); err == nil || !strings.Contains(err.Error(), "too old to filter public IPv6") {
			t.Fatalf("start error = %v, want rejection of the old Helper", err)
		}
		if helper.starts != 0 || both.Remoted() {
			t.Fatal("the old Helper accepted the config without filtering public IPv6")
		}
	})

	t.Run("helper without the capability", func(t *testing.T) {
		helper := &ulaHelper{namedTestCore: namedTestCore{running: true}}
		s, both := newService(t, helper)
		if _, err := s.Start(api.StartRequest{}); err == nil || !strings.Contains(err.Error(), "too old to filter public IPv6") {
			t.Fatalf("start error = %v, want rejection", err)
		}
		if helper.starts != 0 || both.Remoted() {
			t.Fatal("the Helper accepted the config without advertising the capability")
		}
	})

	t.Run("helper does not answer", func(t *testing.T) {
		helper := &ulaHelper{
			namedTestCore: namedTestCore{running: true},
			ulaErr:        &url.Error{Op: "Post", URL: "http://helper/info", Err: context.DeadlineExceeded},
		}
		s, _ := newService(t, helper)
		_, err := s.Start(api.StartRequest{})
		if err == nil || !isHelperStateUnknown(err) || !strings.Contains(err.Error(), "did not answer whether it filters public IPv6") {
			t.Fatalf("start error = %v, want helperStateUnknown", err)
		}
	})

	t.Run("new helper", func(t *testing.T) {
		helper := &ulaHelper{namedTestCore: namedTestCore{running: true}, ula: true}
		s, both := newService(t, helper)
		if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() || helper.starts != 1 {
			t.Fatalf("start: %v (remoted %v, starts %d)", err, both.Remoted(), helper.starts)
		}
	})

	t.Run("capability error is not support", func(t *testing.T) {
		helper := &ulaHelper{namedTestCore: namedTestCore{running: true}, ulaErr: errors.New("fixture: not supported")}
		s, _ := newService(t, helper)
		if _, err := s.Start(api.StartRequest{}); err == nil || !strings.Contains(err.Error(), "too old to filter public IPv6") {
			t.Fatalf("start error = %v, want rejection", err)
		}
	})
}

// newULAHelperService runs enhanced mode with IPv6 off on a fixture Helper;
// allow adds ipv6_allow_ula.
func newULAHelperService(t *testing.T, supported, allow bool) (*Service, *namedTestCore, *ulaHelper, *dual.Core, *testClock) {
	t.Helper()
	local, helper := &namedTestCore{}, &ulaHelper{ula: supported}
	both := dual.New(local, helper)
	s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	clock := &testClock{now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)}
	s.clock = clock.Now
	y := "mode: rule\ntun: true\nipv6: false\nrules: [\"SUBNET,ROUTER:192.168.1.1,DIRECT\", \"MATCH,DIRECT\"]\n"
	if allow {
		y += "ipv6_allow_ula: true\n"
	}
	if _, err := s.PutProfile(api.Profile{YAML: y}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() {
		t.Fatalf("start fixture Helper: %v", err)
	}
	s.bg.wg.Wait()
	return s, local, helper, both, clock
}

// A change the running Helper cannot carry out is refused before it is
// saved: a saved one would fail every later reload and the next start.
func TestIPv6AllowULARefusedBeforeSaving(t *testing.T) {
	on := true
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"old helper", nil, "too old to filter public IPv6"},
		{"no answer", errFixtureUnreachable, "did not answer whether it filters public IPv6"},
	} {
		for _, dry := range []bool{false, true} {
			t.Run(tc.name+map[bool]string{true: " dry run"}[dry], func(t *testing.T) {
				s, _, helper, both, _ := newULAHelperService(t, false, false)
				helper.ulaErr = tc.err
				rev, starts := s.Settings().ProfileRevision, helper.starts
				_, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &on, DryRun: dry})
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want %q", err, tc.want)
				}
				if s.prof.IPv6AllowULA || s.Settings().ProfileRevision != rev {
					t.Fatal("the refused setting was saved")
				}
				if helper.starts != starts || !helper.running || !both.Remoted() {
					t.Fatal("the refused setting touched the running core")
				}
				if dry {
					return
				}
				// Other changes still save and reload.
				off := false
				if ch, err := s.PatchSettings(api.SettingsPatch{TUNStrictRoute: &off}); err != nil || !ch.Reloaded {
					t.Fatalf("a later change: %+v %v", ch, err)
				}
			})
		}
	}
}

// Enhanced mode can always be turned off: a Helper that cannot filter
// public IPv6 (replaced by an older one, say) is stopped, and the core
// moves back into Linker.
func TestIPv6AllowULATurnsTUNOffWithOldHelper(t *testing.T) {
	s, local, helper, both, _ := newULAHelperService(t, true, true)
	helper.ula = false
	ch, err := s.SetTUN(api.TUNRequest{Enabled: false})
	if err != nil || !ch.Reloaded || s.prof.TUN {
		t.Fatalf("turn off: %+v %v", ch, err)
	}
	if helper.running || helper.stops == 0 || both.Remoted() || !local.running {
		t.Fatalf("the Helper kept the core: helper %v stops %d, remoted %v, local %v", helper.running, helper.stops, both.Remoted(), local.running)
	}

	// A Helper with the filter keeps the core, as before.
	s, local, helper, both, _ = newULAHelperService(t, true, true)
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil || !both.Remoted() || !helper.running || local.running {
		t.Fatalf("a capable Helper lost the core: %v", err)
	}
}

// A network change the Helper does not answer for is retried, not lost.
func TestIPv6AllowULANetworkReloadWaitsForHelper(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*ulaHelper, error)
	}{
		{"status RPC", func(h *ulaHelper, err error) { h.statusErr = err }},
		{"capability RPC", func(h *ulaHelper, err error) { h.ulaErr = err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, helper, _, clock := newULAHelperService(t, true, true)
			s.setNetwork(cafeNet)
			starts := helper.starts
			tc.fail(helper, errFixtureUnreachable)
			s.setNetwork(homeNet)
			if helper.starts != starts || helper.stops != 0 || !helper.running || !reloadPendingOf(s) {
				t.Fatalf("starts %d/%d stops %d pending %v", helper.starts, starts, helper.stops, reloadPendingOf(s))
			}
			tc.fail(helper, nil)
			clock.Add(reloadRetryFirst)
			s.tempTick()
			if helper.starts != starts+1 || reloadPendingOf(s) || s.Status().LastError != "" {
				t.Fatalf("the retry did not load: starts %d/%d, %q", helper.starts, starts, s.Status().LastError)
			}
		})
	}
}

// A Helper that does not say whether its core runs is not a stopped one:
// turning the setting on is refused, not saved and reported as applied.
func TestIPv6AllowULARefusedWhenRunStateUnknown(t *testing.T) {
	s, _, helper, _, _ := newULAHelperService(t, true, false)
	on, starts := true, helper.starts
	helper.statusErr = errFixtureUnreachable
	if ch, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &on}); err == nil || ch.Applied {
		t.Fatalf("applied without knowing the core's state: %+v %v", ch, err)
	}
	if s.prof.IPv6AllowULA || helper.starts != starts {
		t.Fatal("the refused change was saved or loaded")
	}
	helper.statusErr = nil
	if ch, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &on}); err != nil || !ch.Reloaded {
		t.Fatalf("retry: %+v %v", ch, err)
	}
}

// Turning the setting or enhanced mode off is saved even when the Helper
// does not answer, says so, and is loaded once it does.
func TestIPv6AllowULATurnsOffWhenHelperDoesNotAnswer(t *testing.T) {
	off := false
	for _, tc := range []struct {
		name string
		turn func(*Service) (api.Change, error)
	}{
		{"setting", func(s *Service) (api.Change, error) {
			return s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &off})
		}},
		{"enhanced mode", func(s *Service) (api.Change, error) {
			return s.SetTUN(api.TUNRequest{Enabled: false})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, helper, _, clock := newULAHelperService(t, true, true)
			starts := helper.starts
			helper.statusErr = errFixtureUnreachable
			ch, err := tc.turn(s)
			if err != nil || !ch.Applied || ch.Reloaded || !strings.Contains(strings.Join(ch.Warnings, "\n"), "does not answer") {
				t.Fatalf("turn off: %+v %v, want it saved with a warning", ch, err)
			}
			if s.prof.TUN && s.prof.IPv6AllowULA {
				t.Fatal("nothing was saved")
			}
			if helper.starts != starts || !reloadPendingOf(s) {
				t.Fatalf("starts %d/%d, pending %v; want a waiting reload", helper.starts, starts, reloadPendingOf(s))
			}
			helper.statusErr = nil
			clock.Add(reloadRetryFirst)
			s.tempTick()
			if helper.starts != starts+1 || reloadPendingOf(s) {
				t.Fatalf("the change was not loaded: starts %d/%d", helper.starts, starts)
			}
		})
	}

	// Stopped on purpose: every change is saved, there is nothing to load.
	s, _, helper, _, _ := newULAHelperService(t, true, true)
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	helper.statusErr = errFixtureUnreachable
	if ch, err := s.PatchSettings(api.SettingsPatch{TUNStrictRoute: &off}); err != nil || !ch.Applied || reloadPendingOf(s) {
		t.Fatalf("change while stopped: %+v %v", ch, err)
	}
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil || s.prof.TUN {
		t.Fatalf("turn enhanced mode off while stopped: %v", err)
	}
}

// The Helper answers before the setting is saved and stops right after: the
// reload waits for it, also through later changes, and is never forgotten.
func TestIPv6AllowULAHelperStopsAnsweringAfterSaving(t *testing.T) {
	on := true
	turnOn := func(t *testing.T) (*Service, *ulaHelper, *testClock, int) {
		s, _, helper, _, clock := newULAHelperService(t, true, false)
		starts := helper.starts
		helper.probes, helper.failAfter = 0, 1
		ch, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &on})
		if err != nil || !ch.Applied || ch.Reloaded || !strings.Contains(strings.Join(ch.Warnings, "\n"), "does not answer") {
			t.Fatalf("turn on: %+v %v, want it saved with a warning", ch, err)
		}
		if helper.starts != starts || !reloadPendingOf(s) {
			t.Fatal("the reload is not waiting")
		}
		return s, helper, clock, starts
	}

	t.Run("retry", func(t *testing.T) {
		s, helper, clock, starts := turnOn(t)
		helper.failAfter = 0
		clock.Add(reloadRetryFirst)
		s.tempTick()
		if helper.starts != starts+1 || reloadPendingOf(s) || !s.runULA {
			t.Fatalf("not loaded: starts %d/%d", helper.starts, starts)
		}
	})
	t.Run("same profile again", func(t *testing.T) {
		s, helper, _, starts := turnOn(t)
		helper.failAfter = 0
		y, err := os.ReadFile(s.profilePath())
		if err != nil {
			t.Fatal(err)
		}
		if ch, err := s.PutProfile(api.Profile{YAML: string(y)}); err != nil || !ch.Reloaded || helper.starts != starts+1 {
			t.Fatalf("%+v %v, want the waiting change loaded", ch, err)
		}
	})
	t.Run("enhanced mode off while silent", func(t *testing.T) {
		s, helper, clock, starts := turnOn(t)
		helper.statusErr = errFixtureUnreachable
		if ch, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil || !ch.Applied || !reloadPendingOf(s) {
			t.Fatalf("%+v %v pending %v", ch, err, reloadPendingOf(s))
		}
		helper.statusErr, helper.failAfter = nil, 0
		clock.Add(reloadRetryMax)
		s.tempTick()
		if helper.starts != starts+1 || reloadPendingOf(s) {
			t.Fatalf("not loaded: starts %d/%d", helper.starts, starts)
		}
	})
}

// Downloaded nodes replace their files before the reload: with a silent
// Helper the reload waits instead of being dropped. A pick by hand is
// refused rather than reported as done.
func TestIPv6AllowULADownloadedDataWaitsForHelper(t *testing.T) {
	body := "trojan://pw@127.0.0.1:9#one\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	for _, tc := range []struct {
		name    string
		silence func(*ulaHelper)
	}{
		{"status", func(h *ulaHelper) { h.statusErr = errFixtureUnreachable }},
		{"capability", func(h *ulaHelper) { h.ulaErr = errFixtureUnreachable }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, helper, _, clock := newULAHelperService(t, true, true)
			if _, err := s.PutProfile(api.Profile{YAML: "mode: rule\ntun: true\nipv6: false\nipv6_allow_ula: true\n" +
				"subscriptions: [{name: air, url: \"" + srv.URL + "\"}]\n" +
				"groups: [{name: Pick, type: select, proxies: [DIRECT, REJECT]}]\nrules: [\"MATCH,Pick\"]\n"}); err != nil {
				t.Fatal(err)
			}
			s.bg.wg.Wait()
			starts := helper.starts
			tc.silence(helper)
			if _, err := s.UpdateSubscriptions(t.Context(), []string{"air"}); err != nil {
				t.Fatal(err)
			}
			if len(s.loadSub("air").Nodes) != 1 || helper.starts != starts || !reloadPendingOf(s) {
				t.Fatalf("nodes %d, starts %d/%d, pending %v", len(s.loadSub("air").Nodes), helper.starts, starts, reloadPendingOf(s))
			}
			if helper.statusErr != nil {
				if _, err := s.Select(api.SelectRequest{Group: "Pick", Member: "REJECT"}); err == nil || s.st.Selected["Pick"] == "REJECT" {
					t.Fatalf("a pick the core did not get was reported as done: %v", err)
				}
			}
			helper.statusErr, helper.ulaErr = nil, nil
			clock.Add(reloadRetryMax)
			s.tempTick()
			if helper.starts != starts+1 || reloadPendingOf(s) {
				t.Fatalf("not loaded: starts %d/%d", helper.starts, starts)
			}
		})
	}
}

// A restore the Helper cannot carry out is refused in the preview, with the
// reason.
func TestIPv6AllowULARestorePreviewAsksHelper(t *testing.T) {
	off := false
	s, _, helper, _, _ := newULAHelperService(t, true, true)
	s.mu.Lock()
	info, err := s.saveBackupLocked("fixture")
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &off}); err != nil {
		t.Fatal(err)
	}
	pre, err := s.PreviewRestore(api.RestorePreviewRequest{BackupID: info.ID})
	if err != nil || !pre.CanApply {
		t.Fatalf("preview with a new Helper: %+v %v", pre, err)
	}
	helper.ula = false
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: pre.PreviewID}); err == nil || !strings.Contains(err.Error(), "too old to filter public IPv6") {
		t.Fatalf("restore error = %v", err)
	}
	pre, err = s.PreviewRestore(api.RestorePreviewRequest{BackupID: info.ID})
	if err != nil || pre.CanApply || !strings.Contains(strings.Join(pre.Issues, "\n"), "update the Linker Helper") || pre.IssueDetails[0].Code != "helper" {
		t.Fatalf("preview with an old Helper: %+v %v", pre, err)
	}
}

// `route explain --resolve` judges the addresses the core would keep.
func TestCoreAddresses(t *testing.T) {
	for _, tc := range []struct {
		in, strict, ula, fake string // fake: ipv6_allow_ula with Fake IP
	}{
		{"203.0.113.10 2606:4700::1 fd12::1", "203.0.113.10", "203.0.113.10", "203.0.113.10 fd12::1"},
		{"10.0.0.5 2606:4700::1 fd12::1", "10.0.0.5", "10.0.0.5 fd12::1", "10.0.0.5 fd12::1"},
		{"198.18.0.5 fd00::10", "", "fd00::10", "fd00::10"},
		{"fd12::1 fe80::1%en0", "", "fd12::1 fe80::1%en0", "fd12::1 fe80::1%en0"},
		{"2606:4700::1", "", "", ""},
	} {
		for _, c := range []struct {
			name        string
			allow, drop bool
			want        string
		}{{"strict", false, true, tc.strict}, {"ULA", true, true, tc.ula}, {"Fake IP", true, false, tc.fake}} {
			if got := strings.Join(coreAddresses(strings.Fields(tc.in), c.allow, c.drop), " "); got != c.want {
				t.Errorf("%s, %s: %q, want %q", tc.in, c.name, got, c.want)
			}
		}
	}
}

// Enhanced mode is off but the core still runs in an old Helper: turning the
// setting on is refused, not answered by moving the core (which can close
// the proxy port for half a minute on macOS).
func TestIPv6AllowULADoesNotMoveCoreOutOfOldHelper(t *testing.T) {
	s, local, helper, both, _ := newULAHelperService(t, false, false)
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil || !both.Remoted() {
		t.Fatalf("turn enhanced mode off: %v", err)
	}
	on, stops := true, helper.stops
	if _, err := s.PatchSettings(api.SettingsPatch{IPv6AllowULA: &on}); err == nil || !strings.Contains(err.Error(), "too old to filter public IPv6") {
		t.Fatalf("error = %v, want a refusal", err)
	}
	if s.prof.IPv6AllowULA || helper.stops != stops || !helper.running || local.running || !both.Remoted() {
		t.Fatal("the refused setting was saved or moved the core")
	}
}

// Turning enhanced mode on installs or updates the Helper first, so a dry
// run warns about the present one; where nothing can install it, it refuses.
func TestIPv6AllowULATUNDryRunBeforeInstall(t *testing.T) {
	for _, install := range []bool{true, false} {
		local := &namedTestCore{}
		helper := &ulaHelper{ulaErr: errFixtureUnreachable}
		helper.infoErr = errFixtureUnreachable
		s, err := New(Config{Home: t.TempDir(), Core: dual.New(local, helper), SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		if install {
			s.installHelper = func() error { t.Error("a dry run installed the Helper"); return nil }
		}
		if _, err := s.PutProfile(api.Profile{YAML: "ipv6: false\nipv6_allow_ula: true\nrules: [\"MATCH,DIRECT\"]\n"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Start(api.StartRequest{}); err != nil {
			t.Fatal(err)
		}
		s.bg.wg.Wait()
		ch, err := s.SetTUN(api.TUNRequest{Enabled: true, DryRun: true})
		if install && (err != nil || !strings.Contains(strings.Join(ch.Warnings, "\n"), "installs or updates the Linker Helper first")) {
			t.Errorf("dry run: %+v %v, want a warning", ch, err)
		}
		if !install && err == nil {
			t.Error("dry run passed though nothing can install the Helper")
		}
		if s.prof.TUN {
			t.Error("a dry run saved the profile")
		}
	}
}

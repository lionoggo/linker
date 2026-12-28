package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/helperrev"
	"github.com/chenhg5/linker/internal/profile"
)

// rejectingCore runs in a Linker Helper and rejects every config while
// *reject: a core that no longer accepts the profile (a removed option, a
// rule set gone bad).
type rejectingCore struct {
	fakeCore
	reject *bool
}

func (rejectingCore) UseRemote(bool) error             { return nil }
func (rejectingCore) Remoted() bool                    { return true }
func (rejectingCore) HelperReady(context.Context) bool { return true }
func (rejectingCore) HelperRevision() string           { return helperrev.Revision }
func (c rejectingCore) Check([]byte) error {
	if *c.reject {
		return errors.New("unknown field \"bogus\"")
	}
	return nil
}

// newBrokenService is a running Linker with enhanced mode, IPv6, LAN
// access and the system proxy on; then its profile stops building, by the
// core's check (core) or by the profile itself (a rule Linker cannot
// read, as after a hand edit; a rule naming a line that is gone no longer
// breaks it, see profile.GoneRef).
func newBrokenService(t *testing.T, how string) (s *Service, coreOn, proxyOn *bool) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(groupProfile+"tun: true\nallow_lan: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var on, proxy, reject bool
	s, err := New(Config{Home: home, Core: rejectingCore{fakeCore: fakeCore{on: &on}, reject: &reject}, SystemProxy: countProxy{on: &proxy}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	if !on || !proxy {
		t.Fatal("not started")
	}
	switch how {
	case "core":
		reject = true
	case "profile":
		s.mu.Lock()
		s.prof.Rules = append([]string{"IP-ASN,invalid,DIRECT"}, s.prof.Rules...)
		s.mu.Unlock()
	}
	return s, &on, &proxy
}

func savedProfile(t *testing.T, s *Service) *profile.Profile {
	t.Helper()
	p, err := profile.Load(s.profilePath())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Turning things off goes back to a safe state, so it works even when the
// profile does not build: the change is saved and a core that cannot be
// reloaded without it is stopped (system proxy off). Turning things on is
// checked as usual.
func TestSafeOffWithABrokenProfile(t *testing.T) {
	off, on := false, true
	ops := []struct {
		name  string
		do    func(*Service) (api.Change, error)
		saved func(*profile.Profile) bool
		stops bool // the core is stopped
	}{
		{"enhanced mode off", func(s *Service) (api.Change, error) { return s.SetTUN(api.TUNRequest{Enabled: false}) },
			func(p *profile.Profile) bool { return !p.TUN }, true},
		{"IPv6 off", func(s *Service) (api.Change, error) { return s.PatchSettings(api.SettingsPatch{IPv6: &off}) },
			func(p *profile.Profile) bool { return p.IPv6Off() }, true},
		{"LAN access off", func(s *Service) (api.Change, error) { return s.PatchSettings(api.SettingsPatch{AllowLAN: &off}) },
			func(p *profile.Profile) bool { return !p.AllowLAN }, true},
		{"system proxy off", func(s *Service) (api.Change, error) {
			return s.SetSystemProxy(api.SystemProxyRequest{Enabled: false})
		}, nil, false},
		{"core stop", func(s *Service) (api.Change, error) { return s.Stop() }, nil, true},
	}
	for _, how := range []string{"core", "profile"} {
		for _, op := range ops {
			t.Run(how+"/"+op.name, func(t *testing.T) {
				s, coreOn, proxyOn := newBrokenService(t, how)
				ch, err := op.do(s)
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				if !ch.Applied {
					t.Fatalf("not applied: %+v", ch)
				}
				if op.saved != nil {
					if !op.saved(savedProfile(t, s)) {
						t.Fatal("the change was not saved")
					}
					if !strings.Contains(strings.Join(ch.Warnings, "\n"), "does not build") {
						t.Errorf("no warning about the profile: %q", ch.Warnings)
					}
				}
				if op.stops {
					if *coreOn || *proxyOn || s.Status().Running {
						t.Fatalf("core %v, system proxy %v: want both off", *coreOn, *proxyOn)
					}
				} else if *proxyOn {
					t.Fatal("system proxy still on")
				}
			})
		}
	}

	// Turning on still needs a profile that builds.
	t.Run("on is checked", func(t *testing.T) {
		s, coreOn, _ := newBrokenService(t, "core")
		if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &off}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &on}); err == nil {
			t.Fatal("IPv6 on was not checked")
		}
		if _, err := s.Start(api.StartRequest{}); err == nil || *coreOn {
			t.Fatal("started with a profile the core rejects")
		}
		if !savedProfile(t, s).IPv6Off() {
			t.Fatal("a refused change was saved")
		}
	})
	// Turning off one thing and on another is not a safe change.
	t.Run("mixed is checked", func(t *testing.T) {
		s, _, _ := newBrokenService(t, "profile")
		listen := "127.0.0.1:27996"
		if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &off, Listen: &listen}); err == nil {
			t.Fatal("a change that also moves the port was not checked")
		}
	})
}

// A safe change with a profile that builds reloads as before.
func TestSafeOffReloadsWhenTheProfileBuilds(t *testing.T) {
	s, coreOn, _ := newBrokenService(t, "")
	ch, err := s.SetTUN(api.TUNRequest{Enabled: false})
	if err != nil || !ch.Reloaded || !*coreOn {
		t.Fatalf("reloaded %v, core %v, err %v", ch.Reloaded, *coreOn, err)
	}
	if len(ch.Warnings) > 0 {
		t.Fatalf("warnings: %q", ch.Warnings)
	}
}

// The status shows the saved profile's state, not the old profile's
// warnings; an event says the core was stopped, and only when it ran.
func TestSafeOffStatusAndEvents(t *testing.T) {
	off := false
	unbuilt := func(s *Service) int {
		n := 0
		for _, e := range s.Events(100).Events {
			if strings.Contains(e.Text, "does not build") {
				n++
				if e.Kind != "stop" || !strings.Contains(e.Text, "core was stopped") {
					t.Errorf("event %s: %q", e.Kind, e.Text)
				}
			}
		}
		return n
	}

	s, _, _ := newBrokenService(t, "profile")
	if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &off}); err != nil {
		t.Fatal(err)
	}
	if w := strings.Join(s.Status().Warnings, "\n"); !strings.Contains(w, "does not build") {
		t.Fatalf("status warnings: %q", w)
	}
	if n := unbuilt(s); n != 1 {
		t.Fatalf("%d events about the stopped core, want 1", n)
	}

	// Stopped first: turning something off stops nothing, so no event.
	s, _, _ = newBrokenService(t, "profile")
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if n := unbuilt(s); n != 0 {
		t.Fatalf("%d events about stopping a core that was not running", n)
	}
	if w := strings.Join(s.Status().Warnings, "\n"); !strings.Contains(w, "does not build") {
		t.Fatalf("status warnings: %q", w)
	}
}

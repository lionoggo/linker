package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

func captureService(t *testing.T, sys *osProxyState) (*Service, *bool) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(groupProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	on := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: sys})
	if err != nil {
		t.Fatal(err)
	}
	return s, &on
}

func hasEvent(s *Service, text string) bool {
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, text) {
			return true
		}
	}
	return false
}

// Windows ended Linker without a clean quit (sign-out, shutdown) while it
// ran with the system proxy on: Shutdown never set ResumeSystemProxy. The
// next start brings the system proxy back with the core, instead of
// running with nothing sending it traffic.
func TestResumeAfterAnUncleanExitTurnsTheSystemProxyBackOn(t *testing.T) {
	sys := &osProxyState{}
	s, _ := captureService(t, sys)
	s.mu.Lock()
	s.st.Running, s.st.SystemProxy, s.st.ResumeSystemProxy = true, true, false
	s.mu.Unlock()
	if err := s.Resume(); err != nil {
		t.Fatal(err)
	}
	if !sys.st.Enabled || sys.st.Server != "127.0.0.1:27995" {
		t.Fatalf("system proxy after resume: %+v", sys.st)
	}
	if c := s.Status().Capture; c != api.CaptureSystemProxy {
		t.Fatalf("capture %q", c)
	}

	// Off before the exit: it stays off.
	sys2 := &osProxyState{}
	s2, _ := captureService(t, sys2)
	s2.mu.Lock()
	s2.st.Running, s2.st.SystemProxy = true, false
	s2.mu.Unlock()
	if err := s2.Resume(); err != nil {
		t.Fatal(err)
	}
	if sys2.st.Enabled {
		t.Fatalf("a system proxy that was off came back on: %+v", sys2.st)
	}
	if c := s2.Status().Capture; c != api.CaptureNone {
		t.Fatalf("capture without system proxy or TUN: %q", c)
	}
}

// Status.Capture: what sends traffic to a running Linker.
func TestCapture(t *testing.T) {
	sys := &osProxyState{}
	s, _ := captureService(t, sys)
	if c := s.Status().Capture; c != "" {
		t.Fatalf("off: %q", c)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if c := s.Status().Capture; c != api.CaptureNone {
		t.Fatalf("on, no proxy: %q", c)
	}
	sys.st = sysproxy.Status{Enabled: true, Server: "127.0.0.1:8888"}
	s.forgetSystemProxy()
	if c := s.Status().Capture; c != api.CaptureNone {
		t.Fatalf("another program's proxy: %q", c)
	}
	if _, err := s.SetSystemProxy(api.SystemProxyRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if c := s.Status().Capture; c != api.CaptureSystemProxy {
		t.Fatalf("system proxy on: %q", c)
	}
	s.mu.Lock()
	s.prof.TUN = true
	s.mu.Unlock()
	if c := s.Status().Capture; c != api.CaptureTUN {
		t.Fatalf("enhanced mode: %q", c)
	}
}

// The system proxy Linker turned on was turned off outside it: put back,
// at most proxyReapplyMax times an hour. Pointing at another program's
// proxy: left alone.
func TestSystemProxyTurnedOffOutsideLinker(t *testing.T) {
	sys := &osProxyState{}
	s, _ := captureService(t, sys)
	if _, err := s.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.checkSystemProxy(now) // still on: nothing to do
	if len(s.proxyReapplied) != 0 {
		t.Fatal("re-applied a proxy that was on")
	}
	for i := 0; i < proxyReapplyMax; i++ {
		sys.st = sysproxy.Status{} // e.g. Windows' ProxyEnable reset to 0
		s.checkSystemProxy(now.Add(time.Duration(i) * time.Minute))
		if !sys.st.Enabled || sys.st.Server != "127.0.0.1:27995" {
			t.Fatalf("turn %d: not turned back on: %+v", i, sys.st)
		}
	}
	if !hasEvent(s, "turned off outside Linker: turned it back on") {
		t.Error("no event for the re-apply")
	}
	sys.st = sysproxy.Status{}
	s.checkSystemProxy(now.Add(10 * time.Minute))
	if sys.st.Enabled || s.st.SystemProxy {
		t.Fatalf("kept fighting: %+v, linker's %v", sys.st, s.st.SystemProxy)
	}
	if !hasEvent(s, "keeps being turned off") || s.Status().Capture != api.CaptureNone {
		t.Fatal("giving up is not said, or Home is not told")
	}

	// Another program's proxy: left as it is.
	sys2 := &osProxyState{}
	s2, _ := captureService(t, sys2)
	if _, err := s2.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	sys2.st = sysproxy.Status{Enabled: true, Server: "127.0.0.1:8888"}
	s2.checkSystemProxy(time.Now())
	if sys2.st.Server != "127.0.0.1:8888" || s2.st.SystemProxy {
		t.Fatalf("another program's proxy: %+v, linker's %v", sys2.st, s2.st.SystemProxy)
	}
	if !hasEvent(s2, "another program's proxy") {
		t.Error("no event")
	}
	// Stopping Linker then leaves that proxy alone too.
	before := sys2.disabled
	if _, err := s2.Stop(); err != nil {
		t.Fatal(err)
	}
	if sys2.disabled != before {
		t.Error("stop turned off another program's proxy")
	}
}

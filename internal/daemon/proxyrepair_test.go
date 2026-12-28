package daemon

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/sysproxy"
)

// osProxyState is the OS proxy as a test sees it.
type osProxyState struct {
	st       sysproxy.Status
	disabled int
}

func (p *osProxyState) Enable(host string, port int) error {
	p.st = sysproxy.Status{Enabled: true, Server: net.JoinHostPort(host, strconv.Itoa(port))}
	return nil
}
func (p *osProxyState) Disable() error                { p.st = sysproxy.Status{}; p.disabled++; return nil }
func (p *osProxyState) Get() (sysproxy.Status, error) { return p.st, nil }

// portBusyCore cannot start: its port is taken.
type portBusyCore struct{ fakeCore }

func (portBusyCore) Start([]byte) error {
	return errors.New("sing-box start: listen tcp 127.0.0.1:27995: bind: address already in use")
}

// A Linker killed while the system proxy was on left the OS pointing at
// its port. When the next start cannot bring the core up, the system
// proxy is turned off, so the computer is not left offline; and it is
// left alone when it points elsewhere.
func TestResumeRepairsADeadSystemProxy(t *testing.T) {
	for _, c := range []struct {
		name   string
		server string
		want   bool // turned off
	}{
		{"points at Linker's port", "127.0.0.1:27995", true},
		{"localhost spelling", "localhost:27995", true},
		{"another program's proxy", "127.0.0.1:8888", false},
	} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(groupProfile), 0o600); err != nil {
			t.Fatal(err)
		}
		on := false
		sys := &osProxyState{st: sysproxy.Status{Enabled: true, Server: c.server}}
		s, err := New(Config{Home: home, Core: portBusyCore{fakeCore{on: &on}}, SystemProxy: sys})
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		s.st.Running, s.st.ResumeSystemProxy, s.st.SystemProxy = true, true, true
		s.mu.Unlock()
		if err := s.Resume(); err == nil {
			t.Fatalf("%s: the busy core started", c.name)
		}
		if got := sys.disabled > 0; got != c.want {
			t.Errorf("%s: turned off %v, want %v (now %+v)", c.name, got, c.want, sys.st)
		}
		if c.want {
			found := false
			for _, e := range s.Events(0).Events {
				found = found || strings.Contains(e.Text, "turned it off so this computer stays online")
			}
			if !found {
				t.Errorf("%s: no event", c.name)
			}
		}
	}
}

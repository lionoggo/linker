package daemon

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// deniedProxy is macOS refusing a user who is not an administrator.
type deniedProxy struct {
	err error
	st  *sysproxy.Status
}

func (p deniedProxy) Enable(string, int) error      { return p.err }
func (p deniedProxy) Disable() error                { return p.err }
func (p deniedProxy) Get() (sysproxy.Status, error) { return *p.st, nil }

// Turning the system proxy on or off where macOS asks for an
// administrator fails with sysproxy.admin, a suggestion and not
// retryable; any other failure keeps no reason.
func TestSystemProxyAdminRequired(t *testing.T) {
	denied := fmt.Errorf("networksetup -setwebproxy: %w: ** Error: Command requires admin privileges.", sysproxy.ErrAdminRequired)
	for _, c := range []struct {
		name   string
		sys    error
		reason string
	}{
		{"the user may", nil, ""},
		{"an administrator is asked for", denied, api.ReasonSysProxyAdmin},
		{"another failure", errors.New("no such service"), "other"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newGroupService(t)
			s.sys = deniedProxy{c.sys, &sysproxy.Status{}}
			check := func(want bool, err error) {
				t.Helper()
				var e *api.Error
				switch {
				case c.reason == "":
					if err != nil || s.st.SystemProxy != want {
						t.Fatalf("%v, on %v", err, s.st.SystemProxy)
					}
				case !errors.As(err, &e):
					t.Fatalf("%#v", err)
				case c.reason == "other":
					if e.ReasonCode != "" {
						t.Fatalf("%+v", e)
					}
				case e.ReasonCode != c.reason || e.Code != api.CodeUnavailable || e.Retryable || !strings.Contains(e.Suggestion, "enhanced mode") || !strings.Contains(e.Message, "administrator"):
					t.Fatalf("%+v", e)
				}
			}
			_, err := s.SetSystemProxy(api.SystemProxyRequest{Enabled: true})
			check(true, err)
			s.st.SystemProxy = true
			_, err = s.SetSystemProxy(api.SystemProxyRequest{Enabled: false})
			check(false, err)
		})
	}
}

// Turning Linker on says why its system proxy did not come on.
func TestStartSaysWhyTheSystemProxyIsOff(t *testing.T) {
	s := newGroupService(t)
	s.sys = deniedProxy{sysproxy.ErrAdminRequired, &sysproxy.Status{}}
	ch, err := s.Start(api.StartRequest{SystemProxy: true})
	if err != nil || ch.SystemProxyReason != api.ReasonSysProxyAdmin || len(ch.Warnings) == 0 || !ch.Applied {
		t.Fatalf("%v %+v", err, ch)
	}
	if s.st.SystemProxy {
		t.Fatal("the system proxy is recorded as on")
	}
	// Any other failure is a warning without a reason, as before.
	s = newGroupService(t)
	s.sys = deniedProxy{errors.New("no such service"), &sysproxy.Status{}}
	if ch, err = s.Start(api.StartRequest{SystemProxy: true}); err != nil || ch.SystemProxyReason != "" || len(ch.Warnings) == 0 {
		t.Fatalf("%v %+v", err, ch)
	}
}

package daemon

import (
	"errors"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/sysproxy"
)

// countingProxy counts how often the OS proxy settings are read.
type countingProxy struct {
	nopProxy
	reads int
	err   error
}

func (p *countingProxy) Get() (sysproxy.Status, error) {
	p.reads++
	return sysproxy.Status{}, p.err
}

// The tray asks for the status every second; reading the OS proxy starts
// processes, so a reading is kept, a failed one too.
func TestSystemProxyStatusIsReadRarely(t *testing.T) {
	for _, err := range []error{nil, errors.New("networksetup failed")} {
		p := &countingProxy{err: err}
		s := &Service{sys: p}
		ask := func(want int) {
			t.Helper()
			if got := s.systemProxyStatus(); (got == nil) != (err != nil) {
				t.Fatalf("err %v: status %+v", err, got)
			}
			if p.reads != want {
				t.Fatalf("err %v: %d reads, want %d", err, p.reads, want)
			}
		}
		ask(1)
		ask(1)
		s.spAt = time.Now().Add(-systemProxyTTL)
		ask(2)
		s.forgetSystemProxy()
		ask(3)
		s.rememberSystemProxy(sysproxy.Status{Enabled: true})
		if got := s.systemProxyStatus(); got == nil || !got.Enabled || p.reads != 3 {
			t.Fatalf("remembered reading: %+v after %d reads", got, p.reads)
		}
	}
}

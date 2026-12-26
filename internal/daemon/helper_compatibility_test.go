package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// statusHelperCore is a core that reads its Linker Helper's state at once.
type statusHelperCore struct {
	helperCore
	status core.HelperStatus
	err    error
}

func (c statusHelperCore) HelperStatus(context.Context) (core.HelperStatus, error) {
	return c.status, c.err
}

// The Helper's code (its revision) says whether an update is due, not the
// Linker release it comes from; only one that cannot run this Linker's core
// is "outdated". helper_stale follows helper_update.
func TestHelperStatusSeparatesUpdateFromCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status core.HelperStatus
		err    error
		want   string
		update bool
	}{
		{"same code of another release", core.HelperStatus{Compatible: true, Linker: "another-build"}, nil, "ready", false},
		{"other code, usable", core.HelperStatus{Compatible: true, Outdated: true}, nil, "ready", true},
		{"incompatible", core.HelperStatus{Outdated: true}, nil, "outdated", true},
		{"unreachable", core.HelperStatus{}, errors.New("unreachable"), "missing", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			on := true
			c := statusHelperCore{helperCore: helperCore{fakeCore: fakeCore{on: &on}, ready: true}, status: tc.status, err: tc.err}
			s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			s.prof.TUN, s.st.Running = true, true
			s.mu.Unlock()
			st := s.Status()
			if st.Helper != tc.want || st.HelperUpdate != tc.update || st.HelperStale != (st.TUN && st.Running && tc.update) {
				t.Fatalf("helper %s, update %t, stale %t (tun %t, running %t); want %s, update %t", st.Helper, st.HelperUpdate, st.HelperStale, st.TUN, st.Running, tc.want, tc.update)
			}
			if !on {
				t.Fatal("the status read stopped the running core")
			}
		})
	}
}

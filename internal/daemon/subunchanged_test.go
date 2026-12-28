package daemon

import (
	"context"
	"net/http"
	"net/netip"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// startCountingCore counts its starts: each one ends the open connections.
type startCountingCore struct {
	fakeCore
	starts *int
}

func (c startCountingCore) Start(b []byte) error { *c.starts++; return c.fakeCore.Start(b) }

// An update that brings the same lines leaves the core running.
func TestUnchangedSubscriptionDoesNotRestartTheCore(t *testing.T) {
	lines := []string{"HK-1", "JP-1"}
	p := &panel{answer: func(_ string, w http.ResponseWriter) { w.Write([]byte(providerYAML(lines...))) }}
	u := p.start(t)
	on, starts := false, 0
	s, err := New(Config{Home: t.TempDir(), Core: startCountingCore{fakeCore{on: &on}, &starts}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return map[netip.Addr]string{}, nil }
	if err := addSub(t, s, u); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	update := func(want int) {
		t.Helper()
		res, err := s.UpdateSubscriptions(context.Background(), nil)
		if err != nil || res[0].Error != "" {
			t.Fatalf("update: %v %+v", err, res)
		}
		if starts != want {
			t.Fatalf("core started %d times, want %d", starts, want)
		}
	}
	update(1)
	update(1)
	lines = []string{"HK-1", "JP-1", "US-1"}
	update(2)
	update(2)
}

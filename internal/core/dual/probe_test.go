package dual

import (
	"context"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type probeFake struct {
	fake
	name string
}

func (f *probeFake) Probe(context.Context, string, core.ProbeRequest) (core.ProbeResponse, error) {
	return core.ProbeResponse{FinalURL: f.name}, nil
}

// Probes go to the core in use.
func TestProbeFollowsCurrentCore(t *testing.T) {
	local, remote := &probeFake{name: "local"}, &probeFake{name: "remote"}
	d := New(local, remote)
	if r, _ := d.Probe(context.Background(), "n", core.ProbeRequest{}); r.FinalURL != "local" {
		t.Fatalf("got %q", r.FinalURL)
	}
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	if r, _ := d.Probe(context.Background(), "n", core.ProbeRequest{}); r.FinalURL != "remote" {
		t.Fatalf("got %q", r.FinalURL)
	}
	if _, err := New(&fake{}, nil).Probe(context.Background(), "n", core.ProbeRequest{}); err == nil {
		t.Fatal("a core without probes answered")
	}
}

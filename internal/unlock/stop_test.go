package unlock_test

import (
	"context"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/unlock"
	ut "github.com/chenhg5/linker/internal/unlock/unlocktest"
)

// A run stopped mid-way stops at once: a check between its steps (or
// before a region lookup) is canceled, not finished, and asks nothing
// more.
func TestStopMidway(t *testing.T) {
	l := builtin(t)
	p := ut.New(t, map[string]ut.Routes{"a": ut.NetflixOriginals("US"), "b": ut.ChatGPTAvailable("US")})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := fast(p)
	e.Concurrency = 1
	p.Before = func(string, core.ProbeRequest) { cancel() } // stop during the first request
	var mu sync.Mutex
	got := map[string]api.UnlockResult{}
	e.Run(ctx, []unlock.Check{{Line: "a", Target: l.Target("netflix")}, {Line: "b", Target: l.Target("chatgpt")}},
		func(c unlock.Check, r api.UnlockResult) { mu.Lock(); got[c.Line] = r; mu.Unlock() })
	for line, r := range got {
		if r.Status != "error" || r.Error != api.UnlockCanceled {
			t.Fatalf("%s: %+v", line, r)
		}
	}
	if len(got) != 2 || p.Calls("") != 1 {
		t.Fatalf("%d results after %d requests", len(got), p.Calls(""))
	}
}

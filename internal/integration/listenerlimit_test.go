package integration

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// TestListenerLimitThroughCLI: a listener's speed cap is set, kept when a
// change leaves it out, compiled for the core, and removed with zeros.
func TestListenerLimitThroughCLI(t *testing.T) {
	h := newHarness(t)
	port := strconv.Itoa(freePort(t))
	listeners := func() []profile.Listener {
		var l api.ListenerList
		h.ok(&l, "listener", "list")
		return l.Listeners
	}
	compiledLimits := func() map[string]core.Limit {
		var compiled map[string]json.RawMessage
		h.ok(&compiled, "profile", "compile")
		var out map[string]core.Limit
		if raw, ok := compiled[core.KeyLimits]; ok {
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}

	var ch api.Change
	h.ok(&ch, "listener", "add", "--name", "dl", "--listen", "127.0.0.1:"+port, "--limit-down", "20", "--limit-up", "0.5")
	if l := listeners(); len(l) != 1 || l[0].Limit == nil || l[0].Limit.Down != 20 || l[0].Limit.Up != 0.5 {
		t.Fatalf("set: %+v", l)
	}
	if got := compiledLimits(); got[profile.ListenerTag("dl")] != (core.Limit{Down: 2_500_000, Up: 62_500}) {
		t.Fatalf("compiled: %+v", got)
	}

	// A change that leaves the limit out keeps it (as an older app would).
	h.ok(&ch, "listener", "add", "--name", "dl", "--listen", "127.0.0.1:"+port, "--policy", "DIRECT")
	if l := listeners(); l[0].Limit == nil || l[0].Limit.Down != 20 || l[0].Policy != "DIRECT" {
		t.Fatalf("kept: %+v", l)
	}

	for _, bad := range [][]string{{"--limit-down", "fast"}, {"--limit-down", "-1"}, {"--limit-up", "0.01"}, {"--limit-down", "200000"}} {
		args := append([]string{"listener", "add", "--name", "dl", "--listen", "127.0.0.1:" + port}, bad...)
		if code, out, errs := h.run(args...); code == 0 {
			t.Errorf("%v taken: %s %s", bad, out, errs)
		}
	}

	h.ok(&ch, "listener", "add", "--name", "dl", "--listen", "127.0.0.1:"+port, "--limit-down", "0", "--limit-up", "0")
	if l := listeners(); l[0].Limit != nil {
		t.Fatalf("removed: %+v", l[0].Limit)
	}
	if got := compiledLimits(); len(got) != 0 {
		t.Fatalf("compiled after removal: %+v", got)
	}
}

package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// Windows replaces no file that another handle has open. An update waits for
// a reader that is soon done. Behind one that stays, it fails for that list
// alone: the copy in use is kept, and the next update brings the new one.
// The core, which runs in this process, starts over in neither case.
func TestRuleSetHeldOpen(t *testing.T) {
	r := newInPlaceRigWith(t, func(c updatingHelper) core.Core { return ownFilesCore{c} }, "Ads")
	path := ruleListFile(r.ruleListBase("Ads"), "binary")
	stored := func() string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	hold := func() *os.File {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}

	v1, f := stored(), hold()
	time.AfterFunc(100*time.Millisecond, func() { _ = f.Close() })
	r.serve("Ads", "v2.example")
	if res := r.update("held for a moment", true, 0).Results[0]; res.Error != "" || !res.Changed {
		t.Fatalf("%+v", res)
	}
	v2 := stored()
	if v2 == v1 {
		t.Fatal("still the old copy")
	}

	f = hold()
	r.serve("Ads", "v3.example")
	if res := r.update("held all along", true, 0).Results[0]; res.Error == "" || res.Changed {
		t.Fatalf("%+v", res)
	}
	if stored() != v2 {
		t.Fatal("the copy in use was not kept")
	}
	if left, err := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); err != nil || len(left) > 0 {
		t.Fatalf("left behind: %q %v", left, err)
	}
	_ = f.Close()
	if res := r.update("the next update", true, 0).Results[0]; res.Error != "" || !res.Changed || stored() == v2 {
		t.Fatalf("%+v", res)
	}
}

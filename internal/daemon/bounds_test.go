package daemon

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// TestAppTrackerIsBounded: past maxApps the apps seen longest ago go;
// the ones seen lately stay.
func TestAppTrackerIsBounded(t *testing.T) {
	var a appTracker
	t0 := time.Now()
	for i := 0; i < maxApps+50; i++ {
		a.observe([]core.Connection{{Process: fmt.Sprintf("/tmp/go-build%d/exe/main", i)}}, t0.Add(time.Duration(i)*time.Second))
	}
	if len(a.apps) != maxApps {
		t.Fatalf("%d apps kept, want %d", len(a.apps), maxApps)
	}
	if _, ok := a.apps["/tmp/go-build0/exe/main"]; ok {
		t.Error("the app seen longest ago was kept")
	}
	if _, ok := a.apps[fmt.Sprintf("/tmp/go-build%d/exe/main", maxApps+49)]; !ok {
		t.Error("the latest app was forgotten")
	}
	// Seeing an old app again keeps it.
	a.observe([]core.Connection{{Process: "/tmp/go-build50/exe/main"}}, t0.Add(time.Hour))
	a.observe([]core.Connection{{Process: "/tmp/new"}}, t0.Add(time.Hour))
	if _, ok := a.apps["/tmp/go-build50/exe/main"]; !ok {
		t.Error("an app seen again was forgotten")
	}
}

// TestRegionCacheIsBounded: past maxRegions the regions measured longest
// ago go, in memory, on disk and when an oversized file is read.
func TestRegionCacheIsBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "regions.json")
	var c regionCache
	c.load(path)
	t0 := time.Now().UTC()
	for i := 0; i < maxRegions+10; i++ {
		c.m[fmt.Sprintf("node %d", i)] = api.Region{Country: "JP", CheckedAt: t0.Add(time.Duration(i) * time.Second)}
	}
	c.put("latest", api.Region{Country: "HK", CheckedAt: t0.Add(time.Hour)})
	if len(c.m) != maxRegions {
		t.Fatalf("%d regions kept, want %d", len(c.m), maxRegions)
	}
	if _, ok := c.m["node 0"]; ok {
		t.Error("the region measured longest ago was kept")
	}
	if _, ok := c.m["latest"]; !ok {
		t.Error("the region just measured was forgotten")
	}
	var again regionCache
	again.load(path)
	if len(again.m) != maxRegions {
		t.Fatalf("on disk: %d regions", len(again.m))
	}

	// A file written before the bound is trimmed when read.
	big := map[string]api.Region{}
	for i := 0; i < maxRegions+5; i++ {
		big[fmt.Sprintf("n%d", i)] = api.Region{Country: "US", CheckedAt: t0.Add(time.Duration(i) * time.Second)}
	}
	b, _ := json.Marshal(big)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	var old regionCache
	old.load(path)
	if len(old.m) != maxRegions {
		t.Fatalf("old file: %d regions kept", len(old.m))
	}
}

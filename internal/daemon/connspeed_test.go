package daemon

import (
	"net/url"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Speed is the byte delta between samples, smoothed over about three of
// them; a first sample uses the time since the connection started; a
// sample right after another does not move it; a closed connection has
// none.
func TestConnSpeed(t *testing.T) {
	var c connSpeed
	t0 := time.Unix(1000, 0)
	conn := func(up, down int64) []core.Connection {
		return []core.Connection{{ID: "x", Start: t0, Upload: up, Download: down}}
	}
	// First seen 2 s after it started, with 2000 down: 1000 B/s.
	c.observe(conn(200, 2000), t0.Add(2*time.Second))
	if up, down, ok := c.of("x"); !ok || up != 100 || down != 1000 {
		t.Fatalf("first: %d %d %v", up, down, ok)
	}
	// 2 s later, +8000 down (4000 B/s): halfway between 1000 and 4000.
	c.observe(conn(200, 10000), t0.Add(4*time.Second))
	if _, down, _ := c.of("x"); down != 2500 {
		t.Fatalf("smoothed down = %d, want 2500", down)
	}
	// A refresh 100 ms later with a burst does not count.
	c.observe(conn(200, 50000), t0.Add(4100*time.Millisecond))
	if _, down, _ := c.of("x"); down != 2500 {
		t.Fatalf("a sample too close moved it: %d", down)
	}
	// The burst is not lost: the next sample counts it over the 2 s since
	// the last one that did (40000 B: 20000 B/s, smoothed to 11250).
	c.observe(conn(200, 50000), t0.Add(6*time.Second))
	if _, down, _ := c.of("x"); down != 11250 {
		t.Fatalf("after the burst: %d, want 11250", down)
	}
	// Idle: it falls by half each sample.
	c.observe(conn(200, 50000), t0.Add(8*time.Second))
	if _, down, _ := c.of("x"); down != 5625 {
		t.Fatalf("idle: %d, want 5625", down)
	}
	// Closed: gone.
	c.observe(nil, t0.Add(10*time.Second))
	if _, _, ok := c.of("x"); ok {
		t.Fatal("a closed connection has a speed")
	}
	// Seen at its start: no speed until a second sample.
	c.observe([]core.Connection{{ID: "y", Start: t0.Add(20 * time.Second), Download: 10}}, t0.Add(20*time.Second))
	if _, _, ok := c.of("y"); ok {
		t.Fatal("speed from no time at all")
	}
}

// GET /v1/requests/apps sums the rows by app: open connections and their
// speed, all rows' bytes; fastest first, or by total. Open rows of
// GET /v1/requests carry their speed; closed ones none.
func TestRequestApps(t *testing.T) {
	s, h := newHistService(t)
	now := time.Now()
	chrome := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	curl := "/usr/bin/curl"
	h.closed = []core.Connection{
		{ID: "old", Host: "big.example", Process: curl, Chain: []string{"DIRECT"}, Download: 900000, Start: now.Add(-time.Minute), End: now.Add(-50 * time.Second)},
	}
	h.open = []core.Connection{
		{ID: "a", Host: "video.example", Process: chrome, Chain: []string{"Proxy", "jp"}, Download: 1000, Start: now.Add(-10 * time.Second)},
		{ID: "b", Host: "api.example", Process: chrome, Chain: []string{"Proxy", "jp"}, Upload: 100, Start: now.Add(-10 * time.Second)},
	}
	s.sampleUsage(now)
	// Two seconds later Chrome's video connection moved 400 kB.
	h.open[0].Download += 400000
	s.sampleUsage(now.Add(2 * time.Second))

	apps := func(q string) []api.RequestApp {
		v, _ := url.ParseQuery(q)
		l, err := s.RequestApps(v)
		if err != nil {
			t.Fatal(err)
		}
		return l.Apps
	}
	got := apps("")
	if len(got) != 2 || got[0].App != "Google Chrome" || got[0].Active != 2 || got[0].DownBps < 100000 {
		t.Fatalf("by speed: %+v", got)
	}
	if got[1].Active != 0 || got[1].DownBps != 0 || got[1].Download != 900000 {
		t.Fatalf("curl (closed only): %+v", got[1])
	}
	if got := apps("sort=total"); got[0].Process != curl {
		t.Fatalf("by total: %+v", got)
	}
	if got := apps("app=chrome"); len(got) != 1 {
		t.Fatalf("app filter: %+v", got)
	}
	if _, err := s.RequestApps(url.Values{"sort": {"fast"}}); err == nil {
		t.Fatal("unknown sort accepted")
	}
	l := reqs(t, s, "")
	for _, r := range l.Requests {
		if r.ID == "a" && r.DownBps == 0 {
			t.Errorf("open row without speed: %+v", r)
		}
		if !r.Active && (r.UpBps != 0 || r.DownBps != 0) {
			t.Errorf("closed row with speed: %+v", r)
		}
	}
}

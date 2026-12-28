package unlock_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/unlock"
	ut "github.com/chenhg5/linker/internal/unlock/unlocktest"
)

func builtin(t *testing.T) *unlock.List {
	t.Helper()
	l, err := unlock.Builtin()
	if err != nil {
		t.Fatalf("the built-in list is refused: %v", err)
	}
	return l
}

// The built-in list passes the same strict loader as a downloaded one.
func TestBuiltinListPassesTheLimits(t *testing.T) {
	l := builtin(t)
	var ids []string
	for _, tg := range l.Targets {
		ids = append(ids, tg.ID)
	}
	if strings.Join(ids, ",") != "netflix,disney-plus,youtube-premium,chatgpt,claude,gemini" {
		t.Fatalf("services: %v", ids)
	}
	if _, err := unlock.Parse(unlock.BuiltinYAML()); err != nil {
		t.Fatal(err)
	}
	if len(unlock.BuiltinYAML()) > unlock.MaxListBytes {
		t.Fatal("the built-in list is over the size limit")
	}
}

// run checks every service of l through each line and returns the
// results by line and service.
func run(t *testing.T, e *unlock.Engine, l *unlock.List, lines ...string) map[string]map[string]api.UnlockResult {
	t.Helper()
	var checks []unlock.Check
	for _, line := range lines {
		for _, tg := range l.Targets {
			checks = append(checks, unlock.Check{Line: line, Target: tg})
		}
	}
	var mu sync.Mutex
	out := map[string]map[string]api.UnlockResult{}
	e.Run(context.Background(), checks, func(c unlock.Check, r api.UnlockResult) {
		mu.Lock()
		defer mu.Unlock()
		if out[c.Line] == nil {
			out[c.Line] = map[string]api.UnlockResult{}
		}
		out[c.Line][c.Target.ID] = r
	})
	return out
}

// fast is an engine with no waiting between requests.
func fast(p core.Prober) *unlock.Engine {
	return &unlock.Engine{Prober: p, MinGap: time.Microsecond, MaxGap: 2 * time.Microsecond, Timeout: 2 * time.Second}
}

func res(status, region string) api.UnlockResult {
	return api.UnlockResult{Status: status, Region: region}
}

// The built-in list read against answers shaped like each service's.
func TestBuiltinListAgainstFixtures(t *testing.T) {
	l := builtin(t)
	cases := []struct {
		name   string
		routes ut.Routes
		want   map[string]api.UnlockResult
	}{
		{"everything in the US", ut.Everything("US", "USA"), map[string]api.UnlockResult{
			"netflix": res("available", "US"), "disney-plus": res("available", "US"), "youtube-premium": res("available", "US"),
			"chatgpt": res("available", "US"), "claude": res("available", "US"), "gemini": res("available", "US")}},
		{"everything in Japan", ut.Everything("JP", "JPN"), map[string]api.UnlockResult{
			"netflix": res("available", "JP"), "disney-plus": res("available", "JP"), "youtube-premium": res("available", "JP"),
			"chatgpt": res("available", "JP"), "claude": res("available", "JP"), "gemini": res("available", "JP")}},
		{"Hong Kong", ut.Merge(ut.NetflixOriginals("HK"), ut.DisneyUnavailable(), ut.YouTubeBlocked("HK"), ut.ChatGPTBlocked("HK"),
			ut.ClaudeUnavailable("HK"), ut.GeminiPage("HKG")), map[string]api.UnlockResult{
			"netflix": res("partial", "HK"), "disney-plus": res("blocked", ""), "youtube-premium": res("blocked", ""),
			"chatgpt": res("blocked", ""), "claude": res("blocked", ""), "gemini": res("blocked", "HK")}},
		{"Europe asks for consent", ut.Merge(ut.YouTubeConsent("DE"), ut.GeminiConsent("FR")), map[string]api.UnlockResult{
			"youtube-premium": res("available", "DE"), "gemini": res("available", "FR")}},
		{"blocked addresses", ut.Merge(ut.NetflixBlocked(), ut.ClaudeChallenge("RU")), map[string]api.UnlockResult{
			"netflix": res("blocked", ""), "claude": res("blocked", "RU")}},
		{"a challenge in a served region", ut.ClaudeChallenge("SG"), map[string]api.UnlockResult{"claude": res("available", "SG")}},
		{"US originals only: region from the not-found page", ut.NetflixOriginals("US"), map[string]api.UnlockResult{"netflix": res("partial", "US")}},
		{"a page longer than the check reads", ut.YouTubeHuge("US"), map[string]api.UnlockResult{"youtube-premium": res("unknown", "")}},
		{"unrecognised pages", ut.Merge(ut.NetflixElsewhere(), ut.Unrecognised("www.disneyplus.com"), ut.Unrecognised("m.youtube.com"),
			ut.Unrecognised("api.openai.com"), ut.Unrecognised("gemini.google.com")), map[string]api.UnlockResult{
			"netflix": res("unknown", ""), "disney-plus": res("unknown", ""), "youtube-premium": res("unknown", ""),
			"chatgpt": res("unknown", ""), "gemini": res("unknown", "")}},
		{"AI without a known region", ut.Routes{"claude.ai/": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }},
			map[string]api.UnlockResult{"claude": res("unknown", "")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := ut.New(t, map[string]ut.Routes{"line": tc.routes})
			got := run(t, fast(p), l, "line")["line"]
			for id, want := range tc.want {
				g := got[id]
				if g.Status != want.Status || g.Region != want.Region {
					t.Errorf("%s = %s %s (%s), want %s %s", id, g.Status, g.Region, g.Error, want.Status, want.Region)
				}
				if g.CheckedAt.IsZero() {
					t.Errorf("%s: no time", id)
				}
			}
		})
	}
}

// A line that fails or does not answer in time is an error of that kind,
// never with an address.
func TestFailuresAreKindsOnly(t *testing.T) {
	l := builtin(t)
	p := ut.New(t, map[string]ut.Routes{"slow": ut.Hang("api.openai.com")})
	e := fast(p)
	e.Timeout = 200 * time.Millisecond
	got := run(t, e, &unlock.List{Version: 1, Targets: []*unlock.Target{l.Target("chatgpt")}}, "slow", "gone")
	if r := got["slow"]["chatgpt"]; r.Status != "error" || r.Error != api.UnlockTimeout || r.Cause != "" {
		t.Fatalf("slow: %+v", r)
	}
	if r := got["gone"]["chatgpt"]; r.Status != "error" || r.Error != api.UnlockFailed || r.Cause != api.UnlockCauseConnect {
		t.Fatalf("gone: %+v", r)
	}
}

// A prober that answers only once the request's time is up (an empty
// page, as a server can when the client hangs up) gets a timeout, not a
// check of that page.
func TestAnswerAfterTheDeadlineIsATimeout(t *testing.T) {
	l := builtin(t)
	e := fast(lateProber{})
	e.Timeout = 20 * time.Millisecond
	got := run(t, e, &unlock.List{Version: 1, Targets: []*unlock.Target{l.Target("chatgpt")}}, "late")
	if r := got["late"]["chatgpt"]; r.Status != "error" || r.Error != api.UnlockTimeout {
		t.Fatalf("late: %+v", r)
	}
}

type lateProber struct{}

func (lateProber) Probe(ctx context.Context, _ string, _ core.ProbeRequest) (core.ProbeResponse, error) {
	<-ctx.Done()
	return core.ProbeResponse{Status: http.StatusOK}, nil
}

// A service that answers 429, or whose own rule says to slow down, is not
// asked again in the run; its other checks are rate_limited.
func TestRateLimitStopsTheService(t *testing.T) {
	l := builtin(t)
	lines := map[string]ut.Routes{}
	var names []string
	for i := range 6 {
		n := "l" + string(rune('a'+i))
		names = append(names, n)
		lines[n] = ut.Merge(ut.RateLimited("api.openai.com"), ut.ClaudeAvailable("US"))
	}
	p := ut.New(t, lines)
	sub := &unlock.List{Version: 1, Targets: []*unlock.Target{l.Target("chatgpt"), l.Target("claude")}}
	var checks []unlock.Check
	for _, n := range names {
		for _, tg := range sub.Targets {
			checks = append(checks, unlock.Check{Line: n, Target: tg})
		}
	}
	var mu sync.Mutex
	got := map[string]api.UnlockResult{}
	limited := fast(p).Run(context.Background(), checks, func(c unlock.Check, r api.UnlockResult) {
		mu.Lock()
		got[c.Line+"/"+c.Target.ID] = r
		mu.Unlock()
	})
	if !slices.Equal(limited, []string{"chatgpt"}) {
		t.Fatalf("rate limited: %v", limited)
	}
	if n := p.Calls("api.openai.com"); n > unlock.DefaultPerTarget {
		t.Fatalf("asked a rate-limited service %d times", n)
	}
	for _, n := range names {
		if r := got[n+"/chatgpt"]; r.Status != "error" || r.Error != api.UnlockRateLimited {
			t.Fatalf("%s chatgpt: %+v", n, r)
		}
		if r := got[n+"/claude"]; r.Status != "available" {
			t.Fatalf("%s claude: %+v (another service goes on)", n, r)
		}
	}

	// The list's own "slow down" rule.
	own, err := unlock.Parse([]byte(`version: 1
targets:
  - id: svc
    name: Svc
    category: other
    steps:
      - request: {url: "https://svc.example.org/"}
        rules:
          - {status: [200], body: "busy", result: rate_limited}
          - {status: [200], result: available}
`))
	if err != nil {
		t.Fatal(err)
	}
	p = ut.New(t, map[string]ut.Routes{"a": {"svc.example.org/": func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("busy")) }}})
	e := fast(p)
	e.PerTarget = 1
	r := run(t, e, own, "a")
	if r["a"]["svc"].Error != api.UnlockRateLimited {
		t.Fatalf("slow-down rule: %+v", r)
	}
}

// fakeClock moves only when the engine sleeps.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	return nil
}

// lines makes n lines answering with routes.
func lines(n int, routes ut.Routes) (map[string]ut.Routes, []string) {
	m := map[string]ut.Routes{}
	var names []string
	for i := range n {
		name := fmt.Sprintf("line%02d", i)
		names = append(names, name)
		m[name] = routes
	}
	return m, names
}

// Requests to one service start 300–800 ms apart (random), on a clock
// that moves only when the engine waits.
func TestSpacing(t *testing.T) {
	l := builtin(t)
	clock := &fakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	m, names := lines(6, ut.NetflixOriginals("US"))
	p := ut.New(t, m)
	var mu sync.Mutex
	var starts []time.Time
	p.Before = func(string, core.ProbeRequest) {
		mu.Lock()
		starts = append(starts, clock.Now())
		mu.Unlock()
	}
	var rolls atomic.Int32
	// One at a time, so each request starts before the next is booked.
	e := &unlock.Engine{Prober: p, PerTarget: 1, Now: clock.Now, Sleep: clock.Sleep, Rand: func() float64 {
		return []float64{0, 0.5, 0.999}[rolls.Add(1)%3]
	}}
	got := run(t, e, &unlock.List{Version: 1, Targets: []*unlock.Target{l.Target("netflix")}}, names...)
	for _, n := range names {
		if r := got[n]["netflix"]; r.Status != "partial" || r.Region != "US" {
			t.Fatalf("%s: %+v", n, r)
		}
	}
	if len(starts) != 6*4 {
		t.Fatalf("%d requests", len(starts))
	}
	var gaps []time.Duration
	for i := 1; i < len(starts); i++ {
		gap := starts[i].Sub(starts[i-1])
		if gap < unlock.DefaultMinGap || gap > unlock.DefaultMaxGap {
			t.Fatalf("requests %d and %d %v apart", i-1, i, gap)
		}
		gaps = append(gaps, gap)
	}
	if slices.Min(gaps) == slices.Max(gaps) {
		t.Fatal("the gaps are not random")
	}
}

// At most two requests at once to one service, four overall.
func TestConcurrency(t *testing.T) {
	l := builtin(t)
	m, names := lines(8, ut.Everything("US", "USA"))
	p := ut.New(t, m)
	var mu sync.Mutex
	inFlight, maxInFlight := 0, 0
	per, maxPer := map[string]int{}, 0
	host := func(u string) string { return strings.SplitN(strings.TrimPrefix(u, "https://"), "/", 2)[0] }
	svc := map[string]string{"www.netflix.com": "netflix", "www.disneyplus.com": "disney-plus", "m.youtube.com": "youtube-premium",
		"api.openai.com": "chatgpt", "chatgpt.com": "chatgpt", "claude.ai": "claude", "gemini.google.com": "gemini"}
	p.Before = func(_ string, req core.ProbeRequest) {
		s := svc[host(req.URL)]
		mu.Lock()
		inFlight++
		per[s]++
		maxInFlight, maxPer = max(maxInFlight, inFlight), max(maxPer, per[s])
		mu.Unlock()
		time.Sleep(3 * time.Millisecond) // overlap, if the limits allowed it
		mu.Lock()
		inFlight--
		per[s]--
		mu.Unlock()
	}
	e := &unlock.Engine{Prober: p, MinGap: time.Microsecond, MaxGap: 2 * time.Microsecond}
	got := run(t, e, l, names...)
	for _, n := range names {
		if got[n]["netflix"].Status != "available" || got[n]["gemini"].Region != "US" {
			t.Fatalf("%s: %+v", n, got[n])
		}
	}
	if maxInFlight > unlock.DefaultConcurrency || maxPer > unlock.DefaultPerTarget {
		t.Fatalf("%d at once overall, %d to one service", maxInFlight, maxPer)
	}
	if maxInFlight < 2 {
		t.Fatalf("requests never overlapped (%d)", maxInFlight)
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration, status string) api.UnlockResult {
		return api.UnlockResult{Status: status, CheckedAt: now.Add(-d)}
	}
	cases := []struct {
		r     api.UnlockResult
		ok    bool
		force bool
		want  bool
	}{
		{api.UnlockResult{}, false, false, true},
		{ago(time.Hour, "available"), true, false, false},
		{ago(7*time.Hour, "available"), true, false, true},
		{ago(time.Hour, "available"), true, true, true},
		{ago(5*time.Minute, "available"), true, true, false}, // the floor holds even with force
		{ago(5*time.Minute, "error"), true, false, false},
		{ago(20*time.Minute, "error"), true, false, true}, // a failed check is kept only for the floor
		{ago(-time.Hour, "available"), true, false, true}, // the clock was turned back
	}
	for i, c := range cases {
		if got := unlock.Due(c.r, c.ok, now, c.force); got != c.want {
			t.Errorf("case %d: Due = %v, want %v", i, got, c.want)
		}
	}
}

// The cache file is the owner's only, drops lines that no longer exist
// and survives a restart.
func TestCacheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unlock.json")
	c := unlock.OpenCache(path)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c.Put("JP 01", "netflix", api.UnlockResult{Status: "available", Region: "JP", CheckedAt: at})
	c.Put("gone", "netflix", api.UnlockResult{Status: "blocked", CheckedAt: at})
	c.SetSource(&unlock.ListSource{URL: "https://example.org/t.yaml", Updated: at})
	if err := c.Save(func(line string) bool { return line != "gone" }); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v, %v", fi.Mode(), err)
		}
	}
	c = unlock.OpenCache(path)
	if r, ok := c.Get("JP 01", "netflix"); !ok || r.Region != "JP" || !r.CheckedAt.Equal(at) {
		t.Fatalf("after restart: %+v %v", r, ok)
	}
	if _, ok := c.Get("gone", "netflix"); ok {
		t.Fatal("a removed line was kept")
	}
	if s := c.Source(); s == nil || s.URL != "https://example.org/t.yaml" {
		t.Fatalf("source: %+v", s)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(unlock.OpenCache(path).Results()) != 0 {
		t.Fatal("a broken file gave results")
	}
}

// Answers (bodies of up to 1 MB) are read while their request still holds
// an overall slot, so at most Concurrency are held at once.
func TestAnswersReadWithinSlots(t *testing.T) {
	l := builtin(t)
	m, names := lines(8, ut.Everything("US", "USA"))
	p := ut.New(t, m)
	var mu sync.Mutex
	reading, maxReading, outside := 0, 0, 0
	defer unlock.SetTestReading(func(slots int) {
		mu.Lock()
		defer mu.Unlock()
		if slots < 0 {
			reading--
			return
		}
		if slots < 1 {
			outside++
		}
		reading++
		maxReading = max(maxReading, reading)
	})()
	e := &unlock.Engine{Prober: p, MinGap: time.Microsecond, MaxGap: 2 * time.Microsecond}
	run(t, e, l, names...)
	if outside > 0 || maxReading > unlock.DefaultConcurrency || maxReading == 0 {
		t.Fatalf("%d reads outside a slot, at most %d at once", outside, maxReading)
	}
}

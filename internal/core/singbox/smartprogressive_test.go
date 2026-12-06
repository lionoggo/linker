package singbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

func hangs(string) (time.Duration, error) { return 3 * time.Second, nil }
func fast(string) (time.Duration, error)  { return ms(1), nil }

// A member that tested good but no longer connects never holds a
// connection longer than the race delay: the next is dialed then.
func TestSmartDeadFirstMemberNeverHolds(t *testing.T) {
	a := newDestMember("A", hangs)
	b := newDestMember("B", fast)
	c := newDestMember("C", fast)
	g := newTestSmart(t, a, b, c)
	g.seed(5, 30, 40)
	start := time.Now()
	if m := g.dialOK(t, "x.example"); m != "B" {
		t.Fatalf("through %s", m)
	}
	if took := time.Since(start); took > smartRaceMin+200*time.Millisecond {
		t.Fatalf("waited %v on a dead member", took)
	}
}

// With nothing tested yet the group starts undecided: no member is
// selected, a connection races up to four members one after another
// (one more every race delay), the first to connect becomes the group's
// member, and the switch says so.
func TestSmartColdStartStagedRace(t *testing.T) {
	a := newDestMember("A", hangs)
	b := newDestMember("B", hangs)
	c := newDestMember("C", fast)
	d := newDestMember("D", fast)
	e := newDestMember("E", fast)
	g := newTestSmart(t, a, b, c, d, e)
	if sel := g.Selected(N.NetworkTCP); sel != nil {
		t.Fatalf("selected %s before anything was tested", sel.Tag())
	}
	if p := g.plan("x.example", N.NetworkTCP); !p.cold || len(p.cands) != smartRaceWidth || p.cands[0] != 0 {
		t.Fatalf("cold plan: %+v", p)
	}
	start := time.Now()
	if m := g.dialOK(t, "x.example"); m != "C" {
		t.Fatalf("through %s", m)
	}
	// A and B each held the connection for one race delay at most.
	if took := time.Since(start); took > 2*smartRaceCap+200*time.Millisecond {
		t.Fatalf("took %v", took)
	}
	if sel := g.Selected(N.NetworkTCP); sel == nil || sel.Tag() != "C" {
		t.Fatalf("group member after the race: %v", sel)
	}
	if _, last := g.Scores(); last == nil || last.From != "" || last.To != "C" || !strings.Contains(last.Reason, "first to connect") {
		t.Fatalf("switch: %+v", last)
	}
	if e.dialsTo("x.example") != 0 {
		t.Fatal("dialed a fifth member")
	}
}

// A cold start tries first the members the last health checks found
// fastest (the stored history), before the list order.
func TestSmartColdStartUsesStoredDelays(t *testing.T) {
	a := newDestMember("A", hangs)
	b := newDestMember("B", fast)
	g := newTestSmart(t, a, b)
	g.history = urltest.NewHistoryStorage()
	g.history.StoreURLTestHistory("B", &adapter.URLTestHistory{Time: time.Now(), Delay: 40})
	if p := g.plan("x.example", N.NetworkTCP); p.first != 1 {
		t.Fatalf("plan: %+v", p)
	}
	start := time.Now()
	if m := g.dialOK(t, "x.example"); m != "B" || time.Since(start) > 200*time.Millisecond {
		t.Fatalf("through %s after %v", m, time.Since(start))
	}
}

// One health check result is enough to leave "undecided": the group takes
// the first member that tests good while the rest of a slow round is still
// out, and from then on never sends a connection to an untested member.
func TestSmartFirstResultDecides(t *testing.T) {
	var members []*destMember
	for i := range 30 {
		members = append(members, newDestMember(fmt.Sprintf("n%02d", i), fast))
	}
	g := newTestSmart(t, members...)
	g.urlTest = func(ctx context.Context, _ string, ob adapter.Outbound) (uint16, error) {
		if ob.Tag() == "n29" {
			time.Sleep(20 * time.Millisecond)
			return 12, nil
		}
		<-ctx.Done() // the others hang until the round's timeout
		return 0, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.check(ctx, false); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if sel := g.Selected(N.NetworkTCP); sel != nil {
			if sel.Tag() != "n29" {
				t.Fatalf("selected %s", sel.Tag())
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no member after the first good result")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p := g.plan("y.example", N.NetworkTCP); len(p.cands) != 1 || p.cands[0] != 29 || p.cold {
		t.Fatalf("plan with one member tested good: %+v", p)
	}
	if _, last := g.Scores(); last == nil || !strings.Contains(last.Reason, "answered the health check first") {
		t.Fatalf("switch: %+v", last)
	}
	cancel()
	<-done
}

// A connection tries up to four members that tested good, the next at once
// when one fails; the app sees an error only when all four failed, and
// every outcome counts for the destination.
func TestSmartRaceWidth(t *testing.T) {
	refused := func(string) (time.Duration, error) { return 0, errors.New("connection refused") }
	var members []*destMember
	for i := range 5 {
		f := refused
		if i == 3 {
			f = fast
		}
		members = append(members, newDestMember(fmt.Sprintf("m%d", i), f))
	}
	g := newTestSmart(t, members...)
	g.seed(5, 6, 7, 8, 9)
	if m := g.dialOK(t, "x.example"); m != "m3" {
		t.Fatalf("through %s", m)
	}
	g.mu.Lock()
	d := g.dests.peek("x.example")
	for i := range 3 {
		if h := d.hist[i]; h == nil || h.failures != 1 {
			t.Fatalf("m%d's failure not recorded: %+v", i, h)
		}
	}
	g.mu.Unlock()

	// All four candidates fail: an error, though a fifth would work.
	var bad []*destMember
	for i := range 5 {
		f := refused
		if i == 4 {
			f = fast
		}
		bad = append(bad, newDestMember(fmt.Sprintf("b%d", i), f))
	}
	g = newTestSmart(t, bad...)
	g.seed(5, 6, 7, 8, 9)
	if _, err := g.dial(t, "y.example"); err == nil {
		t.Fatal("no error when every candidate failed")
	}
	if bad[4].dialsTo("y.example") != 0 {
		t.Fatal("dialed more than four members")
	}
}

// The probe: a destination that its member serves slowly moves, within a
// few rounds, to the member that is fastest for it; other destinations
// stay; the move is counted, and nothing names the site.
func TestSmartProbeConverges(t *testing.T) {
	a := newDestMember("A", fast)
	b := newDestMember("B", fast)
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	g.measure = func(_ context.Context, i int, _ M.Socksaddr, host string) (time.Duration, error) {
		if host == "www.video.example" && i == 0 {
			return ms(400), nil // A is slow for this site only
		}
		return ms(30 + 10*i), nil
	}
	use := func(key, host string) {
		g.mu.Lock()
		d := g.dests.get(key)
		if d.cur < 0 {
			d.cur, d.switched = g.cur, g.clock
		}
		d.used, d.addr, d.host = g.clock, M.ParseSocksaddrHostPort(host, 443), host
		g.mu.Unlock()
	}
	ctx := context.Background()
	for round := range 6 {
		use("video.example", "www.video.example")
		use("news.example", "www.news.example")
		g.probeRound(ctx)
		if round < 5 {
			g.wait(2 * time.Minute)
		}
	}
	g.mu.Lock()
	video, news := g.dests.peek("video.example").cur, g.dests.peek("news.example").cur
	g.mu.Unlock()
	if video != 1 || news != 0 {
		t.Fatalf("video on %d, news on %d", video, news)
	}
	if n := g.SiteMoves(); n != 1 {
		t.Fatalf("%d site moves", n)
	}
	sc, last := g.Scores()
	b2, _ := json.Marshal(struct {
		S any
		L any
	}{sc, last})
	if strings.Contains(string(b2), "video") || strings.Contains(string(b2), "news") {
		t.Fatalf("scores name a site: %s", b2)
	}
	// An hour later the move is no longer counted.
	g.wait(smartSiteMovesFor)
	if n := g.SiteMoves(); n != 0 {
		t.Fatalf("%d site moves an hour later", n)
	}
}

// Probes are rate limited: at most two per destination per window, only
// destinations in use lately, only TLS ports and 80, never with probing
// switched off.
func TestSmartProbeLimits(t *testing.T) {
	a := newDestMember("A", fast)
	b := newDestMember("B", fast)
	g := newTestSmart(t, a, b)
	g.seed(5, 30)
	set := func(key string, port uint16, host string, used time.Time) {
		d := g.dests.get(key)
		d.cur, d.switched, d.used, d.addr, d.host = 0, g.clock, used, M.ParseSocksaddrHostPort(host, port), host
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	set("ssh.example", 22, "ssh.example", g.clock)
	set("stale.example", 443, "www.stale.example", g.clock.Add(-smartProbeActive-time.Minute))
	set("other.example", 8080, "www.other.example", g.clock)
	set("site.example", 443, "www.site.example", g.clock)
	count := func() (n int) {
		for _, j := range g.probeJobsLocked(g.clock) {
			if j.d.key != "site.example" {
				t.Fatalf("probed %s", j.d.key)
			}
			n++
		}
		return n
	}
	if count() != 1 || count() != 1 || count() != 0 {
		t.Fatal("more than two probes for one destination in a window")
	}
	g.clock = g.clock.Add(smartProbeWindow)
	g.dests.get("site.example").used = g.clock
	if count() != 1 {
		t.Fatal("no probe in the next window")
	}
	smartProbing = false
	defer func() { smartProbing = true }()
	g.mu.Unlock()
	g.probeRound(context.Background()) // must return without probing
	g.mu.Lock()
}

// In a group bigger than one batch of tests, the members whose last check
// was fastest are tested first, so a round full of hanging members still
// decides at once.
func TestSmartBigSlowRound(t *testing.T) {
	var members []*destMember
	for i := range 60 {
		members = append(members, newDestMember(fmt.Sprintf("n%02d", i), fast))
	}
	g := newTestSmart(t, members...)
	g.history = urltest.NewHistoryStorage()
	g.history.StoreURLTestHistory("n59", &adapter.URLTestHistory{Time: time.Now(), Delay: 50})
	g.urlTest = func(ctx context.Context, _ string, ob adapter.Outbound) (uint16, error) {
		if ob.Tag() == "n59" {
			return 50, nil
		}
		<-ctx.Done()
		return 0, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { g.check(ctx, false); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(time.Second)
	for {
		if sel := g.Selected(N.NetworkTCP); sel != nil && sel.Tag() == "n59" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the round's dead members held the decision")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An IP destination (no name) on a TLS port is probed too.
func TestSmartProbesIPDestinations(t *testing.T) {
	g := newTestSmart(t, newDestMember("A", fast), newDestMember("B", fast))
	g.seed(5, 30)
	g.mu.Lock()
	defer g.mu.Unlock()
	d := g.dests.get("203.0.113.0/24")
	d.cur, d.switched, d.used, d.addr = 0, g.clock, g.clock, M.ParseSocksaddrHostPort("203.0.113.7", 443)
	if jobs := g.probeJobsLocked(g.clock); len(jobs) != 1 || jobs[0].challenger != 1 {
		t.Fatalf("jobs: %+v", jobs)
	}
}

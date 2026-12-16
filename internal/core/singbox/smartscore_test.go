package singbox

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

var smartT0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func near(a, b float64) bool { return math.Abs(a-b) < 0.5 }

func TestSmartScoreFormula(t *testing.T) {
	var h smartHistory
	if s := h.score(smartT0); s.Known || s.Samples != 0 {
		t.Fatalf("empty history scored: %+v", s)
	}
	// Four successes at 100 ms, now: S = 5/5 = 1, L = 100.
	for range 4 {
		h.add(smartResult{at: smartT0, ok: true, ms: 100})
	}
	s := h.score(smartT0)
	if !near(s.Score, 100*500.0/600) || s.Success != 1 || s.Smoothed != 1 || s.Latency != 100 || s.Few() {
		t.Fatalf("all good: %+v", s)
	}
	// One failure: the score uses S = (4+1)/(5+1); the success rate
	// reported is 4/5 as it is. The failure does not touch the latency.
	h.add(smartResult{at: smartT0})
	s = h.score(smartT0)
	if want := 5.0 / 6; math.Abs(s.Smoothed-want) > 1e-9 || s.Down {
		t.Fatalf("one failure: %+v", s)
	}
	if s.Success != 0.8 || s.Latency != 100 {
		t.Fatalf("one failure, as reported: success %v latency %v", s.Success, s.Latency)
	}
	if want := 100 * (5.0 / 6) * (5.0 / 6) * 500 / 600; !near(s.Score, want) {
		t.Fatalf("score %v, want %v", s.Score, want)
	}
	// Ten minutes later the same results all weigh half: S = (2+1)/(2.5+1),
	// and 2.5 is too little weight for a rate to mean much.
	s = h.score(smartT0.Add(smartHalfLife))
	if want := 3.0 / 3.5; math.Abs(s.Smoothed-want) > 1e-9 || s.Success != 0.8 || !s.Few() {
		t.Fatalf("decay: %+v, want smoothed %v", s, want)
	}
	// Nothing got through (one failed check): the score assumes
	// smartNoLatency, but no latency and no made-up success are reported.
	var bad smartHistory
	bad.add(smartResult{at: smartT0, test: true})
	s = bad.score(smartT0)
	if s.Latency != 0 || s.Success != 0 || !s.Few() || !s.Down || s.DownCode != smartDownCheck || s.Why != "health check failed" {
		t.Fatalf("only a failed test: %+v", s)
	}
	if want := 100 * 0.25 * 500 / (500 + smartNoLatency); !near(s.Score, want) {
		t.Fatalf("score %v, want %v", s.Score, want)
	}
	if d := s.describe("Test-HK"); d != "Test-HK 2 (few results)" {
		t.Fatalf("describe: %q", d)
	}
}

func TestSmartHistoryKeepsTheLatest(t *testing.T) {
	var h smartHistory
	for i := range smartSamples + 10 {
		h.add(smartResult{at: smartT0, ok: true, ms: i})
	}
	if len(h.results) != smartSamples || h.results[0].ms != 10 {
		t.Fatalf("kept %d, oldest %d", len(h.results), h.results[0].ms)
	}
}

func TestSmartDown(t *testing.T) {
	var h smartHistory
	h.add(smartResult{at: smartT0})
	h.add(smartResult{at: smartT0})
	if d, _, _ := h.down(); d {
		t.Fatal("down after 2 failures")
	}
	h.add(smartResult{at: smartT0})
	if d, code, why := h.down(); !d || code != smartDownFailures || why != "3 connection failures in a row" {
		t.Fatalf("3 failures: %v %q %q", d, code, why)
	}
	if s := h.score(smartT0); s.Failures != 3 || s.DownCode != smartDownFailures {
		t.Fatalf("score: %+v", s)
	}
	h.add(smartResult{at: smartT0, ok: true, ms: 50})
	if d, _, _ := h.down(); d {
		t.Fatal("still down after a success")
	}
	h.add(smartResult{at: smartT0, test: true})
	if d, code, _ := h.down(); !d || code != smartDownCheck {
		t.Fatal("not down after a failed check")
	}
}

// smartSim plays a smart group through checks and connections, recording
// every switch with its reason.
type smartSim struct {
	t        *testing.T
	names    []string
	hist     []smartHistory
	cur      int
	last     time.Time
	now      time.Time
	switches []string
}

func newSmartSim(t *testing.T, names ...string) *smartSim {
	return &smartSim{t: t, names: names, hist: make([]smartHistory, len(names)), now: smartT0}
}

func (g *smartSim) idx(name string) int {
	for i, n := range g.names {
		if n == name {
			return i
		}
	}
	g.t.Fatalf("no member %s", name)
	return -1
}

func (g *smartSim) decide() {
	scores := make([]smartScore, len(g.hist))
	for i := range g.hist {
		scores[i] = g.hist[i].score(g.now)
	}
	next, move := smartDecide(g.cur, scores, g.now, g.last)
	if next != g.cur {
		r := smartReason(move, g.names[g.cur], g.names[next], scores[g.cur], scores[next])
		g.switches = append(g.switches, g.names[g.cur]+"→"+g.names[next]+": "+r)
		g.cur, g.last = next, g.now
	}
}

// test records a health check round: ms per member, 0 for a failure.
func (g *smartSim) test(ms ...int) {
	for i, m := range ms {
		g.hist[i].add(smartResult{at: g.now, ok: m > 0, ms: m, test: true})
	}
	g.decide()
}

// conn records a real connection through the current member.
func (g *smartSim) conn(ok bool, ms int) {
	g.hist[g.cur].add(smartResult{at: g.now, ok: ok, ms: ms})
	g.decide()
}

func (g *smartSim) wait(d time.Duration) { g.now = g.now.Add(d) }

func (g *smartSim) using() string { return g.names[g.cur] }

func TestSmartPicksTheBetterMemberAfterCooldown(t *testing.T) {
	g := newSmartSim(t, "HK", "JP")
	// First round: JP is much faster, and nothing has switched yet.
	g.test(400, 80)
	if g.using() != "JP" {
		t.Fatalf("using %s after the first round; switches %v", g.using(), g.switches)
	}
	if !strings.Contains(g.switches[0], "JP 8") || !strings.Contains(g.switches[0], "better than HK") {
		t.Fatalf("reason: %s", g.switches[0])
	}
	// HK gets much faster and JP slower at once: the cooldown holds JP
	// for 5 minutes.
	g.wait(time.Minute)
	for range 5 {
		g.test(30, 300)
	}
	if g.using() != "JP" {
		t.Fatalf("switched within the cooldown: %v", g.switches)
	}
	g.wait(smartCooldown)
	g.test(30, 300)
	if g.using() != "HK" {
		t.Fatalf("not back on the faster HK after the cooldown: %v", g.switches)
	}
}

func TestSmartDoesNotFlap(t *testing.T) {
	g := newSmartSim(t, "HK", "JP")
	// Two members within 10% of each other, taking turns at being
	// faster, for two hours of checks and connections.
	for i := range 120 {
		if i%2 == 0 {
			g.test(100, 110)
		} else {
			g.test(110, 100)
		}
		for range 5 {
			g.conn(true, 90+i%3*10)
		}
		g.wait(time.Minute)
	}
	if len(g.switches) != 0 {
		t.Fatalf("flapped %d times: %v", len(g.switches), g.switches)
	}
}

func TestSmartLeavesAMemberThatFails(t *testing.T) {
	g := newSmartSim(t, "HK", "JP", "US")
	g.test(300, 100, 400)
	if g.using() != "JP" || len(g.switches) != 1 {
		t.Fatalf("using %s, switches %v", g.using(), g.switches)
	}
	// JP starts refusing connections within the cooldown. A failure or
	// two only lower its score (the cooldown holds); the third takes it
	// down, which ignores the cooldown.
	g.wait(10 * time.Second)
	g.conn(false, 0)
	g.conn(false, 0)
	if g.using() != "JP" {
		t.Fatalf("left within the cooldown before JP was down: %v", g.switches)
	}
	g.conn(false, 0)
	if g.using() != "HK" {
		t.Fatalf("still on %s after 3 failures", g.using())
	}
	want := "JP→HK: JP is down (3 connection failures in a row); HK 6"
	if len(g.switches) != 2 || !strings.HasPrefix(g.switches[1], want) {
		t.Fatalf("switches %v, want %q…", g.switches, want)
	}
	// HK fails its next check (JP is still down): on to US at once.
	g.wait(time.Minute)
	g.test(0, 0, 400)
	if g.using() != "US" {
		t.Fatalf("using %s, switches %v", g.using(), g.switches)
	}
	// Everyone down: stay put rather than hop around.
	g.test(0, 0, 0)
	if g.using() != "US" || len(g.switches) != 3 {
		t.Fatalf("using %s, switches %v", g.using(), g.switches)
	}
}

func TestSmartSuccessRateBeatsSpeed(t *testing.T) {
	g := newSmartSim(t, "Fast", "Steady")
	g.test(60, 200)
	if g.using() != "Fast" {
		t.Fatalf("using %s", g.using())
	}
	// Fast loses half its connections (never 3 in a row): over time
	// Steady scores better and, after the cooldown, takes over.
	for range 20 {
		g.conn(true, 60)
		g.conn(false, 0)
		g.conn(true, 60)
		g.conn(false, 0)
		g.wait(30 * time.Second)
		g.test(60, 200)
	}
	if g.using() != "Steady" {
		t.Fatalf("still on %s; scores Fast %+v Steady %+v", g.using(), g.hist[0].score(g.now), g.hist[1].score(g.now))
	}
	if !strings.Contains(g.switches[0], "better than Fast") || !strings.Contains(g.switches[0], "% success") {
		t.Fatalf("reason: %s", g.switches[0])
	}
}

// The group never stays on a member nothing got through while another
// tested good, and never picks one: undecided it stays undecided.
func TestSmartLeavesAnUntestedMember(t *testing.T) {
	scores := []smartScore{{}, {Known: true, Score: 90}}
	if next, move := smartDecide(0, scores, smartT0, smartT0); next != 1 || move != smartTested {
		t.Fatalf("stayed on an untested member: %d %v", next, move)
	}
	if next, move := smartDecide(-1, scores, smartT0, time.Time{}); next != 1 || move != smartFirst {
		t.Fatalf("undecided: %d %v", next, move)
	}
	if next, _ := smartDecide(-1, []smartScore{{}, {}}, smartT0, time.Time{}); next != -1 {
		t.Fatalf("picked an untested member: %d", next)
	}
	if next, _ := smartDecide(-1, []smartScore{{Down: true, Known: true}, {}}, smartT0, time.Time{}); next != -1 {
		t.Fatalf("picked without a member that tested good: %d", next)
	}
	scores[0] = smartScore{Down: true, Why: "health check failed"}
	if next, move := smartDecide(0, scores, smartT0, smartT0); next != 1 || move != smartFailover {
		t.Fatalf("got %d %v", next, move)
	}
}

// TestSmartScoresReported: what GET /v1/groups shows for a member. One
// failed check (the iOS Test-HK case) is down for that reason, with too
// few results for a rate and no latency, not "51%, 5000 ms".
func TestSmartScoresReported(t *testing.T) {
	s := &smart{tags: []string{"Test-HK", "JP", "US"}, hist: make([]smartHistory, 3), now: func() time.Time { return smartT0 }}
	s.hist[0].add(smartResult{at: smartT0, test: true})
	for range 5 {
		s.hist[1].add(smartResult{at: smartT0, ok: true, ms: 120})
	}
	s.hist[1].add(smartResult{at: smartT0})
	scores, _ := s.Scores()
	hk, jp, us := scores["Test-HK"], scores["JP"], scores["US"]
	if hk != (core.MemberScore{Score: 2, SuccessRate: 0, Samples: 1, Few: true, Down: true, DownReason: "check"}) {
		t.Fatalf("Test-HK: %+v", hk)
	}
	if b, _ := json.Marshal(hk); strings.Contains(string(b), "latency_ms") {
		t.Fatalf("Test-HK has a latency: %s", b)
	}
	// 5 of 6 worked: 0.83 as it is (the score's smoothed rate is 6/7).
	if jp.SuccessRate != 0.83 || jp.LatencyMS != 120 || jp.Few || jp.Down || jp.Failures != 1 || jp.Samples != 6 {
		t.Fatalf("JP: %+v", jp)
	}
	if us != (core.MemberScore{}) {
		t.Fatalf("US (not tested): %+v", us)
	}
}

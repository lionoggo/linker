package singbox

import (
	"fmt"
	"math"
	"time"
)

// Smart groups score each member from what happened to it lately: real
// connections through the group (did the connection open, how long it
// took) and the group's own health checks. Scoring and the decision to
// switch are pure functions of those results and the time, so they can be
// tested with a made-up history.
const (
	// smartSamples results are kept per member, newest last.
	smartSamples = 50
	// smartHalfLife: a result this old counts half as much as a new one.
	smartHalfLife = 10 * time.Minute
	// smartLatencyRef is the latency (ms) that halves the speed part of a
	// score: 100 × S² × ref / (ref + L).
	smartLatencyRef = 500.0
	// smartNoLatency is the latency the score assumes when nothing got
	// through. It is never reported as a latency.
	smartNoLatency = 5000.0
	// smartFewResults: with less weight of results than this (about three
	// recent ones), a success rate says little; it is reported as few.
	smartFewResults = 3.0
	// smartCooldown: after a switch, the group only moves to a better
	// member once this much time has passed (a member that is down is
	// left at once).
	smartCooldown = 5 * time.Minute
	// A better member must score this much more than the current one,
	// both relatively and in points.
	smartMinGainRatio  = 1.15
	smartMinGainPoints = 5.0
	// smartMaxFailures real connection failures in a row take a member
	// down until something gets through again.
	smartMaxFailures = 3
	// smartRates download speeds are kept per member; smartRateRef
	// (bytes/s) is the speed that leaves a score as it is. A faster member
	// scores up to a third more, a slower one down to a third less. With
	// no speed known the score is unchanged.
	smartRates   = 8
	smartRateRef = 2 << 20
)

// smartResult is one connection or health check through a member.
type smartResult struct {
	at   time.Time
	ok   bool
	ms   int  // how long it took, when ok
	test bool // a health check, not a real connection
	// dialed: a TCP connection that opened, before anything came back.
	// Many protocols open before the far end is reached, so it does not
	// end a run of failures; the first byte back does (smart.confirm).
	dialed bool
}

// smartRate is a download speed seen on a long connection.
type smartRate struct {
	at  time.Time
	bps float64
}

// smartHistory is what a smart group knows about one member (over the
// group, or for one destination).
type smartHistory struct {
	results    []smartResult // oldest first, at most limit (0: smartSamples)
	rates      []smartRate   // oldest first, at most smartRates
	failures   int           // real connection failures in a row
	failDests  []string      // the destinations of those failures (smart.result counts each once)
	testFailed bool          // the latest health check failed
	limit      int
}

// addRate records a download speed.
func (h *smartHistory) addRate(r smartRate) {
	h.rates = append(h.rates, r)
	if len(h.rates) > smartRates {
		h.rates = append(h.rates[:0:0], h.rates[len(h.rates)-smartRates:]...)
	}
}

// add records a result: a success clears the failure streak and a failed
// health check; a failed check or connection is remembered as such.
func (h *smartHistory) add(r smartResult) {
	limit := h.limit
	if limit <= 0 {
		limit = smartSamples
	}
	h.results = append(h.results, r)
	if len(h.results) > limit {
		h.results = append(h.results[:0:0], h.results[len(h.results)-limit:]...)
	}
	switch {
	case r.ok && r.dialed:
		h.testFailed = false
	case r.ok:
		h.failures, h.testFailed, h.failDests = 0, false, nil
	case r.test:
		h.testFailed = true
	default:
		h.failures++
	}
}

// Why a member is down, as a code.
const (
	smartDownFailures = "failures" // smartMaxFailures or more real connections in a row failed
	smartDownCheck    = "check"    // the latest health check failed
)

// down says whether the member is unusable now, and why: a code and the
// English text.
func (h *smartHistory) down() (bool, string, string) {
	switch {
	case h.failures >= smartMaxFailures:
		return true, smartDownFailures, fmt.Sprintf("%d connection failures in a row", h.failures)
	case h.testFailed:
		return true, smartDownCheck, "health check failed"
	}
	return false, "", ""
}

// smartScore is a member's score and what it is made of. It carries only
// numbers, never addresses.
type smartScore struct {
	Known    bool    // there are results to score
	Score    float64 // 0–100, higher is better
	Smoothed float64 // the success rate the score uses, 0–1
	Success  float64 // weighted success rate as it is, 0–1
	Latency  float64 // weighted latency of successes, ms; 0 when none got through
	Weight   float64 // the weight of the results, about how many recent ones
	Samples  int     // results kept
	Down     bool
	DownCode string  // why it is down: smartDownFailures or smartDownCheck
	Failures int     // real connection failures in a row
	Why      string  // why it is down, in English
	Rate     float64 // weighted download speed of long connections, bytes/s; 0 when none
}

// Few says there are too few recent results for a success rate to mean
// much.
func (s smartScore) Few() bool { return s.Weight < smartFewResults }

// score scores a member at now. Each result weighs 0.5^(age/half-life).
// The score's success rate S = (Σw·ok + 1) / (Σw + 1) has one pretend
// success, so a single early failure does not sink a member; the success
// rate reported is Σw·ok / Σw as it is. Latency L is the weighted mean of
// successful results (failures never count; with none, the score assumes
// smartNoLatency). Score = 100 × S² × ref / (ref + L).
func (h *smartHistory) score(now time.Time) smartScore {
	s := smartScore{Samples: len(h.results), Failures: h.failures}
	s.Down, s.DownCode, s.Why = h.down()
	if len(h.results) == 0 {
		return s
	}
	var wAll, wOK, wMS float64
	for _, r := range h.results {
		age := max(now.Sub(r.at), 0)
		w := math.Pow(0.5, float64(age)/float64(smartHalfLife))
		wAll += w
		if r.ok {
			wOK += w
			wMS += w * float64(r.ms)
		}
	}
	s.Known = true
	s.Weight = wAll
	s.Smoothed = (wOK + 1) / (wAll + 1)
	s.Success = wOK / wAll
	latency := smartNoLatency
	if wOK > 0 {
		s.Latency = wMS / wOK
		latency = s.Latency
	}
	s.Score = 100 * s.Smoothed * s.Smoothed * smartLatencyRef / (smartLatencyRef + latency)
	var w float64
	if s.Rate, w = h.rate(now); s.Rate > 0 {
		// 0.5 + 0.5·R/(R+ref) is 0.75 at the reference speed: divided by
		// that, between ⅔ and 4⁄3. Old speeds fade: with less than one
		// fresh speed's weight, the factor moves toward 1 in proportion.
		f := (0.5 + 0.5*s.Rate/(s.Rate+smartRateRef)) / 0.75
		s.Score *= 1 + (f-1)*min(w, 1)
	}
	return s
}

// rate is the weighted mean download speed of long connections, weighed
// like results, and the total weight (about how many recent speeds); 0
// when none.
func (h *smartHistory) rate(now time.Time) (bps, weight float64) {
	var sum float64
	for _, r := range h.rates {
		x := math.Pow(0.5, float64(max(now.Sub(r.at), 0))/float64(smartHalfLife))
		weight += x
		sum += x * r.bps
	}
	if weight == 0 {
		return 0, 0
	}
	return sum / weight, weight
}

// smartMove is why decide changed the member.
type smartMove int

const (
	smartStay      smartMove = iota
	smartFailover            // the current member is down
	smartBetter              // another member scores clearly better
	smartFirst               // the group had no member yet: the first that tested good
	smartTested              // the current member is not tested yet; another tested good
	smartConnected           // nothing tested yet: the first member a connection got through
	smartSpeedTest           // the fastest member of a speed test the user ran (tested.go)
)

// smartDecide picks the member to use: cur is the current one (-1: none
// yet), last when the group last switched. With no member yet, it takes
// the best member that tested good, and otherwise stays undecided (-1): it
// never picks a member nothing got through. A member that is down, or not
// tested yet while another tested good, is left at once for the best that
// tested good; otherwise the group moves only after the cooldown, to a
// member scoring at least 15% and 5 points more.
func smartDecide(cur int, scores []smartScore, now, last time.Time) (int, smartMove) {
	if len(scores) == 0 {
		return -1, smartStay
	}
	best := -1
	for i, s := range scores {
		if s.Down || !s.Known {
			continue
		}
		if best < 0 || s.Score > scores[best].Score {
			best = i
		}
	}
	if cur < 0 || cur >= len(scores) {
		if best < 0 {
			return -1, smartStay
		}
		return best, smartFirst
	}
	c := scores[cur]
	if c.Down {
		if best < 0 || best == cur {
			return cur, smartStay // nothing else tested good: keep trying this one
		}
		return best, smartFailover
	}
	if !c.Known {
		if best < 0 {
			return cur, smartStay
		}
		return best, smartTested
	}
	if best < 0 || best == cur || now.Sub(last) < smartCooldown {
		return cur, smartStay
	}
	b := scores[best].Score
	if b >= c.Score*smartMinGainRatio && b-c.Score >= smartMinGainPoints {
		return best, smartBetter
	}
	return cur, smartStay
}

// describe is a member's score for a switch reason: names and numbers
// only.
func (s smartScore) describe(name string) string {
	switch {
	case !s.Known:
		return name + " (not tested yet)"
	case s.Few() && s.Latency > 0:
		return fmt.Sprintf("%s %.0f (few results, %.0f ms)", name, s.Score, s.Latency)
	case s.Few():
		return fmt.Sprintf("%s %.0f (few results)", name, s.Score)
	case s.Latency == 0:
		return fmt.Sprintf("%s %.0f (%.0f%% success)", name, s.Score, 100*s.Success)
	}
	return fmt.Sprintf("%s %.0f (%.0f%% success, %.0f ms)", name, s.Score, 100*s.Success, s.Latency)
}

// smartReason says why the group moved from one member to another.
func smartReason(move smartMove, from, to string, fs, ts smartScore) string {
	switch move {
	case smartFailover:
		return fmt.Sprintf("%s is down (%s); %s", from, fs.Why, ts.describe(to))
	case smartBetter:
		return fmt.Sprintf("%s scores better than %s", ts.describe(to), fs.describe(from))
	case smartFirst:
		return fmt.Sprintf("%s answered the health check first", ts.describe(to))
	case smartTested:
		return fmt.Sprintf("%s tested good; %s is not tested yet", ts.describe(to), from)
	case smartConnected:
		return fmt.Sprintf("%s was first to connect at start; nothing was tested yet", to)
	case smartSpeedTest:
		return fmt.Sprintf("%s was fastest in a speed test", to)
	}
	return ""
}

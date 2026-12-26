package singbox

import (
	"context"
	"strconv"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

// A speed test the user starts (Core.Test) measures each line on its
// own. Its numbers used to stay on the screen only: the automatic groups
// kept the line their own last check had picked (up to minutes old), so
// "Automatic (fastest)" was often not on the fastest line of the results
// just shown. Now the results go where the groups read them, and each
// group chooses again:
//
//   - every result is stored in sing-box's url-test history, which url-test
//     and load-balance groups read (a failure removes the member's entry,
//     as the groups' own checks do);
//   - smart groups (Linker's "Automatic") record the results as health
//     checks; after a test the user asked for (core.UserTest), they move
//     to the fastest member of the test, when it covered the current
//     member and at least one other;
//   - fallback groups record which members are up;
//   - url-test groups choose again, within their tolerance (50 ms unless
//     the profile sets one).

// speedTest is one member's result in a speed test.
type speedTest struct {
	ms uint16
	ok bool
}

// speedTested is a Linker group that learns from a speed test.
type speedTested interface {
	speedTested(res map[string]speedTest, now time.Time, user bool)
}

// recordSpeedTest hands the results of Core.Test to the groups. Results
// for groups themselves are skipped: they went through whichever member
// the group was on.
func (c *Core) recordSpeedTest(ctx context.Context, b *box.Box, out []core.Delay) {
	if ctx.Err() != nil {
		return // cut short: the failures say nothing about the lines
	}
	res := map[string]speedTest{}
	for _, d := range out {
		ob, ok := b.Outbound().Outbound(d.Name)
		if !ok || isGroupOutbound(ob) {
			continue
		}
		if d.Error != "" {
			res[d.Name] = speedTest{}
			continue
		}
		res[d.Name] = speedTest{ms: uint16(min(d.MS, 65535)), ok: true}
	}
	if len(res) == 0 {
		return
	}
	c.mu.Lock()
	bctx := c.ctx
	c.mu.Unlock()
	now, user := time.Now(), core.IsUserTest(ctx)
	if bctx != nil {
		if h := service.PtrFromContext[urltest.HistoryStorage](bctx); h != nil {
			for tag, r := range res {
				if r.ok {
					h.StoreURLTestHistory(tag, &adapter.URLTestHistory{Time: now, Delay: r.ms})
				} else {
					h.DeleteURLTestHistory(tag)
				}
			}
		}
	}
	for _, ob := range b.Outbound().Outbounds() {
		switch g := ob.(type) {
		case speedTested:
			g.speedTested(res, now, user)
		case *group.URLTest:
			g.PerformUpdateCheck()
		}
	}
}

// isGroupOutbound: a group, sing-box's or Linker's.
func isGroupOutbound(ob adapter.Outbound) bool {
	switch ob.(type) {
	case adapter.OutboundGroup, *smart, *fallback, *loadBalance:
		return true
	}
	return false
}

// speedTested records a speed test as health checks. After a test the
// user asked for, it moves to the fastest member that answered, when the
// test also measured the current member (or the group has none yet) and
// at least one other: the user just saw which line is fastest. A tie
// keeps the current member. Otherwise the results only add to what the
// group knows, and it decides as after one of its own checks (it leaves a
// member that failed; a better one waits for its cooldown and margin).
func (s *smart) speedTested(res map[string]speedTest, now time.Time, user bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fastest, tested, curTested := -1, 0, false
	for i, tag := range s.tags {
		r, ok := res[tag]
		if !ok {
			continue
		}
		tested++
		if i == s.cur {
			curTested = true
		}
		if !r.ok {
			s.hist[i].add(smartResult{at: now, test: true})
			continue
		}
		s.hist[i].add(smartResult{at: now, ok: true, ms: int(r.ms), test: true})
		if fastest < 0 || r.ms < res[s.tags[fastest]].ms {
			fastest = i
		}
	}
	if tested == 0 {
		return
	}
	if !user || fastest < 0 || tested < 2 || !curTested && s.cur >= 0 {
		s.decideUrgentLocked(now)
		return
	}
	if s.cur >= 0 {
		if c := res[s.tags[s.cur]]; c.ok && c.ms <= res[s.tags[fastest]].ms {
			return // already on the fastest (or as fast)
		}
	}
	scores := s.scoresLocked(now)
	var fs smartScore
	from := ""
	if s.cur >= 0 {
		from, fs = s.tags[s.cur], scores[s.cur]
	}
	s.setLocked(fastest, smartSpeedTest, smartReason(smartSpeedTest, from, s.tags[fastest], fs, scores[fastest])+speedTestDetail(res, from, s.tags[fastest]), now)
}

// speedTestDetail adds the two times: "B 80 ms, A 300 ms".
func speedTestDetail(res map[string]speedTest, from, to string) string {
	d := " (" + to + " " + msText(res[to])
	if from != "" {
		d += ", " + from + " " + msText(res[from])
	}
	return d + ")"
}

func msText(r speedTest) string {
	if !r.ok {
		return "failed"
	}
	return strconv.Itoa(int(r.ms)) + " ms"
}

// speedTested records which members answered a speed test, as the group's
// own check does; the group's choice follows (the first member that is up).
func (f *fallback) speedTested(res map[string]speedTest, now time.Time, _ bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, tag := range f.tags {
		r, ok := res[tag]
		if !ok || i >= len(f.health) {
			continue
		}
		h := &f.health[i]
		h.tested = true
		if r.ok {
			h.up, h.failures, h.reason = true, 0, ""
			continue
		}
		if h.up || h.reason == "" {
			h.downAt = now
		}
		h.up, h.reason = false, "speed test failed"
	}
}

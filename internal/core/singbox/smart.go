package singbox

import (
	"context"
	"math"
	"math/rand/v2"
	"net"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/protocol/group"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

// smartOptions configure a linker-smart outbound: connections go to the
// member that scores best on recent real connections and health checks
// (see smartscore.go).
type smartOptions struct {
	Outbounds []string           `json:"outbounds"`
	URL       string             `json:"url,omitempty"`
	Interval  badoption.Duration `json:"interval,omitempty"`
	Timeout   badoption.Duration `json:"timeout,omitempty"`
}

// smart is a plain outbound (not an adapter.OutboundGroup), like fallback,
// so that it sees every connection: whether it opened and how long that
// took. Core.Groups lists it as a group all the same.
type smart struct {
	outbound.Adapter
	ctx      context.Context
	manager  adapter.OutboundManager
	logger   log.ContextLogger
	tags     []string
	link     string
	interval time.Duration
	timeout  time.Duration
	history  *urltest.HistoryStorage
	now      func() time.Time

	members []adapter.Outbound

	mu       sync.Mutex
	hist     []smartHistory
	cur      int
	switched time.Time // when cur last changed
	last     *core.GroupSwitch
	lastUsed time.Time
	checking bool
	wake     chan struct{}

	dests     *smartDests    // per-destination results (smartdest.go)
	rnd       func() float64 // [0,1), for exploration
	checkNext int            // where the next capped health check round rotates from
	probing   bool           // a probe round is running (smartprobe.go)
	siteMoves []time.Time    // when destinations moved lately (counted, never named)
	// measure times reaching a destination through a member (a probe);
	// tests replace it.
	measure func(ctx context.Context, i int, addr M.Socksaddr, host string) (time.Duration, error)
	// urlTest is one health check of a member; tests replace it.
	urlTest func(ctx context.Context, link string, ob adapter.Outbound) (uint16, error)

	runCtx   context.Context // the running group's context (for probes after a failure)
	live     map[string]int  // open TCP connections by source address: the member each went through
	probes   int             // probes running now (smartfeedback.go)
	logLimit smartLogLimit   // debug lines (smartfeedback.go)
}

func newSmart(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, opt smartOptions) (adapter.Outbound, error) {
	if len(opt.Outbounds) == 0 {
		return nil, E.New("missing tags")
	}
	for i, t := range opt.Outbounds {
		if slices.Contains(opt.Outbounds[:i], t) {
			return nil, E.New("duplicate tag: ", t)
		}
	}
	s := &smart{
		Adapter:  outbound.NewAdapter(core.TypeSmart, tag, []string{N.NetworkTCP, N.NetworkUDP}, opt.Outbounds),
		ctx:      ctx,
		manager:  service.FromContext[adapter.OutboundManager](ctx),
		logger:   logger,
		tags:     opt.Outbounds,
		link:     opt.URL,
		interval: time.Duration(opt.Interval),
		timeout:  time.Duration(opt.Timeout),
		now:      time.Now,
		hist:     make([]smartHistory, len(opt.Outbounds)),
		wake:     make(chan struct{}, 1),
		dests:    newSmartDests(smartDestMax),
		rnd:      rand.Float64,
		cur:      -1, // undecided until a member tests good or connects
	}
	s.measure = s.measureHandshake
	s.urlTest = func(ctx context.Context, link string, ob adapter.Outbound) (uint16, error) {
		return urltest.URLTest(ctx, link, ob)
	}
	if s.interval <= 0 {
		s.interval = fallbackDefaultInterval
	}
	if s.timeout <= 0 {
		s.timeout = fallbackDefaultTimeout
	}
	return s, nil
}

func (s *smart) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	switch stage {
	case adapter.StartStateStart:
		for i, t := range s.tags {
			ob, ok := s.manager.Outbound(t)
			if !ok {
				return E.New("outbound ", i, " not found: ", t)
			}
			s.members = append(s.members, ob)
		}
		s.history = service.PtrFromContext[urltest.HistoryStorage](s.ctx)
	case adapter.StartStateStarted:
		ctx, cancel := context.WithCancel(s.ctx)
		s.mu.Lock()
		s.lastUsed = s.now() // test once at start
		s.runCtx = ctx
		s.mu.Unlock()
		go s.loop(ctx)
		scope.Add(func() error { cancel(); return nil })
	}
	return nil
}

func (s *smart) idle() time.Duration { return max(fallbackIdle, s.interval) }

// loop runs health checks every interval while the group is in use, and
// at once when woken (the group was used after being idle), and probe
// rounds every smartProbeEvery while it is in use.
func (s *smart) loop(ctx context.Context) {
	tick := time.NewTicker(s.interval)
	defer tick.Stop()
	probe := time.NewTicker(smartProbeEvery)
	defer probe.Stop()
	s.check(ctx, false)
	for {
		select {
		case <-ctx.Done():
			return
		case <-probe.C:
			s.mu.Lock()
			active := s.now().Sub(s.lastUsed) < smartProbeActive
			s.mu.Unlock()
			if active {
				go s.probeRound(ctx)
			}
		case <-tick.C:
			s.mu.Lock()
			active := s.now().Sub(s.lastUsed) < s.idle()
			s.mu.Unlock()
			if active {
				s.check(ctx, false)
			}
		case <-s.wake:
			s.check(ctx, false)
		}
	}
}

func (s *smart) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// A health check round in a group of more than smartCheckBest +
// smartCheckRotate members tests every member not tested yet (all of them
// in the first round, and after a reload), the current member, the
// smartCheckBest best-scoring others and smartCheckRotate more in turn, so
// a group over hundreds of nodes does not test them all every interval.
// At most smartCheckParallel tests run at once, in this order: the
// current member, the best ones, then the untested ones whose last check
// was fastest (stored history), so one slow or dead member does not hold
// a slot a working one needs.
const (
	smartCheckBest     = 6
	smartCheckRotate   = 6
	smartCheckParallel = 32
)

// checkSetLocked is which members a round tests (all of them when asked).
func (s *smart) checkSetLocked(now time.Time, all bool) []int {
	n := len(s.members)
	out := make([]int, 0, min(n, smartCheckBest+smartCheckRotate+1))
	if all || n <= smartCheckBest+smartCheckRotate {
		for i := range n {
			out = append(out, i)
		}
		return out
	}
	picked := make([]bool, n)
	add := func(i int) {
		if !picked[i] {
			picked[i] = true
			out = append(out, i)
		}
	}
	scores := s.scoresLocked(now)
	if s.cur >= 0 {
		add(s.cur)
	}
	var untested []int
	delay := map[int]uint16{}
	for i, sc := range scores {
		if !sc.Known {
			untested = append(untested, i)
			if s.history != nil {
				if h := s.history.LoadURLTestHistory(group.RealTag(s.members[i], "")); h != nil {
					delay[i] = h.Delay
				}
			}
		}
	}
	sort.SliceStable(untested, func(a, b int) bool {
		da, oka := delay[untested[a]]
		db, okb := delay[untested[b]]
		return oka && (!okb || da < db)
	})
	for _, i := range untested {
		add(i)
	}
	byScore := make([]int, 0, n)
	for i, sc := range scores {
		if sc.Known && !sc.Down && i != s.cur {
			byScore = append(byScore, i)
		}
	}
	sort.SliceStable(byScore, func(a, b int) bool { return scores[byScore[a]].Score > scores[byScore[b]].Score })
	for _, i := range byScore[:min(smartCheckBest, len(byScore))] {
		add(i)
	}
	for k, added := 0, 0; k < n && added < smartCheckRotate; k++ {
		i := (s.checkNext + k) % n
		if !picked[i] {
			add(i)
			added++
		}
		s.checkNext = (i + 1) % n
	}
	return out
}

// check tests members concurrently (see checkSetLocked; all of them when
// all is set). Each result counts as it comes (see below); a move to a
// better member is judged on the whole round.
func (s *smart) check(ctx context.Context, all bool) {
	s.mu.Lock()
	if s.checking {
		s.mu.Unlock()
		return
	}
	s.checking = true
	set := s.checkSetLocked(s.now(), all)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.checking = false
		s.mu.Unlock()
	}()
	type result struct {
		i   int
		ms  uint16
		err error
	}
	results := make(chan result, len(set))
	slots := make(chan struct{}, smartCheckParallel)
	// Tests start in the order of set, smartCheckParallel at a time.
	go func() {
		for k, i := range set {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				for _, j := range set[k:] {
					results <- result{i: j, err: ctx.Err()}
				}
				return
			}
			go func(i int, ob adapter.Outbound) {
				defer func() { <-slots }()
				tctx, cancel := context.WithTimeout(ctx, s.timeout)
				defer cancel()
				ms, err := s.urlTest(tctx, s.link, ob)
				results <- result{i, ms, err}
			}(i, s.members[i])
		}
	}()
	// Each result is recorded as it comes. A group with no member yet, or
	// whose member is down or untested, moves at once to a member that
	// tested good: one slow or dead member never holds the decision. A
	// move to a merely better member waits for the whole round.
	for range set {
		r := <-results
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		now := s.now()
		tag := group.RealTag(s.members[r.i], "")
		if r.err != nil {
			s.hist[r.i].add(smartResult{at: now, test: true})
			if s.history != nil {
				s.history.DeleteURLTestHistory(tag)
			}
		} else {
			s.hist[r.i].add(smartResult{at: now, ok: true, ms: int(r.ms), test: true})
			if s.history != nil {
				s.history.StoreURLTestHistory(tag, &adapter.URLTestHistory{Time: now, Delay: r.ms})
			}
		}
		s.decideUrgentLocked(now)
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decideLocked(s.now())
}

// scoresLocked scores every member now.
func (s *smart) scoresLocked(now time.Time) []smartScore {
	out := make([]smartScore, len(s.hist))
	for i := range s.hist {
		out[i] = s.hist[i].score(now)
	}
	return out
}

// decideLocked moves to another member when smartDecide says so.
func (s *smart) decideLocked(now time.Time) { s.decide(now, false) }

// decideUrgentLocked moves only when the group has no member, or its
// member is down or untested; not to a merely better one.
func (s *smart) decideUrgentLocked(now time.Time) { s.decide(now, true) }

func (s *smart) decide(now time.Time, urgent bool) {
	scores := s.scoresLocked(now)
	cur := s.cur
	next, move := smartDecide(cur, scores, now, s.switched)
	if next == cur || next < 0 || urgent && move == smartBetter {
		return
	}
	if move == smartStay {
		s.cur, s.switched = next, now
		return
	}
	var fs smartScore
	from := ""
	if cur >= 0 {
		from, fs = s.tags[cur], scores[cur]
	}
	s.setLocked(next, move, smartReason(move, from, s.tags[next], fs, scores[next]), now)
}

// setLocked makes member i the group's, saying why.
func (s *smart) setLocked(i int, move smartMove, reason string, now time.Time) {
	from := ""
	if s.cur >= 0 {
		from = s.tags[s.cur]
	}
	s.cur, s.switched = i, now
	s.last = &core.GroupSwitch{From: from, To: s.tags[i], Reason: reason, Failover: move == smartFailover, At: now}
	s.logger.Info("now on ", s.tags[i], ": ", reason)
}

// pickLocked is the member connections on network go to now: the current
// one, or the best that tested good and carries the network when it does
// not; -1 while the group has no member yet.
func (s *smart) pickLocked(network string) int {
	if s.cur < 0 {
		return -1
	}
	if s.carries(s.cur, network) {
		return s.cur
	}
	scores := s.scoresLocked(s.now())
	best := -1
	for i, sc := range scores {
		if sc.Known && !sc.Down && s.carries(i, network) && (best < 0 || sc.Score > scores[best].Score) {
			best = i
		}
	}
	return best
}

// carriesLocked says member i carries network.
func (s *smart) carries(i int, network string) bool {
	return slices.Contains(s.members[i].Network(), network)
}

// smartRaceWidth is how many members one TCP connection may try.
const smartRaceWidth = 4

// smartPlan is how one connection goes: the members to dial in order
// (cands, at most smartRaceWidth), how long to wait for each before adding
// the next (waits), the destination the results go to (nil when the
// connection has no destination to score), and whether nothing had tested
// good (cold: then the first to connect becomes the group's member).
// first and second are cands[0] and cands[1] (-1 when absent).
type smartPlan struct {
	first, second int
	cands         []int
	waits         []time.Duration
	lats          []float64 // the candidates' connect latencies (ms, 0 unknown)
	dest          *smartDest
	cold          bool
}

// candidatesLocked orders the members a connection on network may use:
// first (when it tested good), then the others that tested good, best
// score first. Members nothing got through are used only when no member
// tested good: then first (when set), the untested ones (by their last
// health check delay, then in order), and last the ones that are down.
func (s *smart) candidatesLocked(scores []smartScore, first int, network string) (out []int, cold bool) {
	n := len(scores)
	good := func(i int) bool { return scores[i].Known && !scores[i].Down && s.carries(i, network) }
	add := func(i int) {
		if len(out) < smartRaceWidth && !slices.Contains(out, i) {
			out = append(out, i)
		}
	}
	var tested []int
	for i := range n {
		if good(i) {
			tested = append(tested, i)
		}
	}
	if len(tested) > 0 {
		sort.SliceStable(tested, func(a, b int) bool { return scores[tested[a]].Score > scores[tested[b]].Score })
		if first >= 0 && good(first) {
			add(first)
		}
		for _, i := range tested {
			add(i)
		}
		return out, false
	}
	if first >= 0 && s.carries(first, network) {
		add(first)
	}
	var untested []int
	delay := map[int]uint16{}
	for i := range n {
		if !scores[i].Known && !scores[i].Down && s.carries(i, network) {
			untested = append(untested, i)
			if s.history != nil {
				if h := s.history.LoadURLTestHistory(group.RealTag(s.members[i], "")); h != nil {
					delay[i] = h.Delay
				}
			}
		}
	}
	sort.SliceStable(untested, func(a, b int) bool {
		da, oka := delay[untested[a]]
		db, okb := delay[untested[b]]
		return oka && (!okb || da < db)
	})
	for _, i := range untested {
		add(i)
	}
	for i := range n {
		if s.carries(i, network) {
			add(i) // everything is down: keep trying
		}
	}
	return out, true
}

func planOf(cands []int, scores []smartScore, d *smartDest, cold bool) smartPlan {
	p := smartPlan{first: -1, second: -1, cands: cands, dest: d, cold: cold}
	if len(cands) > 0 {
		p.first = cands[0]
	}
	if len(cands) > 1 {
		p.second = cands[1]
	}
	for _, i := range cands {
		p.waits = append(p.waits, raceDelay(scores[i].Latency))
		p.lats = append(p.lats, scores[i].Latency)
	}
	return p
}

// plan picks the members for a new connection to destination key on
// network. A destination starts on the group's member and then keeps the
// member that scores best for it, moving like the group does (at once
// when its member is down for it, else after the cooldown to a clearly
// better one). Now and then a connection tries the runner-up first.
func (s *smart) plan(key, network string) smartPlan {
	return s.planFor(context.Background(), key, network)
}

// planFor is plan for a connection with context ctx (for its debug lines).
func (s *smart) planFor(ctx context.Context, key, network string) smartPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.Sub(s.lastUsed) >= s.idle() {
		s.poke()
	}
	s.lastUsed = now
	group := s.scoresLocked(now)
	if key == "" {
		cands, cold := s.candidatesLocked(group, s.cur, network)
		return planOf(cands, group, nil, cold)
	}
	d := s.dests.get(key)
	d.used = now
	// The destination's member is decided on its scores whatever the
	// network; a member that cannot carry this connection's network is
	// passed over for this connection only, so a UDP flow to a site never
	// moves where its TCP connections go (or the other way round).
	all := make([]smartScore, len(group))
	scores := make([]smartScore, len(group))
	for i := range group {
		all[i] = smartDestScore(group[i], d.hist[i], now)
		scores[i] = all[i]
		if !s.carries(i, network) {
			scores[i].Down = true
		}
	}
	if d.cur < 0 || d.cur >= len(all) {
		// A new destination starts on the group's member, and keeps it
		// for the cooldown unless it fails there.
		d.cur, d.switched = s.cur, now
		if s.cur >= 0 {
			s.debugf(ctx, "new destination %s: on %s, the group's member", key, s.tags[s.cur])
		}
	}
	// Dial times only time the proxy server: once probes timed the site
	// itself, they alone move it to a faster member; here only a member
	// that is down for it is left.
	if next, move := smartDecide(d.cur, all, now, d.switched); next >= 0 && next != d.cur && (move != smartBetter || !d.probed()) {
		s.moveDestLocked(ctx, d, next, now, smartMoveWhy(move))
	}
	cands, cold := s.candidatesLocked(scores, d.cur, network)
	if !cold && len(cands) > 1 && d.hasResults() && s.rnd() < smartExplore {
		cands[0], cands[1] = cands[1], cands[0]
	}
	return planOf(cands, scores, d, cold)
}

// won records that member i connected first for plan p: with nothing
// tested yet it becomes the group's member, and a destination without
// one takes it.
func (s *smart) won(ctx context.Context, p smartPlan, i int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if p.cold && s.cur < 0 {
		s.setLocked(i, smartConnected, smartReason(smartConnected, "", s.tags[i], smartScore{}, smartScore{}), now)
	}
	if p.dest != nil && p.dest.cur < 0 {
		p.dest.cur, p.dest.switched = i, now
		s.debugf(ctx, "new destination %s: on %s, first to connect (nothing tested yet)", p.dest.key, s.tags[i])
	}
}

// result records a real connection through member i that took took, for
// the group and for its destination (d, when not nil). Connections the
// app closed or canceled say nothing about the member. A UDP "connection"
// opens without talking to the server, so only its failures count.
//
// A failure to a destination counts against the member there. In the
// group's run of failures it counts once per destination: failures to
// smartMaxFailures different destinations in a row take the member down
// everywhere, while a site that refuses it (however many connections the
// app opens to it) does not. It never counts in the member's success rate
// over the group: a line that one site refuses is no worse for the others.
func (s *smart) result(ctx context.Context, d *smartDest, i int, network string, took time.Duration, err error) {
	if err != nil && E.IsClosedOrCanceled(err) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	h := &s.hist[i]
	var r smartResult
	switch {
	case err != nil && d != nil:
		s.logger.ErrorContext(ctx, err)
		s.failLocked(ctx, d, i, now, smartFailDial)
		return
	case err != nil:
		s.logger.ErrorContext(ctx, err)
		r = smartResult{at: now}
	case network == N.NetworkUDP:
		h.failures, h.failDests = 0, nil
		if d != nil {
			d.history(i).failures = 0
		}
		return
	default:
		r = smartResult{at: now, ok: true, ms: int(took.Milliseconds()), dialed: true}
	}
	h.add(r)
	if d != nil {
		d.history(i).add(r)
	}
	// With no member yet, the connection that got through first makes it
	// (won), saying so; a health check decides otherwise.
	if s.cur >= 0 {
		s.decideLocked(now)
	}
}

// rate records the download speed of a long connection through member i.
func (s *smart) rate(d *smartDest, i int, bps float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := smartRate{at: s.now(), bps: bps}
	s.hist[i].addRate(r)
	if d != nil {
		d.history(i).addRate(r)
	}
}

// smartDialed is one dial's outcome.
type smartDialed struct {
	i    int
	conn net.Conn
	err  error
	took time.Duration
}

// race dials p.cands in turn: the first, then the next when the one
// before has not connected after its wait, or at once when one fails. The
// first connection that opens is used; the others are closed when they
// open, and every outcome is recorded (a later connection as slower, a
// failure as such). The app gets an error only when every candidate
// failed. The dial contexts of the second and later candidates are never
// canceled, so a connection that opens keeps working.
func (s *smart) race(ctx context.Context, network string, dest M.Socksaddr, p smartPlan) (net.Conn, error) {
	nw := N.NetworkName(network)
	out := make(chan smartDialed, len(p.cands))
	dial := func(i int, c context.Context) {
		start := time.Now()
		conn, err := s.members[i].DialContext(c, network, dest)
		out <- smartDialed{i, conn, err, time.Since(start)}
	}
	go dial(p.cands[0], ctx)
	started, received := 1, 0
	timer := time.NewTimer(p.waits[0])
	defer timer.Stop()
	startNext := func(why string) {
		if started < len(p.cands) {
			k := started
			started++
			if p.dest != nil {
				s.debugf(ctx, "race for %s: also dialing %s (%s)", p.dest.key, s.tags[p.cands[k]], why)
			}
			go dial(p.cands[k], context.WithoutCancel(ctx))
			timer.Reset(p.waits[k])
		}
	}
	// The rest, after the connection was decided: close what opens and
	// record every outcome.
	drain := func(pending int) {
		for range pending {
			r := <-out
			s.result(ctx, p.dest, r.i, nw, r.took, r.err)
			if r.err == nil {
				_ = r.conn.Close()
			}
		}
	}
	var firstErr error
	for {
		select {
		case r := <-out:
			received++
			s.result(ctx, p.dest, r.i, nw, r.took, r.err)
			if r.err == nil {
				if pending := started - received; pending > 0 {
					go drain(pending)
				}
				s.won(ctx, p, r.i)
				if started > 1 && p.dest != nil {
					s.debugf(ctx, "race for %s: %s won", p.dest.key, s.tags[r.i])
				}
				return s.wrap(ctx, r.conn, p, r.i, dest), nil
			}
			if r.i == p.cands[0] || firstErr == nil {
				firstErr = r.err
			}
			if ctx.Err() == nil && started < len(p.cands) {
				startNext(s.tags[r.i] + " failed") // one failed: the next at once
				continue
			}
			if received < started {
				continue
			}
			return nil, firstErr
		case <-timer.C:
			startNext(s.tags[p.cands[started-1]] + " slow to connect")
		case <-ctx.Done():
			go drain(started - received)
			return nil, ctx.Err()
		}
	}
}

// All lists the members.
func (s *smart) All() []string { return s.tags }

// Selected is the member connections on network go to now.
func (s *smart) Selected(network string) adapter.Outbound {
	if network == "" {
		network = N.NetworkTCP
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.pickLocked(network); i >= 0 {
		return s.members[i]
	}
	return nil // no member yet: nothing has tested good or connected
}

// Scores reports every member's score and the latest switch.
func (s *smart) Scores() (map[string]core.MemberScore, *core.GroupSwitch) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]core.MemberScore{}
	for i, sc := range s.scoresLocked(s.now()) {
		m := core.MemberScore{Score: int(sc.Score + 0.5), Samples: sc.Samples, Down: sc.Down, DownReason: sc.DownCode, Failures: sc.Failures}
		if sc.Known {
			m.SuccessRate = math.Round(sc.Success*100) / 100
			m.LatencyMS = int(sc.Latency + 0.5)
			m.Few = sc.Few()
		}
		out[s.tags[i]] = m
	}
	var last *core.GroupSwitch
	if s.last != nil {
		l := *s.last
		last = &l
	}
	return out, last
}

// SiteMoves is how many destinations moved to another member in the last
// hour: a count, never which ones.
func (s *smart) SiteMoves() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.siteMovesLocked(s.now())
}

// URLTest tests every member now.
func (s *smart) URLTest(ctx context.Context) (map[string]uint16, error) {
	s.check(ctx, true)
	out := map[string]uint16{}
	for _, ob := range s.members {
		if s.history != nil {
			if h := s.history.LoadURLTestHistory(group.RealTag(ob, "")); h != nil {
				out[ob.Tag()] = h.Delay
			}
		}
	}
	return out, nil
}

// DialContext implements adapter.Outbound.
func (s *smart) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	nw := N.NetworkName(network)
	p := s.planFor(ctx, smartDestKey(adapter.ContextFrom(ctx), dest), nw)
	if p.first < 0 {
		return nil, E.New("missing supported outbound")
	}
	if p.dest != nil && nw == N.NetworkTCP {
		host := dest.Fqdn
		if meta := adapter.ContextFrom(ctx); meta != nil && meta.Domain != "" {
			host = meta.Domain
		}
		s.mu.Lock()
		// For probing (smartprobe.go); kept in memory only, never logged.
		p.dest.addr, p.dest.host = dest, host
		s.mu.Unlock()
	}
	if nw == N.NetworkTCP && smartRacing && p.second >= 0 {
		return s.race(ctx, network, dest, p)
	}
	start := time.Now()
	conn, err := s.members[p.first].DialContext(ctx, network, dest)
	s.result(ctx, p.dest, p.first, nw, time.Since(start), err)
	if err != nil {
		return conn, err
	}
	s.won(ctx, p, p.first)
	if nw != N.NetworkTCP {
		return conn, nil
	}
	return s.wrap(ctx, conn, p, p.first, dest), nil
}

// ListenPacket implements adapter.Outbound.
func (s *smart) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	p := s.planFor(ctx, smartDestKey(adapter.ContextFrom(ctx), dest), N.NetworkUDP)
	if p.first < 0 {
		return nil, E.New("missing supported outbound")
	}
	conn, err := s.members[p.first].ListenPacket(ctx, dest)
	s.result(ctx, p.dest, p.first, N.NetworkUDP, 0, err)
	if err == nil && p.dest != nil {
		s.mu.Lock()
		if p.dest.cur < 0 {
			p.dest.cur, p.dest.switched = p.first, s.now()
		}
		s.mu.Unlock()
	}
	return conn, err
}

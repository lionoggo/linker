package singbox

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"slices"
	"sort"
	"sync"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// A smart group also probes the destinations in use: now and then it
// measures how long reaching a destination takes through its member and
// through one challenger, and moves the destination to the challenger
// when that is clearly faster (the 15% and 5 points of smartDecide, after
// the cooldown). Over a few rounds each site settles on its own fastest
// line instead of the group's. The time measured is a TLS handshake with
// the site (port 443) or an HTTP HEAD answer (port 80): many protocols
// return from a dial before the far end is reached, so the dial alone
// would only time the proxy server. No app data is sent; the connection
// is closed at once.
const (
	smartProbeEvery    = 30 * time.Second // between probe rounds, while the group is in use
	smartProbeActive   = 10 * time.Minute // destinations used this recently are probed
	smartProbePerDest  = 2                // probes per destination ...
	smartProbeWindow   = 5 * time.Minute  // ... per this long
	smartProbeParallel = 4                // probes at once over the group, and per round
	smartProbeFresh    = 5 * time.Minute  // a challenger probed this recently is skipped
	smartProbeSamples  = 8                // probe results kept per destination and member
	smartSiteMovesFor  = time.Hour        // site moves are counted over this long
)

// smartProbing turns probing on (an internal switch, for debugging).
var smartProbing = true

// smartProbePort says a destination port can be probed: TLS (a handshake)
// or 80 (an HTTP HEAD). Other protocols are not probed: many proxies send
// nothing to the site until the app writes, and writing to an unknown
// service is not safe; their connections still report failures
// (smartfeedback.go).
func smartProbePort(port uint16) bool { return smartTLSPort(port) || port == 80 }

// smartProbeJob compares member cur and a challenger for one destination.
type smartProbeJob struct {
	d               *smartDest
	addr            M.Socksaddr
	host            string
	cur, challenger int
}

// probeJobsLocked picks this round's probes: destinations used lately
// whose member is set, on port 443 or 80 with a name, not probed too often;
// each with the next challenger in turn among the members that tested
// good (best first), skipping ones probed there lately.
func (s *smart) probeJobsLocked(now time.Time) []smartProbeJob {
	scores := s.scoresLocked(now)
	var ranked []int
	for i, sc := range scores {
		if sc.Known && !sc.Down && s.carries(i, N.NetworkTCP) {
			ranked = append(ranked, i)
		}
	}
	sort.SliceStable(ranked, func(a, b int) bool { return scores[ranked[a]].Score > scores[ranked[b]].Score })
	var jobs []smartProbeJob
	for e := s.dests.order.Front(); e != nil && len(jobs) < smartProbeParallel; e = e.Next() {
		d := e.Value.(*smartDest)
		if now.Sub(d.used) > smartProbeActive {
			break // the list is most recent first
		}
		if d.cur < 0 || !smartProbePort(d.addr.Port) {
			continue
		}
		d.probes = slices.DeleteFunc(d.probes, func(t time.Time) bool { return now.Sub(t) >= smartProbeWindow })
		if len(d.probes) >= smartProbePerDest {
			continue
		}
		challenger := -1
		for k := range ranked {
			i := ranked[(d.next+k)%len(ranked)]
			if i == d.cur {
				continue
			}
			if h := d.probe[i]; h != nil && len(h.results) > 0 && now.Sub(h.results[len(h.results)-1].at) < smartProbeFresh {
				continue
			}
			challenger = i
			d.next = (d.next + k + 1) % len(ranked)
			break
		}
		if challenger < 0 {
			continue
		}
		d.probes = append(d.probes, now)
		jobs = append(jobs, smartProbeJob{d: d, addr: d.addr, host: d.host, cur: d.cur, challenger: challenger})
	}
	return jobs
}

// probeRound runs this round's probes, smartProbeParallel at most.
func (s *smart) probeRound(ctx context.Context) {
	if !smartProbing {
		return
	}
	s.mu.Lock()
	if s.probing {
		s.mu.Unlock()
		return
	}
	s.probing = true
	jobs := s.probeJobsLocked(s.now())
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.probing = false
		s.mu.Unlock()
	}()
	var wg sync.WaitGroup
	for _, j := range jobs {
		wg.Add(1)
		go func(j smartProbeJob) {
			defer wg.Done()
			s.runProbe(ctx, j)
		}(j)
	}
	wg.Wait()
}

// runProbe measures the destination through its member and the
// challenger at the same time, records both, and moves the destination
// when the challenger is clearly faster. A member that fails while the
// challenger gets through counts as failed for the destination.
func (s *smart) runProbe(ctx context.Context, j smartProbeJob) {
	type res struct {
		took time.Duration
		err  error
	}
	var cur, ch res
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); cur.took, cur.err = s.measure(ctx, j.cur, j.addr, j.host) }()
	go func() { defer wg.Done(); ch.took, ch.err = s.measure(ctx, j.challenger, j.addr, j.host) }()
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	d := j.d
	if d.probe == nil {
		d.probe = map[int]*smartHistory{}
	}
	note := func(i int, r res) {
		h := d.probe[i]
		if h == nil {
			h = &smartHistory{limit: smartProbeSamples}
			d.probe[i] = h
		}
		if r.err != nil {
			h.add(smartResult{at: now, test: true})
		} else {
			h.add(smartResult{at: now, ok: true, ms: int(r.took.Milliseconds()), test: true})
		}
	}
	note(j.cur, cur)
	note(j.challenger, ch)
	show := func(r res) string {
		if r.err != nil {
			return "failed"
		}
		return r.took.Round(time.Millisecond).String()
	}
	s.debugf(ctx, "probe %s: %s %s, %s %s", d.key, s.tags[j.cur], show(cur), s.tags[j.challenger], show(ch))
	if d.cur != j.cur {
		return // the destination moved meanwhile
	}
	if cur.err != nil && ch.err == nil {
		d.history(j.cur).add(smartResult{at: now}) // down for this destination
		s.moveDestLocked(ctx, d, j.challenger, now, "the probe failed through its member and got through the other")
		return
	}
	// Compare on probe results only: handshake times, not dial times.
	scores := make([]smartScore, len(s.members))
	for i, h := range d.probe {
		scores[i] = h.score(now)
	}
	if next, move := smartDecide(d.cur, scores, now, d.switched); move == smartBetter && next == j.challenger {
		s.moveDestLocked(ctx, d, next, now, "the probe found the other clearly faster")
	}
}

// moveDestLocked moves destination d to member i (why says why, for the
// debug line), counting the move.
func (s *smart) moveDestLocked(ctx context.Context, d *smartDest, i int, now time.Time, why string) {
	if d.cur == i {
		return
	}
	if d.cur >= 0 {
		s.siteMoves = append(s.siteMoves, now)
		s.debugf(ctx, "destination %s moved from %s to %s: %s", d.key, s.tags[d.cur], s.tags[i], why)
	}
	d.cur, d.switched = i, now
}

// probeNow probes destination d at once after a connection through member
// failed failed there: failed against the best other member that tested
// good, within the per-destination limit.
func (s *smart) probeNow(d *smartDest, failed int) {
	if !smartProbing {
		return
	}
	s.mu.Lock()
	ctx := s.runCtx
	now := s.now()
	if ctx == nil || s.probes >= smartProbeParallel || d.cur != failed || !smartProbePort(d.addr.Port) {
		s.mu.Unlock()
		return
	}
	d.probes = slices.DeleteFunc(d.probes, func(t time.Time) bool { return now.Sub(t) >= smartProbeWindow })
	if len(d.probes) >= smartProbePerDest {
		s.mu.Unlock()
		return
	}
	scores := s.scoresLocked(now)
	challenger := -1
	for i, sc := range scores {
		if i != failed && sc.Known && !sc.Down && s.carries(i, N.NetworkTCP) && (challenger < 0 || sc.Score > scores[challenger].Score) {
			challenger = i
		}
	}
	if challenger < 0 {
		s.mu.Unlock()
		return
	}
	d.probes = append(d.probes, now)
	s.probes++
	j := smartProbeJob{d: d, addr: d.addr, host: d.host, cur: failed, challenger: challenger}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.probes--
		s.mu.Unlock()
	}()
	s.runProbe(ctx, j)
}

// siteMovesLocked is how many destinations moved to another member over
// the last smartSiteMovesFor: a count, never which ones.
func (s *smart) siteMovesLocked(now time.Time) int {
	s.siteMoves = slices.DeleteFunc(s.siteMoves, func(t time.Time) bool { return now.Sub(t) >= smartSiteMovesFor })
	return len(s.siteMoves)
}

// measureHandshake is how long reaching host at addr through member i
// takes: the dial and then a TLS handshake (port 443, the certificate
// verified) or an HTTP HEAD answer (port 80).
func (s *smart) measureHandshake(ctx context.Context, i int, addr M.Socksaddr, host string) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	start := time.Now()
	conn, err := s.members[i].DialContext(ctx, N.NetworkTCP, addr)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if smartTLSPort(addr.Port) {
		cfg := &tls.Config{ServerName: host, NextProtos: []string{"h2", "http/1.1"}}
		if host == "" || net.ParseIP(host) != nil {
			// An IP destination has no name to check the certificate
			// against; the handshake is only timed, and nothing is sent
			// over it.
			cfg.ServerName, cfg.InsecureSkipVerify = "", true
		}
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			return 0, err
		}
		return time.Since(start), nil
	}
	if host == "" {
		host = addr.AddrString()
	}
	if _, err := io.WriteString(conn, "HEAD / HTTP/1.1\r\nHost: "+host+"\r\nUser-Agent: Mozilla/5.0\r\nConnection: close\r\n\r\n"); err != nil {
		return 0, err
	}
	if _, err := bufio.NewReader(conn).ReadByte(); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

var _ net.Conn = (*smartConn)(nil)

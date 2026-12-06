package singbox

import (
	"container/list"
	"strconv"
	"strings"
	"time"

	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
	"golang.org/x/net/publicsuffix"
)

// A smart group also scores its members per destination: a line that is
// fast for one site can be slow or blocked for another. New connections
// to a destination go to the member that works best for it, falling back
// to the member's score over the whole group while the destination has
// few results. Scores carry numbers only; destinations are never logged.
const (
	// smartDestMax destinations are remembered, least recently used
	// first out.
	smartDestMax = 2048
	// smartDestSamples results are kept per destination and member.
	smartDestSamples = 16
	// smartDestEnough: with at least this weight of recent results (about
	// three), a destination's own score is used instead of the group's.
	smartDestEnough = 3.0
	// smartRaceCap is the longest a TCP connection waits for the best
	// member before also dialing the runner-up; with a known connect
	// latency L it waits smartRaceFactor × L, at least smartRaceMin.
	smartRaceCap    = 300 * time.Millisecond
	smartRaceMin    = 50 * time.Millisecond
	smartRaceFactor = 1.5
	// smartExplore is the share of new connections to a destination with
	// results that try the runner-up instead, to keep learning.
	smartExplore = 0.05
	// A connection reports its download speed from bursts of reads that
	// arrive back to back (no pause of smartBurstGap), last at least
	// smartBurstTime and move at least smartRateBytes (see smartConn).
	smartRateBytes = 256 << 10
	smartBurstGap  = 50 * time.Millisecond
	smartBurstTime = 500 * time.Millisecond
)

// smartRacing turns TCP connect racing on (tests turn it off).
var smartRacing = true

// smartDestKey is what a destination is scored by: the registrable domain
// (www.example.co.uk and api.example.co.uk share one) when the connection
// has a domain, else the IPv4 /24 or IPv6 /48 it goes to. The domain is
// the one the connection already carries (the destination, or a sniffed
// one when sniffing is on); nothing is sniffed for this. "" when there is
// neither.
func smartDestKey(meta *adapter.InboundContext, dest M.Socksaddr) string {
	name := ""
	if meta != nil && meta.Domain != "" {
		name = meta.Domain
	} else if dest.IsFqdn() {
		name = dest.Fqdn
	}
	if name != "" {
		name = strings.TrimSuffix(strings.ToLower(name), ".")
		d, err := publicsuffix.EffectiveTLDPlusOne(name)
		if err != nil || smartWildcardDNS[d] || smartEmbedsIP(strings.TrimSuffix(name, d)) {
			// Each name under a wildcard DNS service is its own site (the
			// service is not on the public suffix list).
			return name
		}
		return d
	}
	if !dest.Addr.IsValid() {
		return ""
	}
	a := dest.Addr.Unmap()
	bits := 48
	if a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// smartDest is what a smart group knows about one destination: results
// per member (only members it has used) and the member it sticks to.
type smartDest struct {
	key      string
	hist     map[int]*smartHistory
	cur      int // -1: none yet
	switched time.Time
	used     time.Time             // the latest connection to it
	addr     M.Socksaddr           // the latest TCP destination, for probing; in memory only
	host     string                // the name the connection carried (for the TLS handshake of a probe)
	probe    map[int]*smartHistory // handshake times from probes (smartprobe.go)
	probes   []time.Time           // when it was probed lately
	next     int                   // where the next challenger is looked for
}

// smartWildcardDNS are domains whose names stand for an IP address
// (1-2-3-4.sslip.io is 1.2.3.4): each name is a different server.
var smartWildcardDNS = map[string]bool{"sslip.io": true, "nip.io": true, "xip.io": true, "traefik.me": true}

// smartEmbedsIP says the labels in front of a registrable domain spell an
// IPv4 address (1-2-3-4. or 1.2.3.4.), as wildcard DNS services do.
func smartEmbedsIP(prefix string) bool {
	parts := strings.FieldsFunc(prefix, func(r rune) bool { return r == '.' || r == '-' })
	run := 0
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err == nil && n >= 0 && n <= 255 && len(p) <= 3 {
			if run++; run == 4 {
				return true
			}
			continue
		}
		run = 0
	}
	return false
}

func (d *smartDest) history(i int) *smartHistory {
	h := d.hist[i]
	if h == nil {
		h = &smartHistory{limit: smartDestSamples}
		d.hist[i] = h
	}
	return h
}

// probed says the destination has probe results.
func (d *smartDest) probed() bool {
	for _, h := range d.probe {
		if len(h.results) > 0 {
			return true
		}
	}
	return false
}

// hasResults says the destination has results of its own.
func (d *smartDest) hasResults() bool {
	for _, h := range d.hist {
		if len(h.results) > 0 {
			return true
		}
	}
	return false
}

// smartDests is a bounded set of destinations, least recently used out
// first.
type smartDests struct {
	max   int
	order *list.List // of *smartDest, most recent first
	byKey map[string]*list.Element
}

func newSmartDests(max int) *smartDests {
	return &smartDests{max: max, order: list.New(), byKey: map[string]*list.Element{}}
}

// get returns the destination for key, creating it (and dropping the least
// recently used one when full) if needed.
func (c *smartDests) get(key string) *smartDest {
	if e, ok := c.byKey[key]; ok {
		c.order.MoveToFront(e)
		return e.Value.(*smartDest)
	}
	d := &smartDest{key: key, hist: map[int]*smartHistory{}, cur: -1}
	c.byKey[key] = c.order.PushFront(d)
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byKey, last.Value.(*smartDest).key)
	}
	return d
}

// peek returns the destination for key without creating it or changing
// its place.
func (c *smartDests) peek(key string) *smartDest {
	if e, ok := c.byKey[key]; ok {
		return e.Value.(*smartDest)
	}
	return nil
}

func (c *smartDests) len() int { return c.order.Len() }

// smartDestScore is how a member scores for a destination: its own score
// there when the destination has enough recent results through it, else
// the member's score over the whole group. A member whose latest
// connection there failed is down for the destination for smartCooldown,
// then tried again. A member
// down over the whole group is down for every destination.
func smartDestScore(group smartScore, h *smartHistory, now time.Time) smartScore {
	if h == nil || len(h.results) == 0 {
		return group
	}
	s := h.score(now)
	switch {
	case h.failures > 0 && now.Sub(h.results[len(h.results)-1].at) < smartCooldown:
		s.Down, s.DownCode, s.Why = true, smartDownFailures, "connection failed for this destination"
	case s.Weight < smartDestEnough:
		s = group
	}
	if group.Down {
		s.Down, s.DownCode, s.Why = true, group.DownCode, group.Why
	}
	return s
}

// raceDelay is how long a TCP connection waits for its first member
// before also dialing the runner-up: smartRaceFactor × the member's
// connect latency (for this destination when known, else over the group),
// between smartRaceMin and smartRaceCap.
func raceDelay(latency float64) time.Duration {
	if latency <= 0 {
		return smartRaceCap
	}
	d := time.Duration(smartRaceFactor * latency * float64(time.Millisecond))
	return min(max(d, smartRaceMin), smartRaceCap)
}

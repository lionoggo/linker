package singbox

import (
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
)

// lanSourceRules are the indexes of the route rules that refuse
// connections from outside the local networks to the proxy ports
// allow_lan opens without a password (compile's lanSourceRule): an AND of
// an inbound list and an inverted source CIDR list, rejecting.
func lanSourceRules(opts option.Options) []int {
	if opts.Route == nil {
		return nil
	}
	var at []int
	for i, r := range opts.Route.Rules {
		l := r.LogicalOptions
		if r.Type != "logical" || l.Action != "reject" || len(l.Rules) != 2 {
			continue
		}
		a, b := l.Rules[0].DefaultOptions, l.Rules[1].DefaultOptions
		if len(a.Inbound) > 0 && !a.Invert && len(b.SourceIPCIDR) > 0 && b.Invert {
			at = append(at, i)
		}
	}
	return at
}

// logLANRefusals wraps those rules so that what they refuse shows in the
// log: one line a minute at most, with how many more were refused since,
// so a scan of the port cannot flood it. Install before Start; rules is
// Router.Rules (as for recordRefusals).
func logLANRefusals(rules []adapter.Rule, at []int, logf func(string)) {
	l := &refusalLog{logf: logf, every: time.Minute, now: time.Now}
	for _, i := range at {
		if i < len(rules) {
			rules[i] = &lanSourceRule{Rule: rules[i], log: l}
		}
	}
}

type lanSourceRule struct {
	adapter.Rule
	log *refusalLog
}

var _ adapter.Rule = (*lanSourceRule)(nil)

func (r *lanSourceRule) Match(md *adapter.InboundContext) bool {
	if !r.Rule.Match(md) {
		return false
	}
	r.log.refused(md.Source.Addr.Unmap())
	return true
}

// refusalLog writes the first refusal of each period and counts the rest.
type refusalLog struct {
	logf  func(string)
	every time.Duration
	now   func() time.Time

	mu     sync.Mutex
	last   time.Time
	missed int
}

func (l *refusalLog) refused(from netip.Addr) {
	l.mu.Lock()
	now := l.now()
	if !l.last.IsZero() && now.Sub(l.last) < l.every {
		l.missed++
		l.mu.Unlock()
		return
	}
	missed := l.missed
	l.last, l.missed = now, 0
	l.mu.Unlock()
	msg := fmt.Sprintf("refused a connection from %s to a port shared with the LAN: it is not on a local network", from)
	if missed > 0 {
		msg += fmt.Sprintf(" (and %d more since the last such line)", missed)
	}
	l.logf(msg)
}

// lanRefusalLogf writes to the core's log, as a warning.
func (c *Core) lanRefusalLogf(msg string) {
	logWriter{c}.WriteMessage(log.LevelWarn, msg)
}

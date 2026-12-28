package singbox

import (
	"net/netip"
	"strconv"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/core"
)

// refusedRepeat: the same refusal (network, source, destination and app)
// is recorded once in this long. An app that keeps retrying an IPv6
// address would otherwise push every other request out of the history.
const refusedRepeat = 2 * time.Second

// ipv6OffRules are the indexes of the route rules that refuse public IPv6
// when IPv6 is off: logical rules that refuse, whose first two conditions
// are ip_version 6 and not ip_is_private (compile's ipv6Reject).
func ipv6OffRules(opts option.Options) []int {
	if opts.Route == nil {
		return nil
	}
	var at []int
	for i, r := range opts.Route.Rules {
		l := r.LogicalOptions
		if r.Type != "logical" || l.Action != "reject" || len(l.Rules) < 2 {
			continue
		}
		a, b := l.Rules[0].DefaultOptions, l.Rules[1].DefaultOptions
		if a.IPVersion == 6 && !a.Invert && b.IPIsPrivate && b.Invert {
			at = append(at, i)
		}
	}
	return at
}

// recordRefusals wraps the IPv6-off rules so that what they refuse shows
// up among the closed connections: a refused request with the reason
// "IPv6 is off". sing-box tracks only connections that reach an outbound,
// and a refusal by a rule never does; refused before the handshake (in
// the TUN's check of each new connection) it is not even a connection.
// Install before Start; rules is Router.Rules, the router's own slice in
// the pinned sing-box version (as for bindDeviceIdentity).
//
// owner, when set, names the app of a refusal sing-box did not look up.
func recordRefusals(rules []adapter.Rule, at []int, log *closedLog, owner *ownerLookup) {
	for _, i := range at {
		if i < len(rules) {
			rules[i] = &refusedRule{Rule: rules[i], name: cleanRule(rules[i].String()), log: log, owner: owner}
		}
	}
}

type refusedRule struct {
	adapter.Rule
	name  string
	log   *closedLog
	owner *ownerLookup
}

var _ adapter.Rule = (*refusedRule)(nil)

func (r *refusedRule) Match(md *adapter.InboundContext) bool {
	if !r.Rule.Match(md) {
		return false
	}
	if md.Network == N.NetworkTCP || md.Network == N.NetworkUDP {
		c := refusedConnection(md, r.name)
		if c.Process == "" {
			c.Process = r.owner.now(md)
		}
		r.log.refused(c, time.Now())
	}
	return true
}

func refusedConnection(md *adapter.InboundContext, rule string) core.Connection {
	c := core.Connection{
		ID:        uuid.Must(uuid.NewV4()).String(),
		Network:   md.Network,
		Rule:      rule,
		Chain:     []string{core.PolicyReject},
		ErrorCode: core.ReasonConnIPv6Off,
		Error:     core.ConnFailureText("", core.ReasonConnIPv6Off),
	}
	if md.Destination.Addr.IsValid() {
		c.DestIP = md.Destination.Addr.Unmap().String()
	}
	if md.Destination.Port != 0 {
		c.DestPort = strconv.Itoa(int(md.Destination.Port))
	}
	if md.Source.Addr.IsValid() {
		c.SourceIP = md.Source.Addr.Unmap().String()
	}
	if md.Source.Port != 0 {
		c.SourcePort = strconv.Itoa(int(md.Source.Port))
	}
	if len(md.SourceMACAddress) > 0 {
		c.SourceMAC = md.SourceMACAddress.String()
	}
	c.SourceName = md.SourceHostname
	if md.ProcessInfo != nil {
		c.Process = md.ProcessInfo.ProcessPath
	}
	c.Inbound = md.InboundType
	if md.Inbound != "" {
		c.Inbound += "/" + md.Inbound
	}
	return c
}

// refused adds a refused connection, unless the same one was added less
// than refusedRepeat ago.
func (l *closedLog) refused(c core.Connection, now time.Time) {
	key := c.Network + " " + c.SourceIP + " " + c.SourceMAC + " " + c.Process + " " + hostPort(c.DestIP, c.DestPort)
	l.mu.Lock()
	defer l.mu.Unlock()
	if last, ok := l.lastRefused[key]; ok && now.Sub(last) < refusedRepeat {
		return
	}
	if l.lastRefused == nil || len(l.lastRefused) >= 512 {
		l.lastRefused = map[string]time.Time{}
	}
	l.lastRefused[key] = now
	c.Start, c.End = now, now
	l.seq++
	l.items = append(l.items, closedItem{seq: l.seq, conn: c})
	if n := len(l.items) - closedLimit; n > 0 {
		l.items = append([]closedItem(nil), l.items[n:]...)
	}
}

func hostPort(ip, port string) string {
	if a, err := netip.ParseAddr(ip); err == nil && port != "" {
		if p, err := strconv.Atoi(port); err == nil {
			return netip.AddrPortFrom(a, uint16(p)).String()
		}
	}
	return ip + ":" + port
}

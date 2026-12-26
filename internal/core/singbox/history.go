package singbox

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"sync"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/common/trafficcontrol"

	"github.com/chenhg5/linker/internal/core"
)

var _ core.History = (*Core)(nil)

// closedLimit is how many closed connections a core remembers; sing-box's
// tracker keeps the same number.
const closedLimit = 1000

// closedLog numbers the connections sing-box's tracker reports as closed,
// so callers can ask for only the ones they have not seen. A cursor is
// epoch<<32 | seq: the epoch changes with every start, so a cursor from an
// earlier run is recognised and answered with everything remembered.
type closedLog struct {
	mu      sync.Mutex
	epoch   uint64
	seq     uint64
	last    uuid.UUID // newest tracker entry already numbered
	hasLast bool
	items   []closedItem // oldest first, at most closedLimit
	// lastRefused is when each refusal was last added (refused).
	lastRefused map[string]time.Time
}

type closedItem struct {
	seq  uint64
	conn core.Connection
}

func newClosedLog() *closedLog {
	return &closedLog{epoch: uint64(rand.Uint32()|1) << 32}
}

// sync numbers the tracker's closed connections that are new since the
// last call. list is the tracker's closed list, oldest first.
func (l *closedLog) sync(list []*trafficcontrol.TrackerMetadata, notes *connNotes) {
	start := 0
	if l.hasLast {
		// The tracker only appends and drops from the front, so what is
		// new is whatever follows the newest entry already numbered. If
		// that entry was dropped meanwhile, everything is new.
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].ID == l.last {
				start = i + 1
				break
			}
		}
	}
	for _, m := range list[start:] {
		l.seq++
		conn := fromTracker(m)
		notes.apply(&conn, m.ID)
		l.items = append(l.items, closedItem{seq: l.seq, conn: conn})
		l.last, l.hasLast = m.ID, true
	}
	if n := len(l.items) - closedLimit; n > 0 {
		l.items = append([]closedItem(nil), l.items[n:]...)
	}
}

func (l *closedLog) since(cursor uint64) ([]core.Connection, uint64) {
	after := uint64(0)
	if cursor&^0xffffffff == l.epoch {
		after = cursor & 0xffffffff
	}
	var out []core.Connection
	for _, it := range l.items {
		if it.seq > after {
			out = append(out, it.conn)
		}
	}
	return out, l.epoch | l.seq
}

// ClosedConnections implements core.History.
func (c *Core) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	c.mu.Lock()
	m, l, notes := c.totals, c.closed, c.notes
	c.mu.Unlock()
	if m == nil || l == nil {
		return nil, since, core.ErrNotRunning
	}
	list := m.ClosedConnections()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sync(list, notes)
	out, next := l.since(since)
	return out, next, nil
}

// fromTracker converts what sing-box's tracker knows about a connection,
// the same way its clash API does for open ones (see Connections).
func fromTracker(m *trafficcontrol.TrackerMetadata) core.Connection {
	return trackerConnection(m, true)
}

// An open tracker's ClosedAt can be written concurrently by Manager.leave.
// Read it only from the closed-history copy, never from a live tracker.
func trackerConnection(m *trafficcontrol.TrackerMetadata, closed bool) core.Connection {
	md := m.Metadata
	host := md.Domain
	if host == "" {
		host = md.Destination.Fqdn
	}
	var ip, port string
	if md.Destination.Addr.IsValid() {
		ip = md.Destination.Addr.String()
	}
	if md.Destination.Port != 0 {
		port = strconv.Itoa(int(md.Destination.Port))
	}
	var process string
	if md.ProcessInfo != nil {
		process = md.ProcessInfo.ProcessPath
	}
	inbound := md.InboundType
	if md.Inbound != "" {
		inbound += "/" + md.Inbound
	}
	rule := "final"
	if m.Rule != nil {
		rule = fmt.Sprint(m.Rule)
	}
	// The tracker lists the chain innermost (node) first.
	chain := make([]string, len(m.Chain))
	for i, v := range m.Chain {
		chain[len(m.Chain)-1-i] = v
	}
	// Routing identity is an immutable tracker fact, independent of bounded
	// diagnostic notes, which may expire while a connection is still open.
	if m.OutboundType == core.TypeTailscaleDirect && len(chain) > 0 {
		chain[len(chain)-1] = core.PolicyDirect
	}
	var up, down int64
	if m.Upload != nil {
		up = m.Upload.Load()
	}
	if m.Download != nil {
		down = m.Download.Load()
	}
	var sourceIP, sourcePort string
	if md.Source.Addr.IsValid() {
		sourceIP = md.Source.Addr.String()
	}
	if md.Source.Port != 0 {
		sourcePort = strconv.Itoa(int(md.Source.Port))
	}
	var end time.Time
	if closed {
		end = m.ClosedAt
	}
	return core.Connection{
		SourceIP: sourceIP, SourcePort: sourcePort, SourceName: md.SourceHostname, SourceMAC: md.SourceMACAddress.String(),
		ID: m.ID.String(), Network: md.Network, Host: host, DestIP: ip, DestPort: port,
		Process: process, Inbound: inbound, Rule: cleanRule(rule), Chain: chain,
		Upload: up, Download: down, Start: m.CreatedAt, End: end,
	}
}

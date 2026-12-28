package singbox

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/process"
	"github.com/sagernet/sing-box/log"
)

// ownerLookup names the app behind connections the core routes without
// looking it up. sing-box looks the app up before it routes a connection
// only when a rule needs it (an app rule, enhanced mode); the lookup asks
// the system for its whole socket table (Linux: every process's open
// files; macOS: every socket), which costs about a millisecond on each new
// connection. For the request list and the app statistics, the name can
// come a moment later: ownerLookup looks it up after routing, on its own
// goroutine, and notes it with the connection (connNote.process).
//
// Under load, lookups start at most every ownerGap and are done together:
// one table read then covers the batch (sing-box's searchers keep the last
// read briefly: Linux for a second, macOS for 200 ms; Windows reads it
// each time). A connection that closed meanwhile is skipped: its socket is
// gone, and missing it would only read the table again. A full queue drops lookups rather
// than slow connections down; those connections show no app.
type ownerLookup struct {
	searcher process.Searcher
	// routerLooks reports whether sing-box looks every connection up
	// itself (a rule or a rule set needs the app): then this does not.
	routerLooks func() bool
	jobs        chan ownerJob
	stop        chan struct{}
	done        chan struct{}

	mu       sync.Mutex
	addrs    map[netip.Addr]bool // this computer's own addresses
	addrsAt  time.Time
	addrsTTL time.Duration
}

type ownerJob struct {
	network  string
	src, dst netip.AddrPort
	open     func() bool // whether the connection is still open
	set      func(path string)
}

// ownerQueue is how many lookups may wait.
const ownerQueue = 1024

// ownerGap is the least time between the starts of two batches of
// lookups. A lookup that comes after a quiet moment starts at once.
var ownerGap = 100 * time.Millisecond

// newOwnerLookup returns a running lookup, or nil where the system has no
// way to name a connection's app.
func newOwnerLookup(logger log.ContextLogger, routerLooks func() bool) *ownerLookup {
	s, err := process.NewSearcher(process.Config{Logger: logger})
	if err != nil {
		return nil
	}
	o := &ownerLookup{searcher: s, routerLooks: routerLooks, jobs: make(chan ownerJob, ownerQueue), stop: make(chan struct{}), done: make(chan struct{}), addrsTTL: 10 * time.Second}
	go o.run()
	return o
}

// Close stops the lookup; queued lookups are dropped.
func (o *ownerLookup) Close() {
	if o == nil {
		return
	}
	close(o.stop)
	<-o.done
	_ = o.searcher.Close()
}

func (o *ownerLookup) run() {
	defer close(o.done)
	var last time.Time
	for {
		var j ownerJob
		select {
		case <-o.stop:
			return
		case j = <-o.jobs:
		}
		if wait := ownerGap - time.Since(last); wait > 0 {
			select {
			case <-o.stop:
				return
			case <-time.After(wait):
			}
		}
		last = time.Now()
		batch := []ownerJob{j}
	more:
		for len(batch) < ownerQueue {
			select {
			case j := <-o.jobs:
				batch = append(batch, j)
			default:
				break more
			}
		}
		for _, j := range batch {
			if j.open != nil && !j.open() {
				continue
			}
			if path := o.find(j.network, j.src, j.dst); path != "" {
				j.set(path)
			}
		}
	}
}

// later queues a lookup of md's app; set gets the path when it is found,
// unless open (when set) says the connection closed before its turn.
// md is skipped when sing-box looked it up already, or its source is not
// on this computer (another device, through allow_lan or the gateway).
func (o *ownerLookup) later(md adapter.InboundContext, open func() bool, set func(path string)) {
	if o == nil || md.ProcessInfo != nil || o.routerLooks() {
		return
	}
	network, src, dst, ok := o.socket(&md)
	if !ok {
		return
	}
	select {
	case o.jobs <- ownerJob{network: network, src: src, dst: dst, open: open, set: set}:
	default:
	}
}

// now looks md's app up straight away (a refused connection, whose
// socket closes as soon as it is refused).
func (o *ownerLookup) now(md *adapter.InboundContext) string {
	if o == nil || md.ProcessInfo != nil || o.routerLooks() {
		return ""
	}
	network, src, dst, ok := o.socket(md)
	if !ok {
		return ""
	}
	return o.find(network, src, dst)
}

// socket is what the system knows md's connection by: as sing-box asks
// (route/process_cache.go), the source and the address it connected to.
func (o *ownerLookup) socket(md *adapter.InboundContext) (network string, src, dst netip.AddrPort, ok bool) {
	if !md.Source.Addr.IsValid() || !o.local(md.Source.Addr) {
		return "", src, dst, false
	}
	if md.OriginDestination.IsValid() {
		dst = md.OriginDestination.AddrPort()
	} else if md.Destination.IsIP() {
		dst = md.Destination.AddrPort()
	}
	return md.Network, md.Source.AddrPort(), dst, true
}

func (o *ownerLookup) find(network string, src, dst netip.AddrPort) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	info, err := o.searcher.FindProcessInfo(ctx, network, src, dst)
	if err != nil || info == nil {
		return ""
	}
	return info.ProcessPath
}

// local reports whether a is this computer's: a loopback address or one
// of its interfaces' (read again every addrsTTL).
func (o *ownerLookup) local(a netip.Addr) bool {
	a = a.Unmap()
	if a.IsLoopback() {
		return true
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.addrs == nil || time.Since(o.addrsAt) > o.addrsTTL {
		o.addrs, o.addrsAt = map[netip.Addr]bool{}, time.Now()
		if list, err := net.InterfaceAddrs(); err == nil {
			for _, x := range list {
				if p, err := netip.ParsePrefix(x.String()); err == nil {
					o.addrs[p.Addr().Unmap()] = true
				}
			}
		}
	}
	return o.addrs[a]
}

package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// The core watchdog: a core can stay up while it no longer passes traffic
// (it ran out of file descriptors, a listener stopped accepting), and
// nothing else notices. Every watchdogEvery the daemon greets the core's
// own proxy port as a SOCKS client would; any SOCKS answer counts as
// alive. After watchdogMisses misses in a row it reloads the core, at most
// watchdogRestarts times an hour.
const (
	watchdogEvery    = 30 * time.Second
	watchdogMisses   = 3
	watchdogRestarts = 3
)

// watchdogTimeout is how long a greeting may take (shorter in tests).
var watchdogTimeout = 5 * time.Second

// coreWatch is the watchdog's state; only WatchCore's goroutine uses it.
type coreWatch struct {
	misses   int
	restarts []time.Time // in the last hour
	gaveUp   bool        // told that it stopped restarting
}

// WatchCore runs the core watchdog until ctx ends. Phones open no proxy
// port; their system restarts a VPN that stops.
func (s *Service) WatchCore(ctx context.Context) {
	if s.mobile() {
		return
	}
	tick := time.NewTicker(watchdogEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			s.checkCore(ctx, now)
		}
	}
}

// checkCore greets the running core once and reloads it after
// watchdogMisses misses in a row.
func (s *Service) checkCore(ctx context.Context, now time.Time) {
	w := &s.cw
	if !s.core.Running() {
		w.misses = 0
		return
	}
	s.mu.Lock()
	host, port, err := s.listenHostPort()
	s.mu.Unlock()
	if err != nil {
		return
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if socksAnswers(ctx, addr, watchdogTimeout) {
		w.misses, w.gaveUp = 0, false
		return
	}
	if ctx.Err() != nil {
		return
	}
	w.misses++
	if w.misses < watchdogMisses {
		return
	}
	w.misses = 0
	kept := w.restarts[:0]
	for _, t := range w.restarts {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	w.restarts = kept
	why := fmt.Sprintf("the core did not answer on %s %d times in a row", addr, watchdogMisses)
	if len(w.restarts) >= watchdogRestarts {
		if !w.gaveUp {
			w.gaveUp = true
			s.event("reload", "%s; restarted %d times this hour already, so left as it is", why, len(w.restarts))
		}
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Stopped, or started afresh, while it was being greeted; or it is to
	// stay as it is (a quit or restart under way, named DNS held back).
	if !s.core.Running() || s.heldDownLocked() {
		return
	}
	w.restarts = append(w.restarts, now)
	if err := s.reloadLocked(why, true); err != nil {
		s.event("reload", "%s; restarting it failed: %v", why, err)
	}
}

// socksAnswers reports whether a SOCKS5 server answers a greeting at addr
// within timeout. The greeting offers "no authentication"; a server that
// wants a password still answers (refusing the method), which is enough.
// The core logs the visit as an inbound connection, at info level.
func socksAnswers(ctx context.Context, addr string, timeout time.Duration) bool {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(timeout))
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		return false
	}
	var b [2]byte
	if _, err := io.ReadFull(c, b[:]); err != nil {
		return false
	}
	return b[0] == 5
}

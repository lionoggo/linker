package daemon

import (
	"context"
	"log"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// captureLocked is Status.Capture: what sends this computer's traffic to
// a running Linker. Callers hold s.mu; sp is the OS proxy as read (nil
// where there is none).
func (s *Service) captureLocked(running bool, sp *sysproxy.Status) string {
	if !running || s.mobile() || s.server {
		return ""
	}
	if s.prof.TUN {
		return api.CaptureTUN
	}
	if sp != nil && sp.Enabled {
		if host, port, err := s.listenHostPort(); err == nil && sameProxyServer(sp.Server, host, port) {
			return api.CaptureSystemProxy
		}
	}
	return api.CaptureNone
}

// Re-applying a system proxy that something else keeps turning off would
// be a tug of war: at most this many times per window, then Linker leaves
// it off and Home says nothing sends it traffic.
const (
	proxyReapplyMax    = 3
	proxyReapplyWindow = time.Hour
)

// WatchSystemProxy checks every 15 seconds that the system proxy Linker
// turned on is still on (checkSystemProxy).
func (s *Service) WatchSystemProxy(ctx context.Context) {
	if s.mobile() || s.server {
		return
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.checkSystemProxy(time.Now())
		}
	}
}

// checkSystemProxy: Linker turned the system proxy on and the core runs,
// but the OS no longer points at it. Turned off (by a settings page, a
// network change, another tool): turn it back on, a few times at most.
// Pointing at another program's proxy: that program took over; Linker
// leaves it and stops counting the proxy as its own.
func (s *Service) checkSystemProxy(now time.Time) {
	// proxyMu before s.mu: nothing else changes the OS proxy meanwhile.
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	running := s.core.Running()
	s.mu.Lock()
	host, port, err := s.listenHostPort()
	skip := !running || !s.st.SystemProxy || err != nil || s.heldDownLocked()
	s.mu.Unlock()
	if skip {
		return
	}
	sp, err := s.sys.Get()
	if err != nil {
		return
	}
	if sp.Enabled && sameProxyServer(sp.Server, host, port) {
		s.rememberSystemProxy(sp) // Status need not read it again
		return
	}
	s.forgetSystemProxy()
	leave := func(format string, a ...any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.st.SystemProxy, s.st.SystemProxyServer = false, ""
		s.saveState()
		s.event("network", format, a...)
	}
	if sp.Enabled {
		leave("the system proxy now points at %s, another program's proxy: Linker leaves it", sp.Server)
		return
	}
	kept := s.proxyReapplied[:0]
	for _, t := range s.proxyReapplied {
		if now.Sub(t) < proxyReapplyWindow {
			kept = append(kept, t)
		}
	}
	s.proxyReapplied = kept
	if len(kept) >= proxyReapplyMax {
		leave("the system proxy keeps being turned off outside Linker: left off; turn it on again on Home")
		return
	}
	if err := s.enableSystemProxy(); err != nil {
		log.Printf("linkerd: the system proxy was turned off outside Linker and could not be turned back on: %v", err)
		return
	}
	s.proxyReapplied = append(s.proxyReapplied, now)
	s.event("network", "the system proxy was turned off outside Linker: turned it back on (%s:%d)", host, port)
}

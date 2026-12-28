package daemon

import (
	"context"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// alertEvery is how often WatchAlerts looks.
const alertEvery = 15 * time.Second

// alertWatch is what WatchAlerts saw last time. Guarded by Service.mu.
type alertWatch struct {
	helperSeen bool              // the helper was checked while enhanced mode was on
	helperOK   bool              // and it answered
	staleNoted bool              // the event about an outdated Helper was written
	now        map[string]string // url-test group -> its member
}

// WatchAlerts notices what the core does not report by itself: the Linker
// Helper going away while enhanced mode is on, and an automatic group
// switching away from a line that stopped answering.
func (s *Service) WatchAlerts(ctx context.Context) {
	t := time.NewTicker(alertEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.checkAlerts()
		}
	}
}

func (s *Service) checkAlerts() {
	// Ask the core and Linker Helper before taking s.mu for long: each can
	// be a call to the helper (see Status).
	running := s.core.Running()
	s.mu.Lock()
	tun := s.prof.TUN
	s.mu.Unlock()
	var helper string
	var update bool
	if running && tun {
		helper, update = s.helperStatus()
	}
	groups, groupsErr := s.liveGroups(running)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !running {
		s.alerts = alertWatch{}
		return
	}
	if tun {
		st := helper
		ok := st == "ready" || st == "outdated"
		switch {
		case st == "":
			// not available in this build
		case s.alerts.helperSeen && s.alerts.helperOK && !ok:
			s.eventCode("start", sum(api.EvHelperLost, "the Linker Helper stopped answering; enhanced mode is not working"))
		case s.alerts.helperSeen && !s.alerts.helperOK && ok:
			s.event("start", "the Linker Helper answers again")
		}
		s.alerts.helperSeen, s.alerts.helperOK = st != "", ok
		if helperStale(true, true, update) && !s.alerts.staleNoted {
			s.alerts.staleNoted = true
			s.event("start", "the Linker Helper's code differs from this Linker's (another Helper revision): this version's changes to it are not active until it is updated (the app's Update button, or `linker helper update`); Linker connects again by itself afterwards")
		}
	} else {
		s.alerts.helperSeen = false
	}
	if groupsErr != nil {
		return
	}
	now := map[string]string{}
	for _, g := range groups {
		if g.Type != "url-test" || g.Selected == "" {
			continue
		}
		now[g.Name] = g.Selected
		if failover(g.Name, s.alerts.now[g.Name], g.Selected, s.lineFailed) {
			s.eventCode("select", sum(api.EvGroupFailover, "%s: %s stopped answering; now on %s", "group", g.Name, "from", s.alerts.now[g.Name], "to", g.Selected))
		}
	}
	s.alerts.now = now
}

// failover says whether an automatic group's switch from prev to cur is a
// failover: it switched, and prev did not answer its last test. A switch to
// a faster line is not.
func failover(group, prev, cur string, failed func(string) bool) bool {
	return prev != "" && cur != prev && failed(prev)
}

// lineFailed says whether a line's last test failed: the core's own
// url-test result when it keeps one, else Linker's latest measurement.
// Callers hold s.mu.
func (s *Service) lineFailed(name string) bool {
	if h, ok := s.core.(core.URLTestHistory); ok {
		if alive, known := h.URLTestAlive(name); known {
			return !alive
		}
	}
	d, ok := s.delays.fresh(time.Now())[name]
	return ok && d.Error != ""
}

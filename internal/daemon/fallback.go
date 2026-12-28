package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// WatchFallback logs when a fallback or smart group moves to another
// member: the switch happens inside the core (which may run in the Linker
// Helper), so the daemon looks every few seconds.
func (s *Service) WatchFallback(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.checkFallback()
		}
	}
}

func (s *Service) checkFallback() {
	// No s.mu: asking the core can be a call to Linker Helper (see Status).
	groups, _ := s.liveGroups(s.core.Running())
	s.noteFallback(groups)
}

// noteFallback compares the fallback groups' current members with the
// last look and logs each switch with its reason.
func (s *Service) noteFallback(groups []core.GroupState) {
	s.fallbackMu.Lock()
	defer s.fallbackMu.Unlock()
	now := map[string]string{}
	seen := map[string]time.Time{}
	for _, g := range groups {
		if g.Type == "smart" && g.LastSwitch != nil {
			seen[g.Name] = g.LastSwitch.At
			// A first pick (no member before) is not a switch to announce.
			if prev, ok := s.smartSeen[g.Name]; ok && !prev.Equal(g.LastSwitch.At) && g.LastSwitch.From != "" {
				s.noteSmart(g.Name, *g.LastSwitch)
			}
		}
		if g.Type != "fallback" || g.Selected == "" {
			continue
		}
		now[g.Name] = g.Selected
		prev := s.fallbackNow[g.Name]
		if prev == "" || prev == g.Selected {
			continue
		}
		if why := g.Unhealthy[prev]; why != "" {
			// A failover: the same structured event as a url-test group's, so
			// it reaches notifications (LNK-48) under "failover".
			s.eventCode("select", sum(api.EvGroupFailover, "%s: %s stopped answering; now on %s", "group", g.Name, "from", prev, "to", g.Selected))
			continue
		}
		if indexOf(g.Members, g.Selected) < indexOf(g.Members, prev) {
			s.event("select", "%s: %s → %s (fallback: %s is back)", g.Name, prev, g.Selected, g.Selected)
			continue
		}
		s.event("select", "%s: %s → %s (fallback)", g.Name, prev, g.Selected)
	}
	s.fallbackNow = now
	for _, g := range groups {
		if _, ok := seen[g.Name]; !ok && g.Type == "smart" {
			seen[g.Name] = time.Time{} // no switch yet: the first one is news
		}
	}
	s.smartSeen = seen
}

// noteSmart logs a smart group's switch with its reason (member names and
// numbers only): leaving a member that is down is a failover, like an
// automatic group's; moving to a better one is group.smart.
func (s *Service) noteSmart(group string, sw core.GroupSwitch) {
	text := fmt.Sprintf("%s: %s → %s (smart: %s)", group, sw.From, sw.To, sw.Reason)
	if sw.Failover {
		s.eventCode("select", note(api.EvGroupFailover, text, "group", group, "from", sw.From, "to", sw.To))
		return
	}
	s.eventCode("select", note(api.EvGroupSmart, text, "group", group, "from", sw.From, "to", sw.To, "reason", sw.Reason))
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return len(list)
}

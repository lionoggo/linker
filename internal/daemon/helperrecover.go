package daemon

import (
	"context"
	"log"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// The Linker Helper (enhanced mode) can restart without Linker asking:
// on macOS launchd starts it again after it exits, which has happened
// right after the computer woke from sleep. The new Helper runs no core,
// so the tunnel stays down until someone turns Linker on again. WatchHelper
// notices and starts the core again, the way turning it on does.

// helperRecoverEvery is how often WatchHelper looks; helperRecoverTries
// is how many failed starts in a row it makes before giving up, waiting
// helperRecoverBackoff (doubling) between them.
var (
	helperRecoverEvery   = 5 * time.Second
	helperRecoverBackoff = 5 * time.Second
)

const helperRecoverTries = 5

// helperRecovery is what WatchHelper knows. Guarded by Service.mu.
type helperRecovery struct {
	seenUp bool      // the core ran in the Helper since Linker was turned on
	since  time.Time // when the loss was noticed (zero: nothing lost)
	tries  int       // failed starts since
	next   time.Time // no start before this
	gaveUp bool
	err    string // the last failed start
}

// status is what Status says of it: nil unless Linker is reconnecting or
// gave up, and nil once the core runs again.
func (r helperRecovery) status(running bool) *api.HelperRecovery {
	if r.since.IsZero() || running {
		return nil
	}
	st := &api.HelperRecovery{State: "reconnecting", Since: r.since, Tries: r.tries, Error: r.err}
	if r.gaveUp {
		st.State = "failed"
	}
	return st
}

// WatchHelper starts the core again when the Linker Helper restarted
// unexpectedly while Linker was on with its core in the Helper: every
// helperRecoverEvery, and at once after the computer wakes (the wall
// clock jumped while the monotonic clock, which stops in sleep, did not).
func (s *Service) WatchHelper(ctx context.Context) {
	if s.mobile() {
		return
	}
	if _, ok := s.core.(switcher); !ok {
		return
	}
	t := time.NewTicker(helperRecoverEvery)
	defer t.Stop()
	wall := time.Now().Round(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		woke := now.Round(0).Sub(wall) > 3*helperRecoverEvery
		wall = now.Round(0)
		s.checkHelper(ctx, woke, now)
	}
}

// heldDownLocked: the core is not to be started or reloaded by a watcher,
// although Linker is on. The app quits or restarts and has put the network
// back already (lifecycle.go), or the core was stopped on purpose because a
// configuration with named DNS could not be loaded (failDNSReload): its
// queries must not leave another way, so only a start, a changed profile or
// a stop ends that. A recovery under way when a try fails that way goes on:
// the loss came first (hrec.since). Callers hold s.mu.
func (s *Service) heldDownLocked() bool {
	return s.quitNet != quitNetLive || s.restartInProgress() || (s.dnsReloadSuspended && s.hrec.since.IsZero())
}

// helperCoreWanted: Linker is on and its core belongs in the Linker Helper.
// Callers hold s.mu.
func (s *Service) helperCoreWanted(sw switcher) bool {
	return s.st.Running && !s.handing && !s.st.HelperCore && sw.Remoted() && !s.heldDownLocked()
}

// checkHelper takes one look. It starts the core again only when Linker
// is on (the person started it and has not stopped it), the core is the
// Helper's, it ran there since Linker was turned on, it does not run now,
// and the Helper answers (while it is away, it waits). A failed start is
// tried again after a growing pause, helperRecoverTries times; then it
// gives up and says why (the notification helper.recover_failed), until
// the core runs again, Linker is started or stopped, or the computer
// wakes. Everything is checked again under s.mu right before starting, so
// a Stop, a Start or a mode switch made meanwhile wins.
func (s *Service) checkHelper(ctx context.Context, woke bool, now time.Time) {
	sw, ok := s.core.(switcher)
	if !ok {
		return
	}
	s.mu.Lock()
	want := s.helperCoreWanted(sw)
	if !want {
		s.hrec = helperRecovery{}
	}
	seen := s.hrec.seenUp
	s.mu.Unlock()
	if !want {
		return
	}
	// Ask the Helper without holding s.mu (see Status).
	running := s.core.Running()
	ready := running
	if !running && seen {
		hctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		ready = sw.HelperReady(hctx)
		cancel()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.helperCoreWanted(sw) {
		s.hrec = helperRecovery{} // stopped, or held down on purpose, meanwhile
		return
	}
	r := &s.hrec
	if running {
		if !r.since.IsZero() && !r.gaveUp {
			// Back without us (another start won): nothing more to do.
			s.event("start", "the Linker Helper's core runs again")
		}
		s.hrec = helperRecovery{seenUp: true}
		return
	}
	if !r.seenUp {
		return // never ran there since Linker was turned on: that start said why
	}
	if r.since.IsZero() {
		r.since = now
		s.event("start", "Linker Helper restarted unexpectedly (its core is not running); reconnecting")
		log.Printf("linkerd: Linker Helper restarted unexpectedly; reconnecting")
	}
	if woke {
		r.next = time.Time{} // a fresh chance: no pause
		if r.gaveUp {
			r.tries, r.gaveUp = 0, false
			s.event("start", "the computer woke: trying to reconnect to the Linker Helper again")
		}
	}
	if r.gaveUp || !ready || now.Before(r.next) {
		return
	}
	// Asked again under the lock that Start, Stop and mode switches hold:
	// whatever they did meanwhile stands.
	if s.core.Running() {
		return
	}
	kept := s.hrec
	if _, err := s.startLocked(api.StartRequest{}, false); err != nil {
		s.hrec = kept // startCore forgot seenUp: this is still a recovery
		r = &s.hrec
		r.tries++
		r.err = err.Error()
		if r.tries >= helperRecoverTries {
			r.gaveUp = true
			log.Printf("linkerd: Linker Helper: could not reconnect after %d tries: %v", r.tries, err)
			s.eventCode("start", sum(api.EvHelperGaveUp, "Linker Helper restarted unexpectedly and Linker could not reconnect (%s)", "error", err.Error()))
			return
		}
		r.next = now.Add(helperRecoverBackoff << (r.tries - 1))
		s.event("start", "could not reconnect to the Linker Helper (try %d of %d: %v); trying again in %s", r.tries, helperRecoverTries, err, helperRecoverBackoff<<(r.tries-1))
		return
	}
	// startLocked reset s.hrec (seenUp) and logged the start.
	log.Printf("linkerd: Linker Helper: reconnected")
	s.eventCode("start", sum(api.EvHelperRecovered, "Linker Helper restarted unexpectedly; reconnected"))
}

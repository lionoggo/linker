package daemon

import (
	"slices"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// lifecyclePhase is where the app is between running normally and quitting
// or restarting. It is guarded by lifecycleMu and changed only through
// enterLifecycle and setLifecycle, so states that cannot coexist (quitting
// while a restart is cancelled, ...) cannot be represented.
type lifecyclePhase uint8

const (
	lifeRunning    lifecyclePhase = iota // normal operation
	lifeQuitting                         // PrepareQuit is recovering the network
	lifeQuitReady                        // PrepareQuit succeeded; the app terminates
	lifeRestarting                       // a restart is prepared, or its successor launches
	// lifeRestartingUnprepared: the daemon did not answer, so the restart
	// goes ahead without handoff or network recovery (the successor
	// recovers); cancelling it touches nothing the stuck daemon holds.
	lifeRestartingUnprepared
	lifeCancelling // CancelRestart is restoring the previous core
)

// quitNetStage is how far network recovery for a quit or restart got. It is
// guarded by mu: it belongs with the state it describes.
type quitNetStage uint8

const (
	quitNetLive      quitNetStage = iota // nothing recovered; the network is Linker's
	quitNetRecovered                     // core stopped and proxy restored; saving the quit state may need a retry
	quitNetPrepared                      // recovered and saved: core and proxy changes are refused
)

func lifecycleBusy() error {
	return errorf(api.CodeUnavailable, "wait for the current quit or restart to finish", "Linker lifecycle operation is in progress")
}

// enterLifecycle moves to phase to when the current phase is one of from,
// and returns the phase it left.
func (s *Service) enterLifecycle(to lifecyclePhase, from ...lifecyclePhase) (lifecyclePhase, error) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	prev := s.life
	if !slices.Contains(from, prev) {
		return prev, lifecycleBusy()
	}
	s.life = to
	return prev, nil
}

func (s *Service) setLifecycle(p lifecyclePhase) {
	s.lifecycleMu.Lock()
	s.life = p
	s.lifecycleMu.Unlock()
}

// restartInProgress: a restart is being prepared, launched or cancelled;
// core and proxy changes wait for it.
func (s *Service) restartInProgress() bool {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	switch s.life {
	case lifeRestarting, lifeRestartingUnprepared, lifeCancelling:
		return true
	}
	return false
}

// responsive reports whether the proxy and profile locks (the ones restart
// preparation takes) can both be taken within d: false means something
// holds one (a stuck core call, a hung networksetup).
func (s *Service) responsive(d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		if s.proxyMu.TryLock() {
			ok := s.mu.TryLock()
			if ok {
				s.mu.Unlock()
			}
			s.proxyMu.Unlock()
			if ok {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Package clashlink decides whether Linker handles clash:// links
// (providers' one-click import buttons) and keeps the system's previous
// handler to put back. The system side (registry, xdg-mime, Launch
// Services) is a System; this package holds the rules:
//
//   - Nothing is claimed until the person turns it on.
//   - What was registered before is saved before Linker takes over, so a
//     takeover the system confirms later (macOS may ask) can still be
//     undone.
//   - On or off is what the system says now, not a saved flag: when
//     another app takes clash:// back, Linker reports off and forgets what
//     it saved.
//   - Turning it off puts the previous handler back only while Linker is
//     still the handler, so a newer choice is never overwritten; when that
//     fails (the app was uninstalled), Linker stays registered but treats
//     the links as off, and the switch does not get stuck.
package clashlink

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
)

// System is the operating system's clash:// registration.
type System interface {
	// Supported says whether this system and build can change it.
	Supported() bool
	// ID is how the system names Linker as the handler.
	ID() string
	// Current is the handler now ("" none).
	Current() (string, error)
	// Snapshot is everything needed to put the current registration back.
	Snapshot() (string, error)
	// TakeOver makes Linker the handler. The system may confirm it later.
	TakeOver() error
	// Restore puts a Snapshot back.
	Restore(snapshot string) error
}

// State is kept in the app's data folder.
type State struct {
	// Have: Previous holds the registration from before a takeover
	// (possibly empty: nothing was registered).
	Have     bool   `json:"have,omitempty"`
	Previous string `json:"previous,omitempty"`
	// Taken: the system confirmed Linker as the handler after the takeover.
	Taken bool `json:"taken,omitempty"`
	// Ours is the ID Linker registered with (it changes when the app moves).
	Ours string `json:"ours,omitempty"`
	// Cancelled: turned off while the system had not confirmed the
	// takeover yet. A confirmation that still arrives is undone, so the
	// switch never turns itself on.
	Cancelled bool `json:"cancelled,omitempty"`
}

// Manager is the switch.
type Manager struct {
	path string
	sys  System
	// Log reports what was not fatal (a restore that failed).
	Log func(format string, a ...any)

	mu sync.Mutex
	st State
}

// Open loads the state at path and checks it against the system.
func Open(path string, sys System) *Manager {
	m := &Manager{path: path, sys: sys}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &m.st)
	}
	if m.Supported() {
		m.mu.Lock()
		m.reconcile()
		m.mu.Unlock()
	}
	return m
}

// Supported says whether the switch can be offered.
func (m *Manager) Supported() bool { return m != nil && m.sys != nil && m.sys.Supported() }

// On says whether Linker takes clash:// links now.
func (m *Manager) On() bool {
	if !m.Supported() {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reconcile()
}

// reconcile brings the state in line with the system and says whether
// Linker handles the links. Callers hold mu.
func (m *Manager) reconcile() bool {
	cur, err := m.sys.Current()
	if err != nil {
		return m.st.Taken
	}
	mine := cur == m.sys.ID()
	switch {
	case m.st.Cancelled && mine:
		// Confirmed after it was turned off: put the previous back.
		m.restore()
		m.st = State{}
		m.save()
		return false
	case m.st.Cancelled:
		return false
	case m.st.Have && !m.st.Taken && mine:
		// The system confirmed the takeover after the fact.
		m.st.Taken = true
		m.save()
	case m.st.Taken && !mine && m.st.Ours != "" && cur == m.st.Ours:
		// Still Linker's registration, from where the app was before it
		// moved: register it again here.
		if m.sys.TakeOver() == nil {
			m.st.Ours = m.sys.ID()
			m.save()
			return true
		}
		return true
	case m.st.Taken && !mine:
		// Another app took the links: forget what was saved.
		m.st = State{}
		m.save()
	}
	return m.st.Taken && mine
}

// Set turns the takeover on or off.
func (m *Manager) Set(on bool) error {
	if !m.Supported() {
		return errors.New("this system or build cannot open clash:// links")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reconcile() == on {
		if !on && m.st.Have && !m.st.Taken && !m.st.Cancelled {
			// Off while a takeover waits for the system: drop it.
			m.st.Cancelled = true
			return m.save()
		}
		return nil
	}
	if on {
		return m.takeOver()
	}
	return m.giveBack()
}

func (m *Manager) takeOver() error {
	snap, err := m.sys.Snapshot()
	if err != nil {
		return err
	}
	// Saved first: if the system confirms later, or the app stops, what to
	// put back is known.
	m.st = State{Have: true, Previous: snap, Ours: m.sys.ID()}
	if err := m.save(); err != nil {
		m.st = State{}
		return err
	}
	if err := m.sys.TakeOver(); err != nil {
		// Refused: nothing changed, so nothing to put back later.
		m.st = State{}
		if serr := m.save(); serr != nil && m.Log != nil {
			m.Log("clash:// links: could not clear the saved state: %v", serr)
		}
		return err
	}
	if cur, err := m.sys.Current(); err == nil && cur == m.sys.ID() {
		m.st.Taken = true
		return m.save()
	}
	// Kept: the system may still confirm it (macOS can ask first).
	return errors.New("the system has not made Linker the clash:// handler yet")
}

func (m *Manager) giveBack() error {
	cur, err := m.sys.Current()
	if err != nil {
		// Linker may well still be registered: keep what to put back.
		return err
	}
	if cur == m.sys.ID() && m.st.Have {
		m.restore()
	}
	m.st = State{}
	return m.save()
}

// restore puts Previous back, best effort.
func (m *Manager) restore() {
	if err := m.sys.Restore(m.st.Previous); err != nil && m.Log != nil {
		m.Log("clash:// links: could not put the previous handler back (%v); Linker stays registered but ignores them", err)
	}
}

func (m *Manager) save() error {
	if m.st == (State{}) {
		if err := os.Remove(m.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(m.st)
	return os.WriteFile(m.path, b, 0o600)
}

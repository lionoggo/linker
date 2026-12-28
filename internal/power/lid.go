package power

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// SleepSetting is the narrow system-wide sleep switch, not an arbitrary
// pmset argument or path supplied by a client.
type SleepSetting interface {
	Read() (bool, error)
	Write(bool) error
}

// LidManager journals before writing and restores only the value it owns.
// Its directory belongs to the privileged Helper, never the user's profile.
type LidManager struct {
	mu      sync.Mutex
	dir     string
	sys     SleepSetting
	lease   *LidLease
	next    uint64
	status  atomic.Pointer[LidState]
	warning string
}

type LidState struct {
	Held   bool   `json:"held"`
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
}
type LidLease struct {
	manager *LidManager
	state   LidState
	id      uint64
	done    chan struct{}
}

func (l *LidLease) State() LidState       { return l.state }
func (l *LidLease) Done() <-chan struct{} { return l.done }
func (l *LidLease) Close() error          { return l.manager.release(l) }

func NewLidManager(dir string, sys SleepSetting) *LidManager { return &LidManager{dir: dir, sys: sys} }

const lidJournal = "sleep-backup.json"

type lidRecord struct {
	Version int  `json:"version"`
	Before  bool `json:"before"`
}

func (m *LidManager) Acquire() (*LidLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lease != nil {
		return nil, errors.New("gateway sleep lease is already held")
	}
	if err := m.restore(); err != nil {
		return nil, err
	}
	on, err := m.sys.Read()
	if err != nil {
		return nil, err
	}
	// A fresh identity on every connection also prevents stale cleanup
	// crossing a Helper restart (a per-process counter would repeat).
	var idBytes [8]byte
	for {
		if _, err := rand.Read(idBytes[:]); err != nil {
			return nil, err
		}
		m.next = binary.BigEndian.Uint64(idBytes[:])
		if m.next != 0 {
			break
		}
	}
	l := &LidLease{manager: m, done: make(chan struct{}), id: m.next}
	if on {
		l.state.Reason = "already_disabled" // Never take ownership of another program's setting.
	} else {
		if err = m.save(lidRecord{Version: 1, Before: on}); err != nil {
			return nil, err
		}
		if err = m.sys.Write(true); err != nil {
			return nil, errors.Join(err, m.restore())
		}
		if now, err := m.sys.Read(); err != nil || !now {
			return nil, errors.Join(errors.New("system did not confirm sleep was disabled"), err, m.restore())
		}
		l.state.Held = true
	}
	m.lease = l
	l.state.Detail = m.warning
	m.publish(l.state, nil)
	return l, nil
}

func (m *LidManager) release(l *LidLease) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lease != l {
		return nil
	} // A stale connection must not release a newer lease.
	err := m.restore()
	m.publish(LidState{}, err)
	m.lease = nil
	close(l.done)
	return err
}

// Restore ends the current lease and retries a journal left by a crashed
// Helper. A failed restore keeps the record for the next start/uninstall.
func (m *LidManager) Restore() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.restore()
	m.publish(LidState{}, err)
	if m.lease != nil {
		close(m.lease.done)
		m.lease = nil
	}
	return err
}

func (m *LidManager) restore() error {
	p := filepath.Join(m.dir, lidJournal)
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return m.quarantine(p, err)
	}
	var r lidRecord
	if json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Before {
		return m.quarantine(p, errors.New("unreadable sleep recovery record"))
	}
	on, err := m.sys.Read()
	if err != nil {
		return err
	}
	if on {
		if err = m.sys.Write(r.Before); err != nil {
			return fmt.Errorf("restoring sleep: %w", err)
		}
	}
	if now, err := m.sys.Read(); err != nil {
		return err
	} else if now {
		return errors.New("system did not confirm sleep recovery; retaining record")
	}
	if err := os.Remove(p); err != nil {
		return err
	}
	return syncDirectory(m.dir) // An external change back to off is preserved.
}

func (m *LidManager) save(r lidRecord) error {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(m.dir, ".sleep-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		err = json.NewEncoder(f).Encode(r)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(m.dir, lidJournal)); err != nil {
		return err
	}
	// Persist the directory entry before changing the system-wide switch.
	return syncDirectory(m.dir)
}

// ID distinguishes successive live connections without accepting any system
// setting name or command from the caller.
func (l *LidLease) ID() uint64 { return l.id }
func (m *LidManager) ReleaseID(id uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lease != nil && m.lease.id != id {
		return nil
	}
	err := m.restore()
	m.publish(LidState{}, err)
	if m.lease != nil {
		close(m.lease.done)
		m.lease = nil
	}
	return err
}

// State is a nonblocking snapshot: /info stays responsive while pmset runs.
func (m *LidManager) State() LidState {
	if p := m.status.Load(); p != nil {
		return *p
	}
	return LidState{}
}
func (m *LidManager) publish(st LidState, err error) {
	if err != nil {
		st = LidState{Held: true, Reason: "restore_failed", Detail: err.Error()}
	} else if m.warning != "" {
		st.Detail = m.warning
		if !st.Held {
			st.Reason = "recovery_unknown"
		}
	}
	m.status.Store(&st)
}
func (m *LidManager) quarantine(p string, cause error) error {
	bad := p + ".bad-" + time.Now().UTC().Format("20060102T150405.000000000")
	if err := os.Rename(p, bad); err != nil {
		return errors.Join(cause, err)
	}
	m.warning = "An unreadable sleep record was set aside as .bad. The system setting was left unchanged. Check pmset -g: if SleepDisabled is 1, verify whether another program owns it before restoring normal sleep."
	m.publish(LidState{}, nil)
	return syncDirectory(m.dir)
}

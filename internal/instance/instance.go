// Package instance keeps one Linker per data folder (home): the desktop app
// and `linker daemon run` hold a lock in the home for as long as their
// process lives. The OS frees it when the process ends, however it ends,
// so a Linker that crashed or was killed never blocks the next one, and a
// Linker that is still quitting (or hung while quitting) still holds it:
// a new Linker cannot start beside it and fail on its ports.
//
// The lock is a file locked with flock (macOS, Linux) or LockFileEx
// (Windows, which also takes a named mutex). Next to it, holder.json says
// which process holds it: its id, executable and start time.
package instance

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Holder is the process that holds a home's lock.
type Holder struct {
	PID   int       `json:"pid"`
	Exe   string    `json:"exe"`
	Start time.Time `json:"start"`
}

// ErrHeld: another process holds the lock.
var ErrHeld = errors.New("another Linker is running for this folder")

// Lock is a held lock. It lives as long as the process; Release is for
// tests and for a process that hands its home over on purpose.
type Lock struct {
	home string
	plat platformLock
}

func lockPath(home string) string   { return filepath.Join(home, "instance.lock") }
func holderPath(home string) string { return filepath.Join(home, "instance.json") }

// Acquire takes the lock for home. When another process holds it, it
// returns ErrHeld and what holder.json says about that process (the zero
// Holder when it says nothing).
func Acquire(home string) (*Lock, Holder, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, Holder{}, err
	}
	p, err := lockPlatform(home)
	if errors.Is(err, ErrHeld) {
		h, _ := ReadHolder(home)
		return nil, h, ErrHeld
	}
	if err != nil {
		return nil, Holder{}, err
	}
	exe, _ := os.Executable()
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	b, _ := json.Marshal(Holder{PID: os.Getpid(), Exe: exe, Start: time.Now().UTC()})
	if err := os.WriteFile(holderPath(home), b, 0o600); err != nil {
		p.release()
		return nil, Holder{}, err
	}
	return &Lock{home: home, plat: p}, Holder{}, nil
}

// Release gives the lock up.
func (l *Lock) Release() {
	if l == nil || l.plat == nil {
		return
	}
	_ = os.Remove(holderPath(l.home))
	l.plat.release()
	l.plat = nil
}

// ReadHolder reads holder.json.
func ReadHolder(home string) (Holder, error) {
	var h Holder
	b, err := os.ReadFile(holderPath(home))
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal(b, &h)
}

// Verdict is what to do about a lock someone else holds.
type Verdict int

const (
	// Forward: the holder answers; hand it this launch (show its window)
	// and exit.
	Forward Verdict = iota
	// Hung: the holder is a Linker of ours that is alive but does not
	// answer; it may be ended (after asking) and then replaced.
	Hung
	// Gone: the holder has ended; try the lock again.
	Gone
	// Foreign: the recorded process is alive but is not this Linker (its
	// id was reused, or another build holds the folder): never ended
	// here; say so instead.
	Foreign
)

func (v Verdict) String() string {
	return [...]string{"forward", "hung", "gone", "foreign"}[v]
}

// Probe is how Decide learns about the holder (tests replace each).
type Probe struct {
	Answers func() bool                  // its API answers (a few seconds at most)
	Alive   func(pid int) bool           // the process runs
	Exe     func(pid int) (string, bool) // its executable, when the OS tells
	Self    string                       // this process's executable
}

// Decide says what to do about holder h.
func Decide(h Holder, p Probe) Verdict {
	if p.Answers != nil && p.Answers() {
		return Forward
	}
	if h.PID <= 0 || !p.Alive(h.PID) {
		return Gone
	}
	exe, ok := p.Exe(h.PID)
	if !ok || !sameExe(exe, p.Self) || (h.Exe != "" && !sameExe(h.Exe, exe)) {
		return Foreign
	}
	return Hung
}

// sameExe compares two executable paths (case-insensitively on Windows
// and macOS, whose file systems usually are).
func sameExe(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b || (caseInsensitiveFS && strings.EqualFold(a, b))
}

// WaitFree waits up to d for the lock to be free and takes it.
func WaitFree(home string, d time.Duration) (*Lock, error) {
	deadline := time.Now().Add(d)
	for {
		l, _, err := Acquire(home)
		if err == nil || !errors.Is(err, ErrHeld) || time.Now().After(deadline) {
			return l, err
		}
		time.Sleep(150 * time.Millisecond)
	}
}

// End ends process pid, a Linker that does not answer: politely first
// (SIGTERM; on Windows there is no such thing), then for good after
// grace. Callers check with Decide (Hung) first.
func End(pid int, grace time.Duration) error {
	if err := terminate(pid); err != nil {
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !Alive(pid) {
		return nil
	}
	return kill(pid)
}

package daemon

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
)

// Scheduled backups: a copy of the configuration (the recovery point
// format, with secrets, owner-only like the recovery points) saved every
// interval into backups/auto, the newest Keep kept apart from the
// recovery points made before changes. The schedule is this computer's
// (state.json), not part of the profile or of a backup.

// autoBackupState is the schedule and what it last did, in state.json.
type autoBackupState struct {
	Enabled         bool      `json:"enabled,omitempty"`
	Interval        string    `json:"interval,omitempty"`
	Keep            int       `json:"keep,omitempty"`
	OnlyWhenChanged *bool     `json:"only_when_changed,omitempty"`
	LastRun         time.Time `json:"last_run,omitzero"`
	LastCheck       time.Time `json:"last_check,omitzero"`
	LastBase        string    `json:"last_base,omitempty"` // backupBaseLocked at the last backup
	LastError       string    `json:"last_error,omitempty"`
	Failures        int       `json:"failures,omitempty"`
	Notified        bool      `json:"notified,omitempty"` // the failures were told once
}

// Scheduling. Every time here is wall-clock time (s.now().Round(0)):
// Go's monotonic reading stops while the computer sleeps, and a laptop
// asleep half the day would back up "every 24 hours" every two days.
const (
	// autoBackupStartDelay is how long after start an overdue backup waits,
	// out of the way of everything a start does.
	autoBackupStartDelay = 2 * time.Minute
	// autoBackupTick is how often the schedule is looked at: after sleep
	// a due backup runs within a tick.
	autoBackupTick = time.Minute
	// autoBackupRetry is how soon a failed scheduled backup is tried
	// again (or the interval, when shorter).
	autoBackupRetry = time.Hour
	// autoBackupNotifyAfter is how many scheduled failures in a row are
	// told (once): about two hours after the first.
	autoBackupNotifyAfter = 3
)

func autoBackupInterval(v string) (time.Duration, bool) {
	switch v {
	case "6h":
		return 6 * time.Hour, true
	case "12h":
		return 12 * time.Hour, true
	case "24h":
		return 24 * time.Hour, true
	case "7d":
		return 7 * 24 * time.Hour, true
	}
	return 0, false
}

// autoBackupSettings fills in the defaults.
func (a autoBackupState) settings() (interval string, every time.Duration, keep int, onlyChanged bool) {
	interval = a.Interval
	every, ok := autoBackupInterval(interval)
	if !ok {
		interval = api.AutoBackupDefaultInterval
		every, _ = autoBackupInterval(interval)
	}
	keep = a.Keep
	if keep < 1 || keep > api.AutoBackupMaxKeep {
		keep = api.AutoBackupDefaultKeep
	}
	onlyChanged = a.OnlyWhenChanged == nil || *a.OnlyWhenChanged
	return
}

// wallNow is the service's clock without Go's monotonic reading.
func (s *Service) wallNow() time.Time { return s.now().Round(0) }

// nextAutoBackup is when the schedule is next due: an interval after the
// last scheduled check, or autoBackupRetry after a failed one, and not
// before the start delay is over. Zero: due now.
func (s *Service) nextAutoBackupLocked(a autoBackupState) time.Time {
	if a.LastCheck.IsZero() {
		return s.autoBackupFrom
	}
	_, every, _, _ := a.settings()
	if a.Failures > 0 {
		every = min(every, autoBackupRetry)
	}
	next := a.LastCheck.Round(0).Add(every)
	if next.Before(s.autoBackupFrom) {
		next = s.autoBackupFrom
	}
	return next
}

func (s *Service) autoBackupStore(keep int) backup.Store {
	return backup.Store{Dir: filepath.Join(s.home, "backups", "auto"), Keep: keep, Kind: "auto"}
}

// autoBackupSupported: not on the phones, which have no Backups page and
// whose daemon does not run between VPN sessions.
func (s *Service) autoBackupSupported() bool { return !s.mobile() && s.home != "" }

// AutoBackup answers GET /v1/backups/schedule.
func (s *Service) AutoBackup() api.AutoBackup {
	count := s.autoBackupCount() // reads the files: outside s.mu
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.autoBackupViewLocked(s.st.AutoBackup, count)
}

// autoBackupCount is how many readable scheduled backups there are.
func (s *Service) autoBackupCount() int {
	if !s.autoBackupSupported() {
		return 0
	}
	return s.autoBackupStore(0).Count()
}

func (s *Service) autoBackupViewLocked(a autoBackupState, count int) api.AutoBackup {
	if !s.autoBackupSupported() {
		return api.AutoBackup{}
	}
	interval, _, keep, only := a.settings()
	out := api.AutoBackup{Supported: true, Enabled: a.Enabled, Interval: interval, Keep: keep, OnlyWhenChanged: only,
		LastError: a.LastError, Failures: a.Failures}
	if !a.LastRun.IsZero() {
		t := a.LastRun
		out.LastRun = &t
	}
	if !a.LastCheck.IsZero() {
		t := a.LastCheck
		out.LastCheck = &t
	}
	if a.Enabled {
		next := s.nextAutoBackupLocked(a)
		if now := s.wallNow(); next.Before(now) {
			next = now
		}
		out.NextRun = &next
	}
	out.Backups = count
	return out
}

// SetAutoBackup answers PATCH /v1/backups/schedule.
func (s *Service) SetAutoBackup(p api.AutoBackupPatch) (api.AutoBackup, error) {
	if !s.autoBackupSupported() {
		return api.AutoBackup{}, errorf(api.CodeUnsupported, "", "scheduled backups are not made here")
	}
	if p.Interval != nil {
		if _, ok := autoBackupInterval(*p.Interval); !ok {
			return api.AutoBackup{}, errorf(api.CodeBadRequest, "interval is "+strings.Join(api.AutoBackupIntervals, ", "), "interval %q", *p.Interval)
		}
	}
	if p.Keep != nil && (*p.Keep < 1 || *p.Keep > api.AutoBackupMaxKeep) {
		return api.AutoBackup{}, errorf(api.CodeBadRequest, "keep 1 to 100 backups", "keep %d", *p.Keep)
	}
	if p.Keep != nil && !p.DryRun {
		// Pruning after a lower keep count waits for a backup in progress
		// (whose own prune could otherwise race it).
		s.autoBackupRun.Lock()
		defer s.autoBackupRun.Unlock()
	}
	count := s.autoBackupCount()
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.st.AutoBackup
	if p.Enabled != nil {
		a.Enabled = *p.Enabled
	}
	if p.Interval != nil {
		a.Interval = *p.Interval
	}
	if p.Keep != nil {
		a.Keep = *p.Keep
	}
	if p.OnlyWhenChanged != nil {
		v := *p.OnlyWhenChanged
		a.OnlyWhenChanged = &v
	}
	if p.DryRun {
		return s.autoBackupViewLocked(a, count), nil
	}
	lowered := p.Keep != nil && *p.Keep < s.autoBackupKeepLocked()
	s.st.AutoBackup = a
	s.saveState()
	if lowered {
		_, _, keep, _ := a.settings()
		if err := s.autoBackupStore(keep).Prune(); err != nil {
			return s.autoBackupViewLocked(a, count), errorf(api.CodeInternal, "check the backups folder", "%v", err)
		}
		count = min(count, keep)
	}
	return s.autoBackupViewLocked(a, count), nil
}

func (s *Service) autoBackupKeepLocked() int {
	_, _, keep, _ := s.st.AutoBackup.settings()
	return keep
}

// RunAutoBackup answers POST /v1/backups/run: a scheduled backup now,
// changed or not. It leaves the schedule alone: the next scheduled one
// is still due when it was, and a failure here is the caller's to see,
// not counted towards the failure notice.
func (s *Service) RunAutoBackup(req api.AutoBackupRun) (api.AutoBackupResult, error) {
	if !s.autoBackupSupported() {
		return api.AutoBackupResult{}, errorf(api.CodeUnsupported, "", "scheduled backups are not made here")
	}
	if req.DryRun {
		return api.AutoBackupResult{DryRun: true}, nil
	}
	info, err := s.autoBackup(true)
	if err != nil {
		return api.AutoBackupResult{}, err
	}
	out := api.AutoBackupResult{Saved: info != nil, Backup: info}
	up, err := s.webdavAfterBackup(context.Background(), true)
	if err != nil {
		out.UploadError = err.Error()
	}
	out.Upload = up
	return out, nil
}

// autoBackup saves a scheduled backup. Scheduled (manual false), it skips
// when the configuration is as at the last one, records the check, and
// tells failures once when they keep coming. Runs are one at a time; the
// file is written outside s.mu.
func (s *Service) autoBackup(manual bool) (*backup.Info, error) {
	s.autoBackupRun.Lock()
	defer s.autoBackupRun.Unlock()
	reason := "scheduled"
	if manual {
		reason = "saved on request"
	}

	s.mu.Lock()
	a := &s.st.AutoBackup
	_, _, keep, onlyChanged := a.settings()
	now := s.wallNow()
	base := s.backupBaseLocked()
	if !manual {
		a.LastCheck = now
		if onlyChanged && a.LastBase == base {
			a.LastError, a.Failures, a.Notified = "", 0, false
			s.saveState()
			s.mu.Unlock()
			return nil, nil
		}
	}
	d, err := backup.Export(s.prof, s.personalSelectionsLocked(), s.backupModulesLocked(), true)
	s.mu.Unlock()
	if err != nil {
		err = errorf(api.CodeInvalid, "check the current profile", "cannot back up the current configuration")
	}

	var info backup.Info
	var warning string
	if err == nil {
		info, err = s.autoBackupStore(keep).Save(d, reason)
		if errors.Is(err, backup.ErrNotPruned) {
			// Saved: a warning, not a failure (one bad old file must
			// not make every later backup pile up as a failure).
			warning, err = err.Error(), nil
		} else if err != nil {
			err = errorf(api.CodeInternal, "check free disk space and the backups folder's permissions", "%v", err)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	a = &s.st.AutoBackup
	if err != nil {
		if !manual {
			a.LastError = err.Error()
			a.Failures++
			if a.Failures >= autoBackupNotifyAfter && !a.Notified {
				a.Notified = true
				s.eventCode("backup", sum(api.EvBackupFailed, "%d scheduled backups in a row failed", "count", a.Failures))
			}
			s.saveState()
		}
		return nil, err
	}
	a.LastRun, a.LastBase, a.LastError, a.Failures, a.Notified = now, base, warning, 0, false
	s.saveState()
	return &info, nil
}

// AutoBackupLoop makes the scheduled backups. It looks at the schedule
// every autoBackupTick by the wall clock, so a backup due while the
// computer slept is made soon after it wakes; one that fell due while
// Linker was not running is made autoBackupStartDelay after it starts.
func (s *Service) AutoBackupLoop(ctx context.Context) {
	if !s.autoBackupSupported() {
		return
	}
	delay, tick := autoBackupStartDelay, autoBackupTick
	if s.autoBackupTimes != nil {
		delay, tick = s.autoBackupTimes()
	}
	s.mu.Lock()
	s.autoBackupFrom = s.wallNow().Add(delay)
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return
	case <-time.After(delay):
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		if s.autoBackupDue() {
			if info, err := s.autoBackup(false); err == nil {
				_, _ = s.webdavAfterBackup(ctx, info != nil)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) autoBackupDue() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.st.AutoBackup
	if !a.Enabled {
		return false
	}
	return !s.wallNow().Before(s.nextAutoBackupLocked(a))
}

// readBackupDoc reads a recovery point or a scheduled backup by ID.
func (s *Service) readBackupDoc(id string) (*backup.Document, error) {
	d, err := s.backupStore().Read(id)
	if err == nil {
		return d, nil
	}
	if d2, err2 := s.autoBackupStore(0).Read(id); err2 == nil {
		return d2, nil
	}
	return nil, err
}

// allBackupsLocked lists the recovery points and the scheduled backups,
// newest first, and the IDs of files that could not be read.
func (s *Service) allBackupsLocked() (list []backup.Info, unreadable []string, err error) {
	list, unreadable, err = s.backupStore().Scan()
	if err != nil {
		return nil, nil, err
	}
	auto, bad, err := s.autoBackupStore(0).Scan()
	if err != nil {
		return nil, nil, err
	}
	list = append(list, auto...)
	slices.SortStableFunc(list, func(a, b backup.Info) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return list, append(unreadable, bad...), nil
}

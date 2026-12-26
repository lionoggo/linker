package appshell

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"runtime/pprof"
	"sync"
	"time"
)

// Watchdog notices a stuck UI thread: every Every it posts a heartbeat to
// that thread (Post, application.InvokeAsync in the app); when the oldest
// one has not run after Limit, it calls Report once for that hang. After
// the thread answers again a new hang can be reported, but not within Gap
// of the last report, so a thread that keeps sticking cannot flood the log.
type Watchdog struct {
	Every, Limit, Gap time.Duration
	// Post runs fn on the UI thread, later.
	Post func(fn func())
	// Report writes what the stuck process is doing (stuck: how long the
	// heartbeat has waited).
	Report func(stuck time.Duration)
	// Now is the clock (time.Now when nil).
	Now func() time.Time

	mu sync.Mutex
	// sent is when the heartbeat in flight was posted (zero: none).
	sent time.Time
	// reported: this hang was reported already.
	reported bool
	last     time.Time // the last report
}

// Default watchdog timing: a heartbeat every 5s, stuck after 30s, at most
// one report every 10 minutes.
const (
	WatchEvery = 5 * time.Second
	WatchLimit = 30 * time.Second
	WatchGap   = 10 * time.Minute
)

func (d *Watchdog) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Tick checks the heartbeat in flight, reporting a hang, or posts a new
// one. Run calls it every Every; tests call it with a fake clock.
func (d *Watchdog) Tick() {
	now := d.now()
	d.mu.Lock()
	if !d.sent.IsZero() {
		stuck := now.Sub(d.sent)
		report := stuck >= d.Limit && !d.reported && (d.last.IsZero() || now.Sub(d.last) >= d.Gap)
		if report {
			d.reported, d.last = true, now
		}
		d.mu.Unlock()
		if report {
			d.Report(stuck)
		}
		return // still waiting for that one: no pile of heartbeats
	}
	d.sent = now
	d.mu.Unlock()
	d.Post(d.answer)
}

// answer runs on the UI thread: it is not stuck (any more).
func (d *Watchdog) answer() {
	d.mu.Lock()
	d.sent, d.reported = time.Time{}, false
	d.mu.Unlock()
}

// Run ticks every Every until ctx ends.
func (d *Watchdog) Run(ctx context.Context) {
	t := time.NewTicker(d.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			d.Tick()
		}
	}
}

// HangLogMax is how large hang.log may grow; past it the oldest reports
// go, keeping the newest half.
const HangLogMax = 1 << 20

// WriteHang appends a hang report to path (hang.log): when, how long the
// UI thread has not answered, and every goroutine's stack (where the
// UI thread is stuck). Diagnostics read the end of the file, cleaned like
// crash.log.
func WriteHang(path string, at time.Time, stuck time.Duration) error {
	var stacks bytes.Buffer
	if p := pprof.Lookup("goroutine"); p != nil {
		p.WriteTo(&stacks, 2)
	}
	return appendHang(path, fmt.Sprintf("=== %s: the UI thread has not answered for %s ===\n", at.UTC().Format(time.RFC3339), stuck.Round(time.Second)), stacks.Bytes())
}

func appendHang(path, header string, stacks []byte) error {
	if fi, err := os.Stat(path); err == nil && fi.Size() > HangLogMax {
		// Keep the newest half, from the start of a report.
		old, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Keep the newest reports that fit in half, whole: from the first
		// report that starts there (none: start afresh).
		keep := old[len(old)-HangLogMax/2:]
		if i := bytes.Index(keep, []byte("\n=== ")); i >= 0 {
			keep = keep[i+1:]
		} else {
			keep = nil
		}
		if err := os.WriteFile(path, keep, 0o600); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteString(header); err != nil {
		return err
	}
	if _, err := f.Write(stacks); err != nil {
		return err
	}
	_, err = f.WriteString("\n")
	return err
}

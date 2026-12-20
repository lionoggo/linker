package daemon

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// The memory watch: a sample every perfEvery, an hour of them kept.
const (
	perfEvery = 10 * time.Second
	perfKeep  = 360

	// "high": this many samples in a row above api.MemoryHighLimit.
	highRun = 3

	// "growing": over growWindow, the lowest memory of its last growPart
	// is above the highest of its first growPart, by growMin and half
	// again. The core loads lists and caches when it starts: the window
	// begins growSettle after the latest start at the earliest.
	growWindow = 30 * time.Minute
	growPart   = 10 * time.Minute
	growMin    = 64 << 20
	growSettle = 2 * time.Minute

	maxCoreStarts = 20
)

// perfWatch keeps the memory samples, the alert they raised and the
// latest core starts. It has its own lock: starts are noted while the
// service lock is held.
type perfWatch struct {
	mu     sync.Mutex
	points []api.MemoryPoint
	starts []api.CoreStart
	alert  *api.MemoryAlert
}

// noteStart records a start of the core.
func (w *perfWatch) noteStart(c api.CoreStart) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.starts = append(w.starts, c)
	if len(w.starts) > maxCoreStarts {
		w.starts = append([]api.CoreStart(nil), w.starts[len(w.starts)-maxCoreStarts:]...)
	}
}

// add records a sample and says whether it raised an alert (one that was
// not up before).
func (w *perfWatch) add(p api.MemoryPoint) *api.MemoryAlert {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.points = append(w.points, p)
	if len(w.points) > perfKeep {
		w.points = append([]api.MemoryPoint(nil), w.points[len(w.points)-perfKeep:]...)
	}
	var quiet time.Time
	if n := len(w.starts); n > 0 {
		quiet = w.starts[n-1].At.Add(growSettle)
	}
	kind, from := judgeMemory(w.points, quiet)
	switch {
	case kind == "":
		w.alert = nil
	case w.alert == nil || w.alert.Kind != kind:
		w.alert = &api.MemoryAlert{Kind: kind, Since: p.At, From: from}
		a := *w.alert
		return &a
	}
	return nil
}

// snapshot is what GET /v1/performance adds to the processes' figures.
func (w *perfWatch) snapshot(history bool) (alert *api.MemoryAlert, points []api.MemoryPoint, starts []api.CoreStart) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.alert != nil {
		a := *w.alert
		alert = &a
	}
	if history {
		points = append([]api.MemoryPoint(nil), w.points...)
	}
	return alert, points, append([]api.CoreStart{}, w.starts...)
}

// judgeMemory looks at samples (oldest first) and says "high", "growing"
// with the memory the half hour began at, or "". Samples before quiet
// (the core had just started) do not count towards growing.
func judgeMemory(points []api.MemoryPoint, quiet time.Time) (kind string, from uint64) {
	n := len(points)
	if n >= highRun {
		high := true
		for _, p := range points[n-highRun:] {
			high = high && p.Memory > api.MemoryHighLimit
		}
		if high {
			return "high", 0
		}
	}
	if n == 0 {
		return "", 0
	}
	now := points[n-1].At
	start := now.Add(-growWindow)
	if start.Before(quiet) || points[0].At.After(start.Add(perfEvery)) {
		return "", 0
	}
	var firstMin, firstMax, lateMin uint64
	firstSeen, lateSeen := false, false
	for _, p := range points {
		switch {
		case p.At.Before(start):
			continue
		case p.At.Before(start.Add(growPart)):
			if !firstSeen || p.Memory < firstMin {
				firstMin = p.Memory
			}
			firstMax = max(firstMax, p.Memory)
			firstSeen = true
		case !p.At.Before(now.Add(-growPart)):
			if !lateSeen || p.Memory < lateMin {
				lateMin = p.Memory
			}
			lateSeen = true
		}
	}
	if firstSeen && lateSeen && lateMin > firstMax && lateMin-firstMin >= growMin && lateMin >= firstMin+firstMin/2 {
		return "growing", firstMin
	}
	return "", 0
}

// WatchPerformance samples Linker's memory, so the performance card has
// the last hour, and says when it looks wrong (a notification of kind
// "performance").
func (s *Service) WatchPerformance(ctx context.Context) {
	t := time.NewTicker(perfEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.samplePerformance(ctx)
		}
	}
}

func (s *Service) samplePerformance(ctx context.Context) {
	p := s.measure(ctx)
	a := s.perf.add(api.MemoryPoint{At: p.At, Memory: p.Memory})
	if a == nil {
		return
	}
	switch a.Kind {
	case "high":
		s.eventCode("perf", sum(api.EvMemoryHigh, "Linker's processes use %s of memory", "memory", memText(p.Memory)))
	case "growing":
		s.eventCode("perf", sum(api.EvMemoryGrowing, "memory kept rising: %s to %s in %s minutes",
			"from", memText(a.From), "to", memText(p.Memory), "minutes", int(growWindow/time.Minute)))
	}
}

// memText is an amount of memory for people: "812 MB", "1.3 GB".
func memText(n uint64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MB", n>>20)
	default:
		return fmt.Sprintf("%d KB", n>>10)
	}
}

// timeStart runs start, the core's Start, and records how long it took.
// Callers hold s.mu.
func (s *Service) timeStart(start func() error) error {
	was := s.core.Running()
	began := time.Now()
	err := start()
	s.perf.noteStart(api.CoreStart{At: began.UTC(), TookMS: time.Since(began).Milliseconds(), Reload: was,
		Enhanced: s.helperRemote() != nil, Failed: err != nil})
	return err
}

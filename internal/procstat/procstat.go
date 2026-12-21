// Package procstat measures this process: the memory the OS counts for
// it, what the Go runtime holds, its CPU time and how long it has run.
// The daemon reports it for itself and asks the Linker Helper for its
// own (GET /v1/performance).
package procstat

import (
	"os"
	"runtime"
	"runtime/metrics"
	"time"
)

// Sample is one measurement of a process.
type Sample struct {
	PID int `json:"pid"`
	// Memory is the OS's figure for the process: the memory footprint
	// Activity Monitor shows on macOS, the working set on Windows, the
	// resident set on Linux. 0 where the OS does not say.
	Memory uint64 `json:"memory,omitempty"`
	// GoMemory is what the Go runtime holds from the OS (mapped, not yet
	// returned); GoHeap the live heap within it.
	GoMemory   uint64 `json:"go_memory"`
	GoHeap     uint64 `json:"go_heap"`
	Goroutines int    `json:"goroutines"`
	// CPU is the processor time used so far, user and system.
	CPU     time.Duration `json:"cpu_ns"`
	Started time.Time     `json:"started"`
	At      time.Time     `json:"at"`
}

var started = time.Now()

var names = []string{
	"/memory/classes/total:bytes",
	"/memory/classes/heap/released:bytes",
	"/memory/classes/heap/objects:bytes",
}

// Self measures this process.
func Self() Sample {
	ms := make([]metrics.Sample, len(names))
	for i, n := range names {
		ms[i].Name = n
	}
	metrics.Read(ms)
	val := func(i int) uint64 {
		if ms[i].Value.Kind() == metrics.KindUint64 {
			return ms[i].Value.Uint64()
		}
		return 0
	}
	s := Sample{
		PID:        os.Getpid(),
		GoHeap:     val(2),
		Goroutines: runtime.NumGoroutine(),
		Started:    started,
		At:         time.Now(),
	}
	if total, released := val(0), val(1); total > released {
		s.GoMemory = total - released
	}
	s.Memory = osMemory()
	s.CPU = cpuTime()
	return s
}

// CPUPercent is the share of one processor the process used between two
// samples (above 100 when it kept several busy), or false when the
// samples are too close or out of order to say.
func CPUPercent(prev, cur Sample) (float64, bool) {
	wall := cur.At.Sub(prev.At)
	if prev.At.IsZero() || wall < 500*time.Millisecond || cur.CPU < prev.CPU || prev.PID != cur.PID {
		return 0, false
	}
	return float64(cur.CPU-prev.CPU) / float64(wall) * 100, true
}

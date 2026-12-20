package daemon

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/procstat"
)

// cpuMeter turns CPU time samples of one process into a share of a
// processor. Several windows may poll at once: a sample less than a
// second after the last one keeps the last figure instead of measuring
// a sliver.
type cpuMeter struct {
	mu   sync.Mutex
	last map[string]procstat.Sample
	pct  map[string]float64
}

func (m *cpuMeter) percent(role string, cur procstat.Sample) *float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last == nil {
		m.last, m.pct = map[string]procstat.Sample{}, map[string]float64{}
	}
	prev, seen := m.last[role]
	if seen && prev.PID == cur.PID && cur.At.Sub(prev.At) < time.Second {
		if v, ok := m.pct[role]; ok {
			return &v
		}
		return nil
	}
	m.last[role] = cur
	v, ok := procstat.CPUPercent(prev, cur)
	if !ok {
		delete(m.pct, role)
		return nil
	}
	v = math.Round(v*10) / 10
	m.pct[role] = v
	return &v
}

func processStats(role string, s procstat.Sample, cpu *float64) api.ProcessStats {
	p := api.ProcessStats{Role: role, PID: s.PID, Memory: s.Memory, MemorySource: "os", GoMemory: s.GoMemory, GoHeap: s.GoHeap,
		Goroutines: s.Goroutines, CPUPercent: cpu, Started: s.Started}
	if p.Memory == 0 {
		p.Memory, p.MemorySource = s.GoMemory, "go"
	}
	return p
}

// Performance reports what Linker's processes use (this one, and the
// Linker Helper while enhanced mode runs the core there), the alert the
// memory watch raised, the latest core starts and, with history, the
// last hour of memory.
func (s *Service) Performance(ctx context.Context, history bool) api.Performance {
	p := s.measure(ctx)
	p.Alert, p.History, p.CoreStarts = s.perf.snapshot(history)
	return p
}

// measure is the processes' figures now.
func (s *Service) measure(ctx context.Context) api.Performance {
	self := procstat.Self()
	out := api.Performance{At: self.At, Processes: []api.ProcessStats{processStats("linker", self, s.cpu.percent("linker", self))}}
	if h, ok := s.helperRemote().(interface {
		ProcessStats(context.Context) (*procstat.Sample, error)
	}); ok {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		hs, err := h.ProcessStats(ctx)
		cancel()
		switch {
		case err != nil:
			// Not answering now: left out, as when it is not in use.
		case hs == nil:
			out.Processes = append(out.Processes, api.ProcessStats{Role: "helper", Unreported: true})
		default:
			out.Processes = append(out.Processes, processStats("helper", *hs, s.cpu.percent("helper", *hs)))
		}
	}
	for _, p := range out.Processes {
		out.Memory += p.Memory
	}
	return out
}

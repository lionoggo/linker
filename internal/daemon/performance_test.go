package daemon

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/procstat"
)

// CPU shares come from samples a second or more apart; closer ones (two
// windows polling) repeat the last figure, a new process starts over.
func TestCPUMeter(t *testing.T) {
	var m cpuMeter
	t0 := time.Unix(100, 0)
	s := func(pid int, at time.Duration, cpu time.Duration) procstat.Sample {
		return procstat.Sample{PID: pid, At: t0.Add(at), CPU: cpu}
	}
	if v := m.percent("linker", s(1, 0, 0)); v != nil {
		t.Fatalf("first: %v", *v)
	}
	if v := m.percent("linker", s(1, 300*time.Millisecond, 100*time.Millisecond)); v != nil {
		t.Fatalf("too soon without a figure: %v", *v)
	}
	if v := m.percent("linker", s(1, 2*time.Second, 500*time.Millisecond)); v == nil || *v != 25 {
		t.Fatalf("2 s with 0.5 s of CPU: %v", v)
	}
	if v := m.percent("linker", s(1, 2500*time.Millisecond, 900*time.Millisecond)); v == nil || *v != 25 {
		t.Fatalf("too soon keeps the last figure: %v", v)
	}
	if v := m.percent("linker", s(1, 4*time.Second, 2500*time.Millisecond)); v == nil || *v != 100 {
		t.Fatalf("2 s with 2 s of CPU: %v", v)
	}
	if v := m.percent("helper", s(2, 4*time.Second, 0)); v != nil {
		t.Fatalf("another role is its own: %v", *v)
	}
	if v := m.percent("linker", s(3, 4500*time.Millisecond, 0)); v != nil {
		t.Fatalf("a new process: %v", *v)
	}
}

// Without the helper in use, only this process is reported, with the
// OS's memory figure where there is one.
func TestPerformance(t *testing.T) {
	s, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.Performance(context.Background(), false)
	if len(p.Processes) != 1 {
		t.Fatalf("processes: %+v", p.Processes)
	}
	x := p.Processes[0]
	if x.Role != "linker" || x.PID != os.Getpid() || x.Memory == 0 || p.Memory != x.Memory || x.GoHeap == 0 || x.Goroutines == 0 || x.Started.IsZero() || x.CPUPercent != nil {
		t.Fatalf("linker: %+v", x)
	}
	if x.MemorySource != "os" && x.MemorySource != "go" {
		t.Fatalf("source %q", x.MemorySource)
	}
}

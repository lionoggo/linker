package procstat

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestSelf(t *testing.T) {
	s := Self()
	if s.PID != os.Getpid() || s.GoMemory == 0 || s.GoHeap == 0 || s.Goroutines < 1 || s.Started.IsZero() || s.At.Before(s.Started) {
		t.Fatalf("sample: %+v", s)
	}
	osKnown := runtime.GOOS == "darwin" || runtime.GOOS == "linux" || runtime.GOOS == "windows"
	if osKnown && s.Memory == 0 {
		t.Fatalf("%s: no OS memory figure", runtime.GOOS)
	}
	// 64 MB written to is counted by the OS and by the runtime.
	big := make([]byte, 64<<20)
	for i := 0; i < len(big); i += 4096 {
		big[i] = 1
	}
	after := Self()
	if osKnown && after.Memory < s.Memory+48<<20 {
		t.Errorf("OS memory %d -> %d after 64 MB", s.Memory, after.Memory)
	}
	if after.GoMemory < s.GoMemory+48<<20 {
		t.Errorf("Go memory %d -> %d after 64 MB", s.GoMemory, after.GoMemory)
	}
	runtime.KeepAlive(big)
}

func TestCPUPercent(t *testing.T) {
	prev := Self()
	if _, ok := CPUPercent(prev, Self()); ok {
		t.Fatal("samples a moment apart gave a figure")
	}
	if _, ok := CPUPercent(Sample{}, prev); ok {
		t.Fatal("no previous sample gave a figure")
	}
	// Keep one processor busy for most of 600 ms.
	end := time.Now().Add(600 * time.Millisecond)
	n := 0
	for time.Now().Before(end) {
		n++
	}
	cur := Self()
	pct, ok := CPUPercent(prev, cur)
	if runtime.GOOS == "plan9" || runtime.GOOS == "js" {
		return
	}
	if !ok || pct < 30 || pct > 400 {
		t.Fatalf("busy loop: %.1f%% %v (cpu %v -> %v)", pct, ok, prev.CPU, cur.CPU)
	}
	if _, ok := CPUPercent(cur, prev); ok {
		t.Fatal("samples out of order gave a figure")
	}
}

//go:build darwin && !ios

package power

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
)

// AcquireIdle uses only the idle-system assertion. -w makes caffeinate
// release even after SIGKILL of Linker; the screen remains free to sleep.
func AcquireIdle() (Lease, error) {
	c := exec.Command("/usr/bin/caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("caffeinate: %w", err)
	}
	l := &processLease{cmd: c, done: make(chan struct{})}
	go func() { _ = c.Wait(); close(l.done) }()
	return l, nil
}

type processLease struct {
	cmd  *exec.Cmd
	done chan struct{}
	once sync.Once
}

func (l *processLease) Done() <-chan struct{} { return l.done }
func (l *processLease) Close() error {
	l.once.Do(func() { _ = l.cmd.Process.Kill(); <-l.done })
	return nil
}

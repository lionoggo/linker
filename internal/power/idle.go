// Package power holds process-owned sleep inhibitors, never display inhibitors.
package power

import (
	"errors"
	"sync"
)

var ErrUnsupported = errors.New("sleep inhibition is not supported on this system")

// Lease is released on Close or when the owning process dies. Done also
// reports an inhibitor process that exits unexpectedly.
type Lease interface {
	Close() error
	Done() <-chan struct{}
}

type lease struct {
	once    sync.Once
	done    chan struct{}
	release func() error
	err     error
}

func (l *lease) Done() <-chan struct{} { return l.done }
func (l *lease) Close() error {
	l.once.Do(func() { l.err = l.release(); close(l.done) })
	return l.err
}

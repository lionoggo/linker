package dual

import (
	"context"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// logPuller is a remote core whose log lines can be read after a cursor
// (remote.Client).
type logPuller interface {
	Logs(ctx context.Context, since int64, level string) ([]core.NumberedLine, int64, string, error)
}

// LogPollInterval is how often the helper's log is read while it runs the core.
var LogPollInterval = time.Second

// logReadTimeout bounds one read of the helper's log.
const logReadTimeout = 5 * time.Second

// SetLogSink implements core.LogSource: the local core passes its lines
// straight on; the helper's are read every LogPollInterval while
// enhanced mode is on.
func (d *Core) SetLogSink(fn func(core.LogLine)) {
	if ls, ok := d.Local.(core.LogSource); ok {
		ls.SetLogSink(fn)
	}
	p, ok := d.Remote.(logPuller)
	d.mu.Lock()
	d.sink = fn
	start := ok && fn != nil && !d.polling
	d.polling = d.polling || start
	d.mu.Unlock()
	if start {
		go d.pollLogs(p, LogPollInterval)
	}
}

// SetLogLevel implements core.LogLeveler: the local core skips lines
// below level, and the helper is asked for level and above (it then keeps
// only those).
func (d *Core) SetLogLevel(level string) {
	if lv, ok := d.Local.(core.LogLeveler); ok {
		lv.SetLogLevel(level)
	}
	d.mu.Lock()
	d.logLevel = level
	d.mu.Unlock()
}

func (d *Core) pollLogs(p logPuller, every time.Duration) {
	var (
		since int64
		boot  string // the helper log's boot the cursor belongs to
	)
	for {
		time.Sleep(every)
		d.mu.Lock()
		remote, sink, level, switched := d.remote, d.sink, d.logLevel, d.switched
		d.mu.Unlock()
		if sink == nil {
			d.mu.Lock()
			d.polling = false
			d.mu.Unlock()
			return
		}
		if !remote {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), logReadTimeout)
		lines, next, b, err := p.Logs(ctx, since, level)
		cancel()
		if err != nil {
			// An earlier helper has no /logs, or it is restarting: try later.
			continue
		}
		first := boot == ""
		if b != boot && !first {
			// The helper restarted: its lines are numbered from 1 again,
			// and every one of them is new.
			ctx, cancel := context.WithTimeout(context.Background(), logReadTimeout)
			lines, next, b, err = p.Logs(ctx, 0, level)
			cancel()
			if err != nil {
				continue
			}
		}
		for _, l := range lines {
			// The first read can hold lines from before enhanced mode
			// (a helper left running): only the ones since then.
			if first && l.Time.Before(switched) {
				continue
			}
			sink(l.LogLine)
		}
		since, boot = next, b
	}
}

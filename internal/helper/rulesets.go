package helper

import "time"

// ruleSetSwapper is the core's side of UpdateRuleSet (core/singbox
// Core.SwapRuleSet, which says what the arguments are).
type ruleSetSwapper interface {
	SwapRuleSet(tag, format, live, staged string, commit func() error) (wait func() error, err error)
}

// flushDelay is how long after the last update of a rule set the system's
// DNS cache is flushed: once for a whole batch.
const flushDelay = 300 * time.Millisecond

// flushSoonLocked flushes the system's DNS cache after flushDelay, unless
// another update comes first or the core stops: names now matched by other
// rules may have been answered by the old ones. Only while the system asks
// this core. Callers hold f.mu; the flush itself does not.
func (f *filtered) flushSoonLocked() {
	if !f.tunDNSActive {
		return
	}
	f.cancelFlushLocked()
	var t *time.Timer
	t = time.AfterFunc(flushDelay, func() {
		f.mu.Lock()
		due := f.flushTimer == t
		if due {
			f.flushTimer = nil
		}
		f.mu.Unlock()
		if due {
			f.flushCache()
		}
	})
	f.flushTimer = t
}

func (f *filtered) cancelFlushLocked() {
	if f.flushTimer != nil {
		f.flushTimer.Stop()
		f.flushTimer = nil
	}
}

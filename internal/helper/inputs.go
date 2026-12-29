package helper

import "log"

type preparedConfig struct {
	data    []byte
	release func() error
	// sets are the private copies of the local rule sets by tag, total the
	// size of every private copy.
	sets  map[string]*ruleSetCopy
	total int64
}

// ruleSetCopy is the private copy of one rule set's file.
type ruleSetCopy struct {
	path, format string
	size         int64 // guarded by filtered.mu once the core runs
	// updating is full while an update of this copy is under way, until
	// the core confirmed it (UpdateRuleSet).
	updating chan struct{}
}

func (p *preparedConfig) close() {
	if p.release != nil {
		if err := p.release(); err != nil {
			log.Printf("linker helper: input cleanup: %v", err)
		}
		p.release = nil
	}
}

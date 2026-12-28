package singbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	R "github.com/sagernet/sing-box/route/rule"

	"github.com/chenhg5/linker/internal/core"
)

const (
	// ruleSetReloadDelay is how long sing-box waits after a change of a
	// rule-set file before it reads it (fswatch.DefaultWaitTimeout;
	// TestRuleSetReloadDelay). A reload sooner than that after a
	// replacement is an earlier change's.
	ruleSetReloadDelay = 100 * time.Millisecond
	// ruleSetConfirmTimeout is how long a replaced file may take to be
	// loaded. A large one takes about 0.2 s.
	ruleSetConfirmTimeout = 3 * time.Second
)

// SwapRuleSet gives the running rule set tag new contents without starting
// the core over. sing-box watches live, the set's file, and loads what is
// renamed onto it; when that fails it only logs a line and keeps the old
// rules. So staged, the new file, is checked first as that reload would, with
// an error to return, and wait says whether the reload took place.
//
// commit renames staged onto live. After an error of SwapRuleSet nothing was
// replaced. After none the caller must call wait, once: it returns when the
// core matches with the new contents, or RuleSetUnconfirmed, or
// core.ErrNotRunning when the core stopped meanwhile.
//
// The caller must not start or stop the core during SwapRuleSet (it may
// during wait), nor update tag again before wait returned.
func (c *Core) SwapRuleSet(tag, format, live, staged string, commit func() error) (wait func() error, err error) {
	c.mu.Lock()
	b, boxCtx := c.box, c.ctx
	pinned := slices.ContainsFunc(c.runPinned, func(f fileStamp) bool { return f.path == live })
	c.mu.Unlock()
	if b == nil {
		return nil, core.ErrNotRunning
	}
	if pinned {
		return nil, &core.RuleSetError{Code: core.RuleSetFixed, Detail: fmt.Sprintf("rule set %q is used by a named DNS policy: the core reads it only when it starts", tag)}
	}
	rs, ok := b.Router().RuleSet(tag)
	if !ok {
		return nil, &core.RuleSetError{Code: core.RuleSetUnknown, Detail: fmt.Sprintf("the running configuration has no rule set %q", tag)}
	}
	if err := checkRuleSetUpdate(boxCtx, b.Network(), tag, format, staged); err != nil {
		return nil, &core.RuleSetError{Code: core.RuleSetRefused, Detail: fmt.Sprintf("the running core cannot take the new contents of rule set %q: %v", tag, err)}
	}
	loaded := make(chan struct{})
	var once sync.Once
	swapped := time.Now()
	el := rs.RegisterCallback(func(adapter.RuleSet) {
		if time.Since(swapped) >= ruleSetReloadDelay*9/10 {
			once.Do(func() { close(loaded) })
		}
	})
	if err := commit(); err != nil {
		rs.UnregisterCallback(el)
		return nil, err
	}
	return func() error {
		defer rs.UnregisterCallback(el)
		timeout := time.NewTimer(ruleSetConfirmTimeout)
		defer timeout.Stop()
		var failed error
		select {
		case <-loaded:
			return nil
		case <-boxCtx.Done():
			failed = core.ErrNotRunning
		case <-timeout.C:
			failed = &core.RuleSetError{Code: core.RuleSetUnconfirmed, Detail: fmt.Sprintf("the core did not confirm the new contents of rule set %q", tag)}
		}
		select { // both at once
		case <-loaded:
			return nil
		default:
			return failed
		}
	}, nil
}

// checkRuleSetUpdate reports why the running core would not take the rule
// set in staged for tag. It makes a second rule set in the running box's
// context, which reads the file and checks it against the DNS rules as a
// reload does, and never starts it.
func checkRuleSetUpdate(boxCtx context.Context, network adapter.NetworkManager, tag, format, staged string) error {
	rs, err := R.NewRuleSet(boxCtx, log.NewNOPFactory().Logger(), tag, option.RuleSet{
		Type: C.RuleSetTypeLocal, Tag: []string{tag}, Format: format,
		LocalOptions: option.LocalRuleSet{Path: staged},
	})
	if err != nil {
		return err
	}
	defer rs.Close()
	// Only at its start does the core decide whether to follow the Wi-Fi
	// network: loaded in place, the first rule about one never matches.
	if rs.Metadata().ContainsWIFIRule && !network.NeedWIFIState() {
		return errors.New("it has the first rule that matches a Wi-Fi network")
	}
	return nil
}

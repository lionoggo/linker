package core

import (
	"context"
	"errors"
	"io"
)

// Bounds of the files a core in the Linker Helper runs on: each file, and
// all of them together.
const (
	MaxInputBytes      = 32 << 20
	MaxTotalInputBytes = 128 << 20
)

// RuleSetUpdater is a core that takes new contents for a rule set while it
// runs, on a private copy of the file (the Linker Helper's).
type RuleSetUpdater interface {
	// UpdateRuleSet replaces the running rule set tag, of the given format,
	// with the size bytes of body. It returns once the core matches with
	// the new contents: new connections follow them, open ones stay. An
	// error that says why is a *RuleSetError; without RuleSetUnconfirmed
	// nothing was replaced.
	UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error
}

// ErrRuleSetUpdateUnsupported: the core, or the Linker Helper it runs in,
// has no UpdateRuleSet.
var ErrRuleSetUpdateUnsupported = errors.New("this Linker Helper is older than Linker and cannot replace a running rule set")

// Codes of a RuleSetError.
const (
	// RuleSetUnknown: the running config has no such file, or in another
	// format.
	RuleSetUnknown = "ruleset_unknown"
	// RuleSetFixed: a named DNS policy uses the set, which the core reads
	// once, when it starts.
	RuleSetFixed = "ruleset_fixed"
	// RuleSetRefused: the running core cannot use the contents: damaged,
	// or matching on something it did not set up at its start.
	RuleSetRefused = "ruleset_refused"
	// RuleSetTooLarge: over MaxInputBytes, or MaxTotalInputBytes with the
	// core's other files.
	RuleSetTooLarge = "ruleset_too_large"
	// RuleSetUnconfirmed: the file was replaced, but the core did not say
	// in time that it loaded it: it may still match with the old contents.
	RuleSetUnconfirmed = "ruleset_unconfirmed"
)

// RuleSetError is why a running rule set does not have the new contents.
type RuleSetError struct {
	Code   string
	Detail string
}

func (e *RuleSetError) Error() string { return e.Detail }

// RuleSetErrorCode reports whether code is one of a RuleSetError.
func RuleSetErrorCode(code string) bool {
	switch code {
	case RuleSetUnknown, RuleSetFixed, RuleSetRefused, RuleSetTooLarge, RuleSetUnconfirmed:
		return true
	}
	return false
}

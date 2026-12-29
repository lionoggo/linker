//go:build darwin || linux

package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/chenhg5/linker/internal/core"
)

// maxReceiving is how many updates may hold a file not yet in place, so
// that they take at most maxReceiving * maxInputBytes on the disk.
const maxReceiving = 4

// UpdateRuleSet implements core.RuleSetUpdater: it replaces the private copy
// of a running rule set with the contents in body. No file of the owner's is
// opened, and the request names no path: tag picks one of the copies the
// Helper made when the core started.
//
// f.mu is held only to check the new file and rename it into place, not
// while the client sends nor while the core loads it: Stop, which gives the
// system its DNS back, never waits for either.
func (f *filtered) UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error {
	if size > maxInputBytes {
		return ruleSetTooLarge(tag, "it is larger than %d MB", maxInputBytes>>20)
	}
	f.mu.Lock()
	set, err := f.runningSetLocked(tag, format)
	if f.receiving == nil {
		f.receiving = make(chan struct{}, maxReceiving)
	}
	receiving := f.receiving
	f.mu.Unlock()
	if err != nil {
		return err // before anything is received
	}
	wait, err := f.replaceRuleSet(ctx, receiving, tag, format, set, size, body)
	if err != nil {
		return err
	}
	// Whether or not the client still waits: the next update of this set
	// must not take this one's reload for its own.
	err = wait()
	<-set.updating
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sets[tag] == set {
		f.flushSoonLocked()
	}
	return nil
}

// replaceRuleSet receives the contents and puts them in place. Without an
// error the caller holds set.updating, and calls wait.
func (f *filtered) replaceRuleSet(ctx context.Context, receiving chan struct{}, tag, format string, set *ruleSetCopy, size int64, body io.Reader) (wait func() error, err error) {
	select {
	case receiving <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-receiving }()
	stage, err := privateInputDirectory(f.dir)
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	staged := filepath.Join(stage, "new")
	if err := receiveInput(staged, size, body); err != nil {
		return nil, err
	}
	select {
	case set.updating <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() {
		if err != nil {
			<-set.updating
		}
	}()

	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now, err := f.runningSetLocked(tag, format)
	if err != nil {
		return nil, err
	}
	if now != set {
		return nil, core.ErrNotRunning // another core runs by now
	}
	total := f.inputBytes - set.size + size
	if total > maxTotalInputBytes {
		return nil, ruleSetTooLarge(tag, "the configuration's files would be larger than %d MB together", maxTotalInputBytes>>20)
	}
	c, ok := f.Core.(ruleSetSwapper)
	if !ok {
		return nil, core.ErrRuleSetUpdateUnsupported
	}
	wait, err = c.SwapRuleSet(tag, format, set.path, staged, func() error { return os.Rename(staged, set.path) })
	if err != nil {
		return nil, err
	}
	f.inputBytes, set.size = total, size
	return wait, nil
}

// runningSetLocked is the copy the running core uses for tag. Callers hold
// f.mu.
func (f *filtered) runningSetLocked(tag, format string) (*ruleSetCopy, error) {
	if !f.Core.Running() {
		return nil, core.ErrNotRunning
	}
	set := f.sets[tag]
	if set == nil || set.format != format {
		return nil, &core.RuleSetError{Code: core.RuleSetUnknown, Detail: fmt.Sprintf("the running configuration has no %s rule set %q", format, tag)}
	}
	return set, nil
}

func ruleSetTooLarge(tag, why string, args ...any) error {
	return &core.RuleSetError{Code: core.RuleSetTooLarge, Detail: fmt.Sprintf("rule set %q is too large: %s", tag, fmt.Sprintf(why, args...))}
}

// receiveInput writes exactly size bytes of body to the new file path.
func receiveInput(path string, size int64, body io.Reader) error {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(body, size+1))
	if err := errors.Join(err, out.Close()); err != nil {
		return fmt.Errorf("receiving the rule set: %w", err)
	}
	if n != size {
		return errors.New("receiving the rule set: its size is not the one announced")
	}
	return nil
}

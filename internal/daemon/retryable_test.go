package daemon

import (
	"errors"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// retryable means "the same call may work later". Errors that need
// something done first say false, so an agent follows the suggestion
// instead of retrying.
func TestRetryableOnlyWhenWaitingHelps(t *testing.T) {
	retry := func(err error) bool {
		t.Helper()
		var e *api.Error
		if !errors.As(err, &e) {
			t.Fatalf("not an API error: %v", err)
		}
		return e.Retryable
	}
	// Still retryable: a busy daemon, a fetch that failed.
	if !retry(errorf(api.CodeUnavailable, "try again", "cannot read device connections")) || !retry(errorf(api.CodeConflict, "wait", "already downloading")) {
		t.Fatal("transient errors lost retryable")
	}

	s := newGroupService(t) // the core is off
	if _, err := s.CloseConnections(api.CloseRequest{All: true}); err == nil || retry(err) {
		t.Fatalf("core not running: %v", err)
	}
	if _, err := s.Connections(); err == nil || retry(err) {
		t.Fatalf("connections with the core off: %v", err)
	}
	p := s.GetProfile(false)
	if _, err := s.PutProfile(api.Profile{YAML: p.YAML, Revision: "stale"}); err == nil || retry(err) {
		t.Fatalf("stale revision: %v", err)
	}
}

package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// With no daemon, waiting does not help: someone has to start Linker.
func TestDaemonNotRunningIsNotRetryable(t *testing.T) {
	var out, errb strings.Builder
	code := Main([]string{"--home", t.TempDir(), "status"}, strings.NewReader(""), &out, &errb)
	var e struct {
		Error      string
		Suggestion string
		Retryable  bool
	}
	if code != ExitUnavailable || json.Unmarshal([]byte(errb.String()), &e) != nil || e.Retryable || !strings.Contains(e.Suggestion, "daemon run") {
		t.Fatalf("exit %d %s", code, errb.String())
	}
}

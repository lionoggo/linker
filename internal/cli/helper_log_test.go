package cli

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helper"
)

type fakeHelperLogs struct {
	logs core.HelperLogs
	err  error
}

func (f fakeHelperLogs) HelperLogs(context.Context) (core.HelperLogs, error) { return f.logs, f.err }

func withHelperLogs(t *testing.T, f fakeHelperLogs) {
	t.Helper()
	if helper.PathsFor("dev.linker.helper.test").Socket == "" {
		t.Skip("no Linker Helper on this system")
	}
	old := dialHelperLogs
	dialHelperLogs = func(string) core.HelperLogReader { return f }
	t.Cleanup(func() { dialHelperLogs = old })
}

func TestHelperLog(t *testing.T) {
	mod := time.Date(2026, 12, 21, 2, 5, 28, 0, time.UTC)
	withHelperLogs(t, fakeHelperLogs{logs: core.HelperLogs{
		Dir:   "/Library/Application Support/dev.linker.helper",
		Crash: "fatal error: concurrent map writes\n", CrashSize: 19 << 10, CrashModified: &mod,
		Log: "linker helper: starting pid 7\nlinker helper: stopped with error: x\n", LogSize: 67,
	}})
	v, err := helperLog(context.Background(), "dev.linker.helper.test")
	if err != nil {
		t.Fatal(err)
	}
	o := v.(helperLogOut)
	if o.Label != "dev.linker.helper.test" || o.Crash == "" {
		t.Fatalf("got %+v", o)
	}
	var b strings.Builder
	humanHelperLog(&b, o)
	out := b.String()
	for _, want := range []string{
		"crash.log (19.0 KB, its last 35 bytes, last written ",
		"fatal error: concurrent map writes",
		"helper.log, last 2 lines (67 bytes):",
		"stopped with error: x",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestHelperLogNone(t *testing.T) {
	withHelperLogs(t, fakeHelperLogs{})
	v, err := helperLog(context.Background(), "dev.linker.helper.test")
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	humanHelperLog(&b, v)
	if !strings.Contains(b.String(), "crash.log: none") || !strings.Contains(b.String(), "helper.log: none") {
		t.Fatalf("got:\n%s", b.String())
	}
}

// An old Helper: "update Linker", not an obscure HTTP error.
func TestHelperLogOldHelper(t *testing.T) {
	withHelperLogs(t, fakeHelperLogs{err: core.ErrHelperTooOld})
	_, err := helperLog(context.Background(), "dev.linker.helper.test")
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeUnsupported || !strings.Contains(ae.Suggestion, "linker helper update") {
		t.Fatalf("got %#v", err)
	}
}

// A Helper that does not answer: where its logs are, for an administrator.
func TestHelperLogNotAnswering(t *testing.T) {
	withHelperLogs(t, fakeHelperLogs{err: errors.New("dial unix: connection refused")})
	_, err := helperLog(context.Background(), "dev.linker.helper.test")
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeUnavailable || !ae.Retryable || !strings.Contains(ae.Suggestion, "crash.log") {
		t.Fatalf("got %#v", err)
	}
}

package cli

import (
	bytebuf "bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/daemon"
)

// unlockCLICore can check services, but is off.
type unlockCLICore struct{ backupCLICore }

func (unlockCLICore) Probe(context.Context, string, core.ProbeRequest) (core.ProbeResponse, error) {
	return core.ProbeResponse{}, core.ErrNotRunning
}

// The service-check commands against a real daemon whose core is off:
// the list reads, a check says to turn Linker on (exit 6), a plain http
// list address is a usage mistake.
func TestUnlockCommands(t *testing.T) {
	home := t.TempDir()
	svc, err := daemon.New(daemon.Config{Home: home, Core: unlockCLICore{}, SystemProxy: backupCLIProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Handler(svc, "fixture-auth"))
	defer srv.Close()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "fixture-auth"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		t.Helper()
		var out, errs bytebuf.Buffer
		code := Main(append([]string{"--home", home}, args...), strings.NewReader(""), &out, &errs)
		return code, out.String() + errs.String()
	}
	code, out := run("unlock", "list")
	var st api.UnlockState
	if code != ExitOK || json.Unmarshal([]byte(out), &st) != nil || len(st.Targets) != 6 || st.List.Source != "builtin" {
		t.Fatalf("unlock list: %d %s", code, out)
	}
	if code, out := run("node", "unlock", "--target", "netflix"); code != ExitUnavailable || !strings.Contains(out, "turn Linker on first") {
		t.Fatalf("node unlock with Linker off: %d %s", code, out)
	}
	if code, out := run("unlock", "update", "--url", "http://example.org/t.yaml"); code != ExitUsage {
		t.Fatalf("an http list: %d %s", code, out)
	}
}

// One line per node: its services and regions, in words a person reads.
func TestHumanUnlock(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var b bytebuf.Buffer
	humanUnlockCheck(&b, api.UnlockCheck{
		Results: map[string]map[string]api.UnlockResult{
			"JP 01": {"netflix": {Status: "available", Region: "JP", CheckedAt: at}, "claude": {Status: "blocked", Region: "RU", CheckedAt: at}},
			"HK 02": {"netflix": {Status: "partial", Region: "HK"}, "gemini": {Status: "unknown"}, "chatgpt": {Status: "error", Error: "rate_limited"}},
		},
		Skipped:     map[string][]string{"JP 01": {"netflix"}},
		RateLimited: []string{"chatgpt"},
	})
	want := "HK 02: chatgpt ! rate_limited · gemini ? · netflix (own titles) HK\n" +
		"JP 01: claude ✗ RU · netflix JP\n" +
		"1 results reused (checked recently; --force asks again)\n" +
		"asked to slow down: chatgpt (try again later)\n"
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
	b.Reset()
	humanUnlockList(&b, api.UnlockState{
		Targets: []api.UnlockTarget{{ID: "netflix", Name: "Netflix", Category: "streaming"}, {ID: "chatgpt", Name: "ChatGPT", Category: "ai"}},
		List:    api.UnlockList{Source: "builtin"},
		Results: map[string]map[string]api.UnlockResult{"US 1": {"chatgpt": {Status: "available", Region: "US"}, "netflix": {Status: "available", Region: "US"}}},
	})
	if !strings.Contains(b.String(), "list: built in") || !strings.Contains(b.String(), "US 1: netflix US · chatgpt US") {
		t.Fatalf("list:\n%s", b.String())
	}
}

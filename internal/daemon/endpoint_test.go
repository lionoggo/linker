package daemon

import (
	"encoding/json"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// TestRemoveEndpointKeepsANewerDaemonsFile: a daemon shutting down must not
// delete the file a newer daemon wrote meanwhile.
func TestRemoveEndpointKeepsANewerDaemonsFile(t *testing.T) {
	home := t.TempDir()
	write := func(token string) {
		b, _ := json.Marshal(Endpoint{Addr: "127.0.0.1:1", Token: token, PID: 1})
		if err := os.WriteFile(EndpointPath(home), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write("new")
	removeEndpoint(home, "old")
	if e, err := ReadEndpoint(home); err != nil || e.Token != "new" {
		t.Fatalf("the newer daemon's file is gone or changed: %+v, %v", e, err)
	}

	removeEndpoint(home, "new")
	if _, err := os.Stat(EndpointPath(home)); !os.IsNotExist(err) {
		t.Fatalf("own file not removed: %v", err)
	}

	removeEndpoint(home, "new") // no file: nothing to do
}

// TestKeepCrashOutput: the crash log is created private and keeps what an
// earlier daemon wrote.
func TestKeepCrashOutput(t *testing.T) {
	home := t.TempDir()
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	if err := os.WriteFile(CrashLogPath(home), []byte("earlier report\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := KeepCrashOutput(home); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(CrashLogPath(home))
	if err != nil || !strings.HasPrefix(string(b), "earlier report\n") || !strings.Contains(string(b), "=== linkerd pid") {
		t.Fatalf("crash log: %q, %v", b, err)
	}
	if fi, _ := os.Stat(CrashLogPath(home)); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
}

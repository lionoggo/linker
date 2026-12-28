package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

// `core start --system-proxy` that started the core but not the system
// proxy, because macOS asks for an administrator, still succeeds (exit
// 0): the core runs. JSON carries the warning and system_proxy_reason;
// the human output adds the code and the suggestion.
func TestCoreStartSaysWhyTheSystemProxyIsOff(t *testing.T) {
	refused := api.Change{Applied: true, Summary: "core started on 127.0.0.1:7890", Warnings: []string{"system proxy: macOS lets only an administrator change the system proxy: networksetup -setwebproxy: macOS asks for an administrator"}, SystemProxyReason: api.ReasonSysProxyAdmin}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(refused)
	}))
	defer srv.Close()
	home := t.TempDir()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "fixture"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errs := mainOut("--home", home, "core", "start", "--system-proxy")
	if code != ExitOK {
		t.Fatalf("exit %d, stderr %s", code, errs)
	}
	var ch api.Change
	if err := json.Unmarshal([]byte(out), &ch); err != nil || ch.SystemProxyReason != api.ReasonSysProxyAdmin || len(ch.Warnings) != 1 {
		t.Fatalf("%v: %s", err, out)
	}

	var b strings.Builder
	humanChange(&b, refused)
	text := b.String()
	if !strings.Contains(text, "warning: system proxy: macOS lets only an administrator") || !strings.Contains(text, "["+api.ReasonSysProxyAdmin+"]") ||
		!strings.Contains(text, "  suggestion: turn on enhanced mode") {
		t.Fatalf("human output:\n%s", text)
	}
	// Any other warning reads as before.
	b.Reset()
	humanChange(&b, api.Change{Summary: "core started on 127.0.0.1:7890", Warnings: []string{"system proxy: no such service"}})
	if text := b.String(); strings.Contains(text, "suggestion") || strings.Contains(text, "[") {
		t.Fatalf("human output:\n%s", text)
	}
}

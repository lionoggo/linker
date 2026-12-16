package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

func TestNamedDNSCLIRejectsOldDaemon(t *testing.T) {
	var patches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/settings" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPatch {
			patches.Add(1)
			// An older daemon can ignore unknown fields yet return 200.
			_, _ = w.Write([]byte(`{"applied":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"dns_policy":[]}`)) // no profile_revision
	}))
	defer srv.Close()
	home := t.TempDir()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "fixture-auth"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"resolver-set", "--name", "work", "--url", "https://192.0.2.1", "--via", "REJECT", "--dry-run"},
		{"resolver-remove", "--name", "work"},
		{"policy-add", "--match", "work.test", "--resolver", "work"},
	} {
		var out, errs strings.Builder
		code := Main(append([]string{"--home", home, "dns"}, args...), strings.NewReader(""), &out, &errs)
		var problem api.Error
		if code != ExitUnsupported || json.Unmarshal([]byte(errs.String()), &problem) != nil || problem.Code != api.CodeUnsupported {
			t.Fatalf("dns %s was not refused on an old daemon (exit %d)", args[0], code)
		}
	}
	if patches.Load() != 0 {
		t.Fatal("named resolver commands wrote to an old daemon")
	}
	var out, errs strings.Builder
	if code := Main([]string{"--home", home, "dns", "policy-add", "--match", "office.test", "--server", "10.0.0.53"},
		strings.NewReader(""), &out, &errs); code != 0 || patches.Load() != 1 {
		t.Fatal("a legacy DNS policy no longer works with an old daemon")
	}
}

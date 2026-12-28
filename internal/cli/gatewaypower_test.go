package cli

import (
	"encoding/json"
	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGatewayPowerCLIRequest(t *testing.T) {
	var got api.GatewayPowerSet
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/lan/gateway/power" || r.Method != http.MethodPost {
			t.Errorf("request: %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(api.Change{DryRun: true})
	}))
	defer srv.Close()
	// Go through the public parser: omitted values must remain nil and
	// explicit false must survive JSON encoding, including dry-run.
	home := t.TempDir()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "fixture"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := mainOut("--home", home, "device", "gateway", "power", "--keep-awake", "false", "--dry-run")
	if code != ExitDryRun || got.KeepAwake == nil || *got.KeepAwake || got.KeepLidAwake != nil || !got.DryRun {
		t.Fatalf("request: %+v code=%d %s", got, code, errs)
	}
}

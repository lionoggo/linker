//go:build darwin || linux

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/helper"
)

// #361: with the core in the Linker Helper, a rule list whose contents
// change must take effect without restarting Linker by hand. The Helper is
// the real one (it hands its core private copies of the files) and so is the
// core in it; only the TUN interface, which needs root, is left out.
func TestHelperCoreUsesUpdatedRuleList(t *testing.T) {
	dir, err := os.MkdirTemp("", "lh") // short: a unix socket path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")

	var list atomic.Value
	list.Store("DOMAIN,127.0.0.1\nIP-CIDR,127.0.0.0/8\n")
	lists := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(list.Load().(string)))
	}))
	defer lists.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer site.Close()

	harnessConfig = func(cfg *daemon.Config) {
		prof := filepath.Join(cfg.Home, "profile.yaml")
		b, err := os.ReadFile(prof)
		if err != nil {
			t.Fatal(err)
		}
		b = append([]byte(fmt.Sprintf("rule_sets:\n  - {name: L, url: %q, format: list}\n", lists.URL)), b...)
		b = append(b[:len(b)-len("  - MATCH,Proxy\n")], "  - RULE-SET,L,REJECT\n  - MATCH,Proxy\n"...)
		if err := os.WriteFile(prof, b, 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- helper.Serve(ctx, helper.Options{Socket: sock, Dir: filepath.Join(dir, "state"), OwnerUID: os.Getuid(), OwnerHome: cfg.Home, Core: singbox.New()})
		}()
		t.Cleanup(func() { cancel(); <-done })
		h := remote.Dial(sock)
		for i := 0; h.Ping(ctx) != nil; i++ {
			if i > 200 {
				t.Fatal("the helper does not answer")
			}
			time.Sleep(10 * time.Millisecond)
		}
		// Enhanced mode turned off keeps the core in the Helper while it
		// runs (wantRemote): start from there, so no TUN is needed.
		d := dual.New(singbox.New(), h)
		if err := d.UseRemote(true); err != nil {
			t.Fatal(err)
		}
		if err := h.Start([]byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		cfg.Core = d
	}
	defer func() { harnessConfig = nil }()
	h := newHarness(t)
	if _, err := h.svc.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	update := func(reload string) {
		t.Helper()
		res, err := h.svc.UpdateRuleSets(context.Background(), api.RuleSetUpdate{})
		if err != nil || len(res.Results) != 1 || res.Results[0].Error != "" || res.Reload != reload {
			t.Fatalf("update: %+v %v, want reload %s", res, err, reload)
		}
	}
	update("reloaded") // the first copy
	if body, err := fetchVia(h.mixed, site.URL); err == nil {
		t.Fatalf("the list does not reject yet: %q", body)
	}
	update("none") // nothing new

	list.Store("DOMAIN,elsewhere.example\n")
	update("reloaded")
	if body, err := fetchVia(h.mixed, site.URL); err != nil || body != "ok" {
		t.Fatalf("the core still matches the old list: %q %v", body, err)
	}
	if !h.svc.Status().Running {
		t.Fatal("the core stopped")
	}
}

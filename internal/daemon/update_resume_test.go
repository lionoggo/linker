package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// V2EX #208: changing an app's route reloads the core, which dropped an
// update download going through Linker; the retry went directly (blocked
// or slow where Linker is needed) and started from byte 0. Now the
// download goes on through Linker, asking only for the rest.
func TestUpdateDownloadGoesOnThroughLinkerAfterAReload(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Setenv("APPIMAGE", "/opt/Linker.AppImage") // Linux updates itself only as an AppImage
	}
	asset := update.AssetName("v9.0.0", runtime.GOOS, runtime.GOARCH)
	if asset == "" {
		t.Skip("no app release for this system")
	}
	payload := bytes.Repeat([]byte("linker update "), 20000)
	sum := sha256.Sum256(payload)

	var s *Service
	var mu sync.Mutex
	var viaLinker []string // the Range header of each asset request through Linker
	var direct atomic.Int32
	origin := func(w http.ResponseWriter, r *http.Request, base string) {
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://example/r","body":"notes","assets":[` +
				`{"name":"` + asset + `","browser_download_url":"` + base + `/asset"},{"name":"SHA256SUMS","browser_download_url":"` + base + `/sums"}]}`))
		case "/sums":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n"))
		case "/asset":
			http.ServeContent(w, r, asset, time.Time{}, bytes.NewReader(payload))
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/asset" {
			direct.Add(1)
		}
		origin(w, r, "http://"+r.Host)
	}))
	defer srv.Close()
	// Linker's port: a forward proxy to the same origin. The first time the
	// asset is asked for, half goes out, then Linker reloads its core (as
	// a new app route does) and the connection drops.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/asset" {
			origin(w, r, "http://"+r.URL.Host)
			return
		}
		mu.Lock()
		viaLinker = append(viaLinker, r.Header.Get("Range"))
		first := len(viaLinker) == 1
		mu.Unlock()
		if !first {
			origin(w, r, "http://"+r.URL.Host)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		w.Write(payload[:len(payload)/2])
		w.(http.Flusher).Flush()
		if _, err := s.Start(api.StartRequest{}); err != nil {
			t.Errorf("reload: %v", err)
		}
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	defer proxy.Close()

	old := version.Version
	version.Version = "v0.3.0"
	defer func() { version.Version = old }()
	on := true
	home := t.TempDir()
	var err error
	s, err = New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: srv.Client(),
		UpdateAPI: srv.URL + "/latest", UpdateSums: srv.URL + "/fallback", InstallUpdate: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.Listen = strings.TrimPrefix(proxy.URL, "http://")
	ctx := context.Background()
	if i := s.UpdateInfo(ctx, true); !i.Newer {
		t.Fatalf("check: %+v", i)
	}
	info, err := s.DownloadUpdate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Downloaded {
		t.Fatalf("not downloaded: %+v", info)
	}
	got, err := os.ReadFile(s.update.downloaded)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded file differs (%v)", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"", "bytes=" + strconv.Itoa(len(payload)/2) + "-"}; !slices.Equal(viaLinker, want) {
		t.Fatalf("through Linker: %q, want %q", viaLinker, want)
	}
	if n := direct.Load(); n != 0 {
		t.Fatalf("went directly %d times", n)
	}
}

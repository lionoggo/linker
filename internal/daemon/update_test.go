package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

func TestUpdateCheckDownloadInstall(t *testing.T) {
	asset := update.AssetName("v9.0.0", runtime.GOOS, runtime.GOARCH)
	if asset == "" {
		asset = "Linker_v9.0.0_macos.dmg" // Linux: no app asset; the flow below checks that
	}
	payload := []byte("new linker")
	sum := sha256.Sum256(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://example/r","body":"- great things","published_at":"2026-12-01T00:00:00Z","assets":[` +
				`{"name":"` + asset + `","browser_download_url":"` + base + `/asset"},{"name":"SHA256SUMS","browser_download_url":"` + base + `/sums"}]}`))
		case "/asset":
			w.Write(payload)
		case "/sums":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n"))
		}
	}))
	defer srv.Close()
	old := version.Version
	version.Version = "v0.3.0"
	defer func() { version.Version = old }()

	var installed string
	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest",
		InstallUpdate: func(p string) error { installed = p; return nil }})
	if err != nil {
		t.Fatal(err)
	}
	info := s.UpdateInfo(context.Background(), true)
	if !info.Newer || info.Latest != "v9.0.0" || info.Notes != "- great things" || info.Error != "" {
		t.Fatalf("check: %+v", info)
	}
	if update.AssetName("v9.0.0", runtime.GOOS, runtime.GOARCH) == "" {
		// This system has no app release: nothing to download.
		if _, err := s.DownloadUpdate(context.Background()); err == nil {
			t.Fatal("download on a system without an app asset")
		}
		return
	}
	if !info.CanInstall || info.Asset != asset {
		t.Fatalf("asset: %+v", info)
	}
	got, err := s.InstallUpdate(context.Background())
	if err != nil || !got.Downloaded || installed == "" {
		t.Fatalf("install: %+v %v (installed %q)", got, err, installed)
	}

	// A preview build does not update itself.
	p, _ := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest", NoUpdates: "preview build"})
	if i := p.UpdateInfo(context.Background(), true); i.Disabled == "" || i.Latest != "" {
		t.Fatalf("preview: %+v", i)
	}
}

// A download reports its progress, can be cancelled (not a failure, no
// partial file left), and a failed one says why with a reason code.
func TestUpdateDownloadProgressCancelAndFailures(t *testing.T) {
	t.Setenv("APPIMAGE", "/opt/Linker.AppImage") // Linux updates itself only as an AppImage
	asset := update.AssetName("v9.0.0", runtime.GOOS, runtime.GOARCH)
	if asset == "" {
		t.Skip("no app release for this system")
	}
	payload := bytes.Repeat([]byte("linker"), 20000)
	sum := sha256.Sum256(payload)
	var mode atomic.Value
	mode.Store("slow")
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://example/r","body":"notes","assets":[` +
				`{"name":"` + asset + `","browser_download_url":"` + base + `/asset"},{"name":"SHA256SUMS","browser_download_url":"` + base + `/sums"}]}`))
		case "/sums":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n"))
		case "/asset":
			switch mode.Load() {
			case "500":
				http.Error(w, "boom", http.StatusInternalServerError)
			case "bad":
				w.Write([]byte("not the release"))
			default: // half now, the rest once released
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				w.Write(payload[:len(payload)/2])
				w.(http.Flusher).Flush()
				select {
				case <-release:
					w.Write(payload[len(payload)/2:])
				case <-r.Context().Done():
				}
			}
		}
	}))
	defer srv.Close()
	old := version.Version
	version.Version = "v0.3.0"
	defer func() { version.Version = old }()
	var on bool
	home := t.TempDir()
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest", InstallUpdate: func(string) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	s.UpdateInfo(ctx, true)

	// waitHalf starts a download and waits until half of it is in.
	waitHalf := func() chan error {
		t.Helper()
		done := make(chan error, 1)
		go func() { _, err := s.DownloadUpdate(ctx); done <- err }()
		deadline := time.Now().Add(5 * time.Second)
		for {
			i := s.UpdateInfo(ctx, false)
			if i.Downloading && i.Progress != nil && i.Progress.Total == int64(len(payload)) && i.Progress.Done == int64(len(payload)/2) {
				return done
			}
			if time.Now().After(deadline) {
				t.Fatalf("no progress: %+v", i)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Cancelled: not a failure, nothing left behind.
	done := waitHalf()
	if _, err := s.DownloadUpdate(ctx); err == nil {
		t.Fatal("a second download started")
	}
	i := s.CancelUpdateDownload(ctx)
	if i.Downloading || i.Downloaded || i.DownloadError != "" || i.Progress != nil {
		t.Fatalf("after cancel: %+v", i)
	}
	if err := <-done; err == nil {
		t.Fatal("a cancelled download reported success")
	}
	if parts, _ := filepath.Glob(filepath.Join(home, "updates", "*.part")); len(parts) != 0 {
		t.Fatalf("partial files left: %v", parts)
	}

	// Failures say why.
	for m, code := range map[string]string{"500": api.ReasonUpdateServer, "bad": api.ReasonUpdateChecksum} {
		mode.Store(m)
		if _, err := s.DownloadUpdate(ctx); err == nil {
			t.Fatalf("%s: no error", m)
		}
		if i := s.UpdateInfo(ctx, false); i.DownloadErrorCode != code || i.DownloadError == "" || i.Downloading {
			t.Fatalf("%s: %+v", m, i)
		}
	}

	// A later download clears the failure and finishes.
	mode.Store("slow")
	done = waitHalf()
	if i := s.UpdateInfo(ctx, false); i.DownloadError != "" {
		t.Fatalf("old failure kept while downloading: %+v", i)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if i := s.UpdateInfo(ctx, false); !i.Downloaded || i.Downloading || i.DownloadError != "" {
		t.Fatalf("finished: %+v", i)
	}
	// Cancelling with nothing under way is harmless.
	if i := s.CancelUpdateDownload(ctx); !i.Downloaded {
		t.Fatalf("cancel after: %+v", i)
	}
}

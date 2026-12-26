package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest", UpdateSums: srv.URL + "/fallback",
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
	p, _ := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest", UpdateSums: srv.URL + "/fallback", NoUpdates: "preview build"})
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
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/latest", UpdateSums: srv.URL + "/fallback", InstallUpdate: func(string) error { return nil }})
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

// With update reminders off Linker looks for releases only when asked
// (force) and announces nothing; the dismissed release is kept on this
// computer, across restarts.
func TestUpdateReminders(t *testing.T) {
	var asks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://example/r","body":"notes","published_at":"2026-12-01T00:00:00Z","assets":[]}`))
	}))
	defer srv.Close()
	old := version.Version
	version.Version = "v0.3.0"
	defer func() { version.Version = old }()
	home := t.TempDir()
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL, UpdateSums: srv.URL + "/fallback"})
	if err != nil {
		t.Fatal(err)
	}
	announced := func() int {
		n := 0
		for _, e := range s.Events(100).Events {
			if e.Code == api.EvUpdateAvailable {
				n++
			}
		}
		return n
	}
	if !*s.Settings().UpdateReminders {
		t.Fatal("reminders are off by default")
	}
	off := false
	if _, err := s.PatchSettings(api.SettingsPatch{UpdateReminders: &off}); err != nil {
		t.Fatal(err)
	}
	info := s.UpdateInfo(context.Background(), false)
	if asks.Load() != 0 || info.Reminders || info.Latest != "" {
		t.Fatalf("reminders off: asked %d times, %+v", asks.Load(), info)
	}
	// Asked for (the Check button): it looks, says what it found, and
	// announces nothing.
	info = s.UpdateInfo(context.Background(), true)
	if asks.Load() != 1 || !info.Newer || info.Latest != "v9.0.0" || announced() != 0 {
		t.Fatalf("forced check with reminders off: asked %d, %+v, announced %d", asks.Load(), info, announced())
	}
	// Dismissed: kept, and a dry run changes nothing.
	if i, err := s.DismissUpdate(context.Background(), api.UpdateDismiss{Version: "v9.0.0", DryRun: true}); err != nil || i.Dismissed != "v9.0.0" {
		t.Fatalf("dry run: %+v %v", i, err)
	}
	if i := s.UpdateInfo(context.Background(), false); i.Dismissed != "" {
		t.Fatalf("a dry run dismissed: %+v", i)
	}
	if _, err := s.DismissUpdate(context.Background(), api.UpdateDismiss{Version: "v9.0.0"}); err != nil {
		t.Fatal(err)
	}
	s.Shutdown()
	s2, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL, UpdateSums: srv.URL + "/fallback"})
	if err != nil {
		t.Fatal(err)
	}
	if i := s2.UpdateInfo(context.Background(), false); i.Reminders || i.Dismissed != "v9.0.0" || *s2.Settings().UpdateReminders {
		t.Fatalf("after a restart: %+v", i)
	}
	// On again: it looks by itself and announces a new release.
	yes := true
	if _, err := s2.PatchSettings(api.SettingsPatch{UpdateReminders: &yes}); err != nil {
		t.Fatal(err)
	}
	before := asks.Load()
	if i := s2.UpdateInfo(context.Background(), false); !i.Reminders || asks.Load() != before+1 || !i.Newer {
		t.Fatalf("reminders on: asked %d, %+v", asks.Load()-before, i)
	}
	n := 0
	for _, e := range s2.Events(100).Events {
		if e.Code == api.EvUpdateAvailable {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("announced %d times", n)
	}
}

// A build that does not update itself says why, asks nobody for releases
// (not even when told to check, or when its window opens), announces none
// and installs none.
func TestNoSelfUpdateAsksNobody(t *testing.T) {
	var asked atomic.Int32
	count := asnTransport(func(*http.Request) (*http.Response, error) {
		asked.Add(1)
		return nil, errors.New("no network in this test")
	})
	on := true
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: count},
		UpdateAPI: "http://releases.invalid/latest", UpdateSums: "http://releases.invalid/sums", NoUpdates: version.NoSelfUpdate})
	if err != nil {
		t.Fatal(err)
	}
	for _, force := range []bool{false, true} {
		if i := s.UpdateInfo(t.Context(), force); i.Disabled != version.NoSelfUpdate || i.Error != "" || i.Newer || i.CanInstall || !i.CheckedAt.IsZero() {
			t.Fatalf("force %t: %+v", force, i)
		}
	}
	s.CheckUpdateOnShow()
	s.UpdateLoop(t.Context()) // returns at once
	if _, err := s.DownloadUpdate(t.Context()); err == nil {
		t.Fatal("a download was started")
	}
	if _, err := s.InstallUpdate(t.Context()); err == nil {
		t.Fatal("an install was started")
	}
	s.bg.wg.Wait()
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d requests for releases", n)
	}
	for _, e := range s.Events(0).Events {
		if e.Code == api.EvUpdateAvailable {
			t.Fatalf("announced: %+v", e)
		}
	}
}

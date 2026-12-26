package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// releaseAPI is a fake GitHub release API whose latest release can change
// (tag) or fail (down), serving each release's file and SHA256SUMS.
type releaseAPI struct {
	srv   *httptest.Server
	tag   atomic.Value
	down  atomic.Bool
	asks  atomic.Int32
	files atomic.Int32 // release files downloaded
}

func newReleaseAPI(t *testing.T, tag string) *releaseAPI {
	t.Helper()
	a := &releaseAPI{}
	a.tag.Store(tag)
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch {
		case r.URL.Path == "/latest":
			a.asks.Add(1)
			if a.down.Load() {
				http.Error(w, "rate limited", http.StatusForbidden)
				return
			}
			tag := a.tag.Load().(string)
			asset := update.AssetName(tag, runtime.GOOS, runtime.GOARCH)
			w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://example/r","body":"notes","assets":[` +
				`{"name":"` + asset + `","browser_download_url":"` + base + `/asset/` + tag + `"},` +
				`{"name":"SHA256SUMS","browser_download_url":"` + base + `/sums/` + tag + `"}]}`))
		case strings.HasPrefix(r.URL.Path, "/asset/"):
			a.files.Add(1)
			w.Write(releaseFile(strings.TrimPrefix(r.URL.Path, "/asset/")))
		case strings.HasPrefix(r.URL.Path, "/sums/"):
			tag := strings.TrimPrefix(r.URL.Path, "/sums/")
			sum := sha256.Sum256(releaseFile(tag))
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + update.AssetName(tag, runtime.GOOS, runtime.GOARCH) + "\n"))
		}
	}))
	t.Cleanup(a.srv.Close)
	return a
}

func releaseFile(tag string) []byte { return []byte("linker " + tag) }

// updateService is a daemon at version v0.3.30 that updates from a.
func updateService(t *testing.T, a *releaseAPI, install func(string) error) (*Service, string) {
	t.Helper()
	t.Setenv("APPIMAGE", "/opt/Linker.AppImage") // Linux updates itself only as an AppImage
	if update.AssetName("v0.3.38", runtime.GOOS, runtime.GOARCH) == "" {
		t.Skip("no app release for this system")
	}
	old := version.Version
	version.Version = "v0.3.30"
	t.Cleanup(func() { version.Version = old })
	home := t.TempDir()
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: a.srv.URL + "/latest", UpdateSums: a.srv.URL + "/fallback", InstallUpdate: install})
	if err != nil {
		t.Fatal(err)
	}
	return s, home
}

// age makes the last check look older than it is.
func (s *Service) ageUpdateCheck(d time.Duration) {
	s.update.mu.Lock()
	defer s.update.mu.Unlock()
	s.update.checked = s.update.checked.Add(-d)
	s.update.okAt = s.update.okAt.Add(-d)
}

func downloadedName(s *Service) string {
	s.update.mu.Lock()
	defer s.update.mu.Unlock()
	return filepath.Base(s.update.downloaded)
}

// A download asks GitHub again and gets the release out now, not the one a
// check found hours ago; within a minute of a good answer it does not ask.
func TestUpdateDownloadUsesTheLatestRelease(t *testing.T) {
	a := newReleaseAPI(t, "v0.3.35")
	s, _ := updateService(t, a, nil)
	ctx := context.Background()
	if i := s.UpdateInfo(ctx, true); i.Latest != "v0.3.35" {
		t.Fatalf("check: %+v", i)
	}
	// Just checked: the download uses that answer.
	before := a.asks.Load()
	a.tag.Store("v0.3.38")
	if i, err := s.DownloadUpdate(ctx); err != nil || i.Latest != "v0.3.35" || a.asks.Load() != before {
		t.Fatalf("fresh check asked again (%d) or failed: %+v %v", a.asks.Load()-before, i, err)
	}
	// An hour on, v0.3.38 is out: the download gets it.
	s.ageUpdateCheck(time.Hour)
	i, err := s.DownloadUpdate(ctx)
	want := update.AssetName("v0.3.38", runtime.GOOS, runtime.GOARCH)
	if err != nil || i.Latest != "v0.3.38" || !i.Downloaded || downloadedName(s) != want {
		t.Fatalf("download: %+v %v (file %s)", i, err, downloadedName(s))
	}
	// The v0.3.35 file is gone.
	left, _ := filepath.Glob(filepath.Join(s.updatesDir(), "Linker_*"))
	if len(left) != 1 || filepath.Base(left[0]) != want {
		t.Fatalf("updates folder: %v", left)
	}
}

// When GitHub cannot be reached, the download uses the release known before.
func TestUpdateDownloadFallsBackToTheKnownRelease(t *testing.T) {
	a := newReleaseAPI(t, "v0.3.35")
	s, _ := updateService(t, a, nil)
	ctx := context.Background()
	s.UpdateInfo(ctx, true)
	s.ageUpdateCheck(time.Hour)
	a.down.Store(true)
	before := a.asks.Load()
	i, err := s.DownloadUpdate(ctx)
	if err != nil || a.asks.Load() != before+1 || i.Latest != "v0.3.35" || !i.Downloaded || i.Error == "" ||
		downloadedName(s) != update.AssetName("v0.3.35", runtime.GOOS, runtime.GOARCH) {
		t.Fatalf("download with GitHub down: %+v %v (asked %d)", i, err, a.asks.Load()-before)
	}
	// With no release known at all it says GitHub could not be reached.
	s2, _ := updateService(t, a, nil)
	if _, err := s2.DownloadUpdate(ctx); err == nil || !strings.Contains(err.Error(), "could not look for releases") {
		t.Fatalf("nothing known: %v", err)
	}
}

// Installing a file downloaded before a newer release came out downloads
// the newer one first and installs that.
func TestUpdateInstallReplacesAStaleDownload(t *testing.T) {
	a := newReleaseAPI(t, "v0.3.35")
	var installed string
	s, _ := updateService(t, a, func(p string) error { installed = p; return nil })
	ctx := context.Background()
	if _, err := s.DownloadUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(s.updatesDir(), update.AssetName("v0.3.35", runtime.GOOS, runtime.GOARCH))
	if _, err := os.Stat(old); err != nil {
		t.Fatal(err)
	}
	a.tag.Store("v0.3.38")
	s.ageUpdateCheck(time.Hour)
	files := a.files.Load()
	i, err := s.InstallUpdate(ctx)
	if err != nil || i.Latest != "v0.3.38" || filepath.Base(installed) != update.AssetName("v0.3.38", runtime.GOOS, runtime.GOARCH) || a.files.Load() != files+1 {
		t.Fatalf("install: %+v %v (installed %s)", i, err, installed)
	}
	if b, _ := os.ReadFile(installed); string(b) != string(releaseFile("v0.3.38")) {
		t.Fatalf("installed file holds %q", b)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the stale download is still there: %v", err)
	}
}

// Showing the window looks for releases at most every updateOnShow, not
// before the first check, and not with reminders off.
func TestCheckUpdateOnShow(t *testing.T) {
	a := newReleaseAPI(t, "v0.3.35")
	s, _ := updateService(t, a, nil)
	ctx := context.Background()
	waitAsks := func(n int32) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); a.asks.Load() < n && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond) // and no more than n
		if got := a.asks.Load(); got != n {
			t.Fatalf("asked %d times, want %d", got, n)
		}
	}
	s.CheckUpdateOnShow() // before UpdateLoop's first check
	waitAsks(0)
	s.UpdateInfo(ctx, true)
	s.CheckUpdateOnShow() // just checked
	waitAsks(1)
	s.ageUpdateCheck(11 * time.Minute)
	s.CheckUpdateOnShow()
	s.CheckUpdateOnShow() // shown and focused at once: one check
	waitAsks(2)
	if i := s.UpdateInfo(ctx, false); i.Latest != "v0.3.35" {
		t.Fatalf("after: %+v", i)
	}
	s.mu.Lock()
	s.st.NoUpdateReminders = true
	s.mu.Unlock()
	s.ageUpdateCheck(time.Hour)
	s.update.mu.Lock()
	s.update.showAt = time.Time{}
	s.update.mu.Unlock()
	s.CheckUpdateOnShow()
	waitAsks(2)
}

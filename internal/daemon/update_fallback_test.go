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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

func TestUpdateCheckErrorKindAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		code       int
	}{
		{"rate limit", "rate_limited", 403},
		{"429", "rate_limited", 429},
		{"server failure", "failed", 503},
		{"bad JSON", "failed", 200},
		{"network failure with HTTP fallback failure", "failed", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var recovered atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/sums" {
					http.Error(w, "fallback also failed", 502)
					return
				}
				if recovered.Load() {
					w.Write([]byte(`{"tag_name":"v9.0.0","assets":[]}`))
					return
				}
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.WriteHeader(tc.code)
				w.Write([]byte("fixture failure"))
			}))
			defer srv.Close()
			apiURL := srv.URL + "/api"
			if tc.code == 0 {
				closed := httptest.NewServer(http.NotFoundHandler())
				closed.Close()
				apiURL = closed.URL
			}
			var on bool
			s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: apiURL, UpdateSums: srv.URL + "/sums"})
			if err != nil {
				t.Fatal(err)
			}
			i := s.UpdateInfo(context.Background(), true)
			if i.Error == "" || i.ErrorKind != tc.kind || i.Latest != "" {
				t.Fatalf("failed check: %+v", i)
			}
			recovered.Store(true)
			s.updateAPI = srv.URL + "/api"
			i = s.UpdateInfo(context.Background(), true)
			if i.Error != "" || i.ErrorKind != "" || i.Latest != "v9.0.0" {
				t.Fatalf("recovered check: %+v", i)
			}
		})
	}
}

func TestUpdateManifestUnknownSizeDownloadAndInstall(t *testing.T) {
	t.Setenv("APPIMAGE", "/fixture/Linker.AppImage")
	asset := update.AssetName("v9.0.0", runtime.GOOS, runtime.GOARCH)
	if asset == "" {
		t.Skip("no app asset")
	}
	old := version.Version
	version.Version = "v0.1.0"
	t.Cleanup(func() { version.Version = old })
	payload := bytes.Repeat([]byte("fixture update"), 2000)
	sum := sha256.Sum256(payload)
	release := make(chan struct{})
	var releaseOnce sync.Once
	var tampered atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, "quota exhausted", 403)
		case "/sums":
			w.Write([]byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n"))
		case "/asset":
			p := payload
			if tampered.Load() {
				p = bytes.Repeat([]byte("wrong update"), 2000)
			}
			// Flush before writing so net/http uses chunked encoding.
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			w.Write(p[:1024])
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Write(p[1024:])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer releaseOnce.Do(func() { close(release) })
	var installed int
	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, UpdateAPI: srv.URL + "/api", UpdateSums: srv.URL + "/sums", InstallUpdate: func(path string) error {
		b, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, payload) {
			t.Fatalf("installer got unverified content: %v", err)
		}
		installed++
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	i := s.UpdateInfo(ctx, true)
	if i.Error != "" || i.ErrorKind != "" || i.Notes != "" || !i.Published.IsZero() || i.Latest != "v9.0.0" || !i.CanInstall || i.URL != "https://github.com/chenhg5/linker/releases/tag/v9.0.0" {
		t.Fatalf("fallback metadata: %+v", i)
	}
	// Metadata URL construction is checked in update's tests. Keep every
	// download local here, without altering the unknown size or checksum.
	s.update.mu.Lock()
	s.update.rel.Assets["SHA256SUMS"] = srv.URL + "/sums"
	s.update.rel.Assets[asset] = srv.URL + "/asset"
	s.update.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := s.DownloadUpdate(ctx); done <- err }()
	seen := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		i = s.UpdateInfo(ctx, false)
		if i.Downloading && i.Progress != nil && i.Progress.Done > 0 {
			if i.Progress.Total != 0 {
				t.Fatalf("unknown total became %d", i.Progress.Total)
			}
			seen = true
			break
		}
	}
	releaseOnce.Do(func() { close(release) })
	if err := <-done; err != nil || !seen {
		t.Fatalf("download/progress: %v, observed=%v", err, seen)
	}
	if i, err = s.InstallUpdate(ctx); err != nil || installed != 1 || !i.Downloaded {
		t.Fatalf("install: %+v %v, callbacks=%d", i, err, installed)
	}
	// Falling back for metadata must not bypass checksum verification.
	tampered.Store(true)
	s.update.mu.Lock()
	s.update.downloaded = ""
	s.update.mu.Unlock()
	i, err = s.InstallUpdate(ctx)
	if err == nil || installed != 1 || i.DownloadErrorCode != api.ReasonUpdateChecksum {
		t.Fatalf("tampered fallback installed: %+v %v, callbacks=%d", i, err, installed)
	}
}

// A stuck route gets only its own budget, for both metadata sources.
func TestUpdateCheckHangingProxyStillTriesDirect(t *testing.T) {
	for _, manifest := range []bool{false, true} {
		t.Run(map[bool]string{false: "API", true: "manifest"}[manifest], func(t *testing.T) {
			var proxyCalls, directCalls atomic.Int32
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proxyCalls.Add(1)
				<-r.Context().Done()
			}))
			defer proxy.Close()
			direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				directCalls.Add(1)
				if r.URL.Path == "/api" {
					if manifest {
						w.Header().Set("X-RateLimit-Remaining", "0")
						w.WriteHeader(403)
						return
					}
					w.Write([]byte(`{"tag_name":"v9.0.0","assets":[]}`))
					return
				}
				w.Write([]byte(strings.Repeat("a", 64) + "  Linker_v9.0.0_macos.dmg\n"))
			}))
			defer direct.Close()
			on := true
			s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: direct.Client(), UpdateAPI: direct.URL + "/api", UpdateSums: direct.URL + "/sums"})
			if err != nil {
				t.Fatal(err)
			}
			s.prof.Listen = strings.TrimPrefix(proxy.URL, "http://")
			s.updateAttemptTimeout = 100 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			start := time.Now()
			info := s.UpdateInfo(ctx, false) // Also cover the automatic, non-forced check.
			want := int32(1)
			if manifest {
				want = 2
			}
			if info.Error != "" || info.Latest != "v9.0.0" || proxyCalls.Load() != want || directCalls.Load() != want || time.Since(start) > time.Second {
				t.Fatalf("check after hanging route: %+v, proxy=%d direct=%d elapsed=%v", info, proxyCalls.Load(), directCalls.Load(), time.Since(start))
			}
		})
	}
}

func TestUpdateCheckRecordsEveryWayAndPrefersRateLimit(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(403)
		} else {
			w.WriteHeader(503)
		}
	}))
	defer direct.Close()
	on := true
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: direct.Client(), UpdateAPI: direct.URL + "/api?token=never-show", UpdateSums: direct.URL + "/sums?token=never-show"})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.Listen = strings.TrimPrefix(proxy.URL, "http://")
	s.updateAttemptTimeout = 100 * time.Millisecond
	info := s.UpdateInfo(context.Background(), true)
	want := "GitHub API: via Linker: timeout; direct: HTTP 403 rate limit; github.com: via Linker: timeout; direct: HTTP 503"
	if info.ErrorKind != "rate_limited" || info.Error != want {
		t.Fatalf("failure details: %+v", info)
	}
}

func TestUpdateCheckKeepsRateLimitBeforeInvalidDirectResponse(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(429) }))
	defer proxy.Close()
	direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("not release metadata")) }))
	defer direct.Close()
	on := true
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, HTTPClient: direct.Client(), UpdateAPI: direct.URL + "/api", UpdateSums: direct.URL + "/sums"})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.Listen = strings.TrimPrefix(proxy.URL, "http://")
	info := s.UpdateInfo(context.Background(), true)
	if info.ErrorKind != "rate_limited" || strings.Count(info.Error, "via Linker: HTTP 429 rate limit") != 2 || !strings.Contains(info.Error, "direct: invalid response") || !strings.Contains(info.Error, "direct: SHA256SUMS has no release tag") {
		t.Fatalf("lost earlier route error: %+v", info)
	}
}

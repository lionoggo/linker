package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		cur, latest string
		want        bool
	}{
		{"v0.2.0", "v0.3.0", true},
		{"v0.3.0", "v0.3.0", false},
		{"v0.3.1", "v0.3.0", false},
		{"v0.9.9", "v1.0.0", true},
		{"v0.2.0-3-gabcdef", "v0.3.0", true},
		{"v0.3.0-2-gabcdef", "v0.3.0", false},
		{"3b9eb8f", "v0.3.0", false}, // development build
		{"dev", "v9.0.0", false},
		{"v0.3.0", "garbage", false},
	}
	for _, c := range cases {
		if got := Newer(c.cur, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.cur, c.latest, got)
		}
	}
}

func TestAssetName(t *testing.T) {
	if n := AssetName("v0.3.0", "darwin", "arm64"); n != "Linker_v0.3.0_macos.dmg" {
		t.Fatal(n)
	}
	if n := AssetName("v0.3.0", "windows", "arm64"); n != "Linker_v0.3.0_windows_arm64.exe" {
		t.Fatal(n)
	}
	if n := AssetName("v0.3.0", "windows", "amd64"); n != "Linker_v0.3.0_windows_amd64.exe" {
		t.Fatal(n)
	}
	t.Setenv("APPIMAGE", "")
	if n := AssetName("v0.3.0", "linux", "amd64"); n != "" {
		t.Fatalf(".deb install: %s", n)
	}
	t.Setenv("APPIMAGE", "/home/me/Applications/Linker.AppImage")
	if n := AssetName("v0.3.0", "linux", "arm64"); n != "Linker_v0.3.0_linux_arm64.AppImage" {
		t.Fatal(n)
	}
}

func TestLatestChecksumDownload(t *testing.T) {
	payload := []byte("pretend this is a dmg")
	sum := sha256.Sum256(payload)
	sums := hex.EncodeToString(sum[:]) + "  Linker_v0.3.0_macos.dmg\n" + "00  other\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			w.Write([]byte(`{"tag_name":"v0.3.0","html_url":"https://example/r","body":"notes","published_at":"2026-12-01T00:00:00Z",
				"assets":[{"name":"Linker_v0.3.0_macos.dmg","browser_download_url":"` + "http://" + r.Host + `/dmg"},
				          {"name":"SHA256SUMS","browser_download_url":"` + "http://" + r.Host + `/sums"}]}`))
		case "/dmg":
			w.Write(payload)
		case "/sums":
			w.Write([]byte(sums))
		case "/bad":
			w.Write([]byte("tampered"))
		}
	}))
	defer srv.Close()
	get := func(ctx context.Context, u string) ([]byte, error) {
		resp, err := http.Get(u)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b := make([]byte, 0, 4096)
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			b = append(b, buf[:n]...)
			if err != nil {
				break
			}
		}
		return b, nil
	}
	r, err := Latest(context.Background(), get, srv.URL+"/latest")
	if err != nil || r.Tag != "v0.3.0" || r.Notes != "notes" || len(r.Assets) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	s, _ := get(context.Background(), r.Assets["SHA256SUMS"])
	want, err := Checksum(s, "Linker_v0.3.0_macos.dmg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Checksum(s, "missing"); err == nil {
		t.Fatal("missing file found")
	}
	dir := t.TempDir()
	p, err := Download(context.Background(), http.DefaultClient, r.Assets["Linker_v0.3.0_macos.dmg"], dir, "Linker_v0.3.0_macos.dmg", want)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != string(payload) {
		t.Fatal("content")
	}
	// A file that does not match its checksum is refused and removed.
	if _, err := Download(context.Background(), http.DefaultClient, srv.URL+"/bad", dir, "bad.dmg", want); err == nil {
		t.Fatal("tampered download accepted")
	}
	if _, err := os.Stat(dir + "/bad.dmg"); !os.IsNotExist(err) {
		t.Fatal("tampered file left behind")
	}
}

// The release's asset sizes are kept, so download progress has a total
// before (or without) the server's Content-Length.
func TestLatestKeepsAssetSizes(t *testing.T) {
	body := []byte(`{"tag_name":"v0.3.0","html_url":"https://example/r","published_at":"2026-12-01T00:00:00Z",
		"assets":[{"name":"Linker_v0.3.0_macos.dmg","browser_download_url":"https://example/dmg","size":45600000},
		          {"name":"SHA256SUMS","browser_download_url":"https://example/sums"}]}`)
	r, err := Latest(context.Background(), func(context.Context, string) ([]byte, error) { return body, nil }, "x")
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Sizes["Linker_v0.3.0_macos.dmg"]; got != 45600000 {
		t.Fatalf("size = %d", got)
	}
	if _, ok := r.Sizes["SHA256SUMS"]; ok {
		t.Fatal("an asset without a size should have no entry")
	}
}

// A server that stops sending is given up on after StallTimeout, not
// waited on until the client's timeout.
func TestDownloadGivesUpOnStall(t *testing.T) {
	old := StallTimeout
	StallTimeout = 200 * time.Millisecond
	defer func() { StallTimeout = old }()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	start := time.Now()
	_, err := Download(context.Background(), srv.Client(), srv.URL, t.TempDir(), "f", "00")
	if err == nil || !strings.Contains(err.Error(), "stopped sending") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

// A download cut short keeps its part, and the next one asks only for the
// rest (V2EX #208: Linker reloading its core dropped an update download
// through it, and the retry started from byte 0).
func TestDownloadResumesAfterACut(t *testing.T) {
	payload := bytes.Repeat([]byte("linker update "), 5000)
	sum := sha256.Sum256(payload)
	want := hex.EncodeToString(sum[:])
	var cut atomic.Bool
	cut.Store(true)
	var ranges []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		mu.Unlock()
		if cut.Load() {
			// Half, then the connection drops (a reloaded core).
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.Write(payload[:len(payload)/2])
			w.(http.Flusher).Flush()
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(payload))
	}))
	defer srv.Close()
	dir := t.TempDir()
	if _, err := Download(context.Background(), srv.Client(), srv.URL, dir, "f", want); err == nil {
		t.Fatal("a cut download succeeded")
	}
	part, err := os.ReadFile(filepath.Join(dir, "f.part"))
	if err != nil || len(part) != len(payload)/2 {
		t.Fatalf("part kept: %d bytes, %v", len(part), err)
	}

	cut.Store(false)
	var first, last, total int64 = -1, 0, 0
	path, err := DownloadProgress(context.Background(), srv.Client(), srv.URL, dir, "f", want, func(done, tot int64) {
		if first < 0 {
			first = done
		}
		last, total = done, tot
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, payload) {
		t.Fatal("resumed file differs")
	}
	if want := []string{"", "bytes=" + strconv.Itoa(len(payload)/2) + "-"}; !slices.Equal(ranges, want) {
		t.Fatalf("ranges asked: %q, want %q", ranges, want)
	}
	if first != int64(len(payload)/2) || last != int64(len(payload)) || total != int64(len(payload)) {
		t.Fatalf("progress from %d to %d of %d", first, last, total)
	}
	if _, err := os.Stat(filepath.Join(dir, "f.part")); !os.IsNotExist(err) {
		t.Fatal("part left after success")
	}
}

// A kept part that is not of this file (or a server that ignores Range)
// still ends in the right file: the checksum decides, and a mismatch after
// resuming fetches the whole file once more.
func TestDownloadResumeFallsBackToTheWholeFile(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789"), 3000)
	sum := sha256.Sum256(payload)
	want := hex.EncodeToString(sum[:])
	for _, tc := range []struct {
		name      string
		honour    bool
		part      []byte
		wantAsked int
	}{
		{"wrong part, Range honoured", true, bytes.Repeat([]byte("x"), 1000), 2},
		{"Range ignored", false, payload[:1000], 1},
		{"part is the whole file", true, payload, 1},
		{"part longer than the file", true, append(append([]byte{}, payload...), "junk"...), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				if !tc.honour {
					r.Header.Del("Range")
				}
				http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(payload))
			}))
			defer srv.Close()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "f.part"), tc.part, 0o600); err != nil {
				t.Fatal(err)
			}
			path, err := Download(context.Background(), srv.Client(), srv.URL, dir, "f", want)
			if err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(path); !bytes.Equal(got, payload) {
				t.Fatal("wrong file")
			}
			if n := int(asked.Load()); n != tc.wantAsked {
				t.Fatalf("asked %d times, want %d", n, tc.wantAsked)
			}
		})
	}
}

// Cancelling leaves nothing to resume; parts of other files are cleared
// when a download starts.
func TestDownloadCancelRemovesThePart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte("some"))
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	}))
	defer srv.Close()
	dir := t.TempDir()
	old := filepath.Join(dir, "Linker_v0.1.0.dmg.part")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Download(ctx, srv.Client(), srv.URL, dir, "f", strings.Repeat("0", 64)); err == nil {
		t.Fatal("a cancelled download succeeded")
	}
	if parts, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(parts) != 0 {
		t.Fatalf("parts left: %v", parts)
	}
}

// A Mac test build is published as a GitHub prerelease with a suffix
// (.github/workflows/prerelease-mac.yml): v0.7.14-tailnet.1 comes before
// v0.7.14, which is offered to it; git describe's builds come after.
func TestNewerPrereleaseTag(t *testing.T) {
	for _, c := range []struct {
		cur, latest string
		want        bool
	}{
		{"v0.7.14-tailnet.1", "v0.7.14", true},
		{"v0.7.14-tailnet.1", "v0.7.15", true},
		{"v0.7.14-tailnet.1", "v0.7.13", false},
		{"v0.7.14-tailnet.2", "v0.7.14-tailnet.1", false},
		{"v0.7.14-rc1", "v0.7.14", true},
		{"v0.7.14-3-gabcdef", "v0.7.14", false},       // made after the release
		{"v0.7.14-3-gabcdef-dirty", "v0.7.14", false}, // likewise
		{"v0.7.14", "v0.7.14", false},
		{"v0.7.5", "v0.7.14-tailnet.1", true}, // never asked: the updater skips prereleases
	} {
		if got := Newer(c.cur, c.latest); got != c.want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c.cur, c.latest, got, c.want)
		}
	}
	if n, ok := Parse("v0.7.14-tailnet.1"); !ok || n != [3]int{0, 7, 14} {
		t.Errorf("Parse(v0.7.14-tailnet.1) = %v, %v", n, ok)
	}
}

// The updater asks GitHub for /releases/latest, which never names a
// prerelease; should an answer be one anyway, it is refused.
func TestLatestRefusesPrerelease(t *testing.T) {
	get := func(context.Context, string) ([]byte, error) {
		return []byte(`{"tag_name":"v0.7.14-tailnet.1","prerelease":true,"assets":[]}`), nil
	}
	if r, err := latestAPI(context.Background(), get, "api"); err == nil {
		t.Fatalf("latestAPI took a prerelease: %+v", r)
	}
}

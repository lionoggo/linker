// Package update finds newer Linker releases on GitHub, picks the file for
// this computer, and downloads it with its checksum verified. Installing
// is the app's (see cmd/linker-app): it is different on every system.
package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultAPI is the latest-release endpoint of Linker's repository.
var DefaultAPI = "https://api.github.com/repos/chenhg5/linker/releases/latest"

// Release is the latest published release.
type Release struct {
	Tag       string            `json:"tag"`
	Name      string            `json:"name,omitempty"`
	Notes     string            `json:"notes,omitempty"`
	URL       string            `json:"url"`
	Published time.Time         `json:"published"`
	Assets    map[string]string `json:"-"` // file name -> download URL
}

// Getter fetches a URL (the daemon passes one that falls back to Linker's
// own proxy where GitHub is blocked).
type Getter func(ctx context.Context, url string) ([]byte, error)

// Latest reads the latest release.
func Latest(ctx context.Context, get Getter, api string) (*Release, error) {
	body, err := get(ctx, api)
	if err != nil {
		return nil, err
	}
	var gh struct {
		Tag       string    `json:"tag_name"`
		Name      string    `json:"name"`
		Body      string    `json:"body"`
		HTMLURL   string    `json:"html_url"`
		Published time.Time `json:"published_at"`
		Draft     bool      `json:"draft"`
		Pre       bool      `json:"prerelease"`
		Assets    []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &gh); err != nil {
		return nil, fmt.Errorf("release: %w", err)
	}
	if gh.Tag == "" || gh.Draft || gh.Pre {
		return nil, errors.New("no published release")
	}
	r := &Release{Tag: gh.Tag, Name: gh.Name, Notes: gh.Body, URL: gh.HTMLURL, Published: gh.Published, Assets: map[string]string{}}
	for _, a := range gh.Assets {
		r.Assets[a.Name] = a.URL
	}
	return r, nil
}

var semver = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)`)

// parse reads vX.Y.Z at the start of v (a build like v0.2.0-3-gabc counts
// as v0.2.0); ok is false for builds without one (a bare commit hash).
func parse(v string) (n [3]int, ok bool) {
	m := semver.FindStringSubmatch(v)
	if m == nil {
		return n, false
	}
	for i := 0; i < 3; i++ {
		n[i], _ = strconv.Atoi(m[i+1])
	}
	return n, true
}

// Newer reports whether latest is a newer release than current. A build
// with no version (a development build) is never told to update.
func Newer(current, latest string) bool {
	c, ok1 := parse(current)
	l, ok2 := parse(latest)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	// Same numbers: a build made after a release (v0.3.0-2-gabc) is ahead.
	return false
}

// AssetName is the app file for this system in release tag that Linker
// can install itself, or "" (a .deb install on Linux; other systems).
func AssetName(tag, goos, goarch string) string {
	switch goos {
	case "darwin":
		return "Linker_" + tag + "_macos.dmg"
	case "windows":
		if goarch == "arm64" {
			return "Linker_" + tag + "_windows_arm64.exe"
		}
		return "Linker_" + tag + "_windows_amd64.exe"
	case "linux":
		// Only an AppImage updates itself; a .deb is the package
		// manager's to update, so there is nothing for Linker to install.
		if os.Getenv("APPIMAGE") != "" && (goarch == "amd64" || goarch == "arm64") {
			return "Linker_" + tag + "_linux_" + goarch + ".AppImage"
		}
	}
	return ""
}

// Checksum finds name's SHA-256 in a SHA256SUMS file.
func Checksum(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s is not in SHA256SUMS: %w", name, ErrChecksum)
}

// ErrChecksum: a downloaded file does not match SHA256SUMS (or is not in
// it).
var ErrChecksum = errors.New("checksum mismatch")

// HTTPError is a download the server answered with an error status.
type HTTPError struct{ Status string }

func (e *HTTPError) Error() string { return "download: HTTP " + e.Status }

// Download saves url to dir/name, checking its SHA-256 against want; a
// file that does not match is removed. It returns the file's path.
func Download(ctx context.Context, client *http.Client, url, dir, name, want string) (string, error) {
	return DownloadProgress(ctx, client, url, dir, name, want, nil)
}

// DownloadProgress is Download telling progress how many bytes it has and
// how many there are (0 when the server does not say) as it goes.
func DownloadProgress(ctx context.Context, client *http.Client, url, dir, name, want string, progress func(done, total int64)) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", &HTTPError{Status: resp.Status}
	}
	path := filepath.Join(dir, name)
	tmp := path + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	var w io.Writer = io.MultiWriter(f, h)
	if progress != nil {
		total := max(resp.ContentLength, 0)
		progress(0, total)
		w = &counter{w: w, total: total, report: progress}
	}
	_, err = io.Copy(w, io.LimitReader(resp.Body, 512<<20))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(tmp)
		return "", fmt.Errorf("%s: checksum %s does not match SHA256SUMS (%s): %w", name, got[:12], want[:12], ErrChecksum)
	}
	return path, os.Rename(tmp, path)
}

// counter reports the bytes written through it.
type counter struct {
	w           io.Writer
	done, total int64
	report      func(done, total int64)
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.done += int64(n)
	c.report(c.done, c.total)
	return n, err
}

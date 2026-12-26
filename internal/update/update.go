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
	Sizes     map[string]int64  `json:"-"` // file name -> size in bytes, when GitHub says
}

// Getter fetches a URL (the daemon passes one that falls back to Linker's
// own proxy where GitHub is blocked).
type Getter func(ctx context.Context, url string) ([]byte, error)

func latestAPI(ctx context.Context, get Getter, api string) (*Release, error) {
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
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &gh); err != nil {
		return nil, fmt.Errorf("release: %w", err)
	}
	if gh.Tag == "" || gh.Draft || gh.Pre {
		return nil, errors.New("no published release")
	}
	r := &Release{Tag: gh.Tag, Name: gh.Name, Notes: gh.Body, URL: gh.HTMLURL, Published: gh.Published, Assets: map[string]string{}, Sizes: map[string]int64{}}
	for _, a := range gh.Assets {
		r.Assets[a.Name] = a.URL
		if a.Size > 0 {
			r.Sizes[a.Name] = a.Size
		}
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
		var err error
		n[i], err = strconv.Atoi(m[i+1])
		if err != nil {
			return n, false
		}
	}
	return n, true
}

// Parse reads the release numbers (major, minor, patch) at the start of
// v; ok is false for a build without them (a development build).
func Parse(v string) (n [3]int, ok bool) { return parse(v) }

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
	// Same numbers: a build made after a release (v0.3.0-2-gabc) is ahead,
	// but a test build before it (v0.3.0-tailnet.1, a GitHub prerelease) is
	// not: the release itself is newer.
	return prerelease(current) && !prerelease(latest)
}

// describeSuffix is what git describe adds after a tag: commits since it
// and the commit (v0.3.0-2-gabc), perhaps -dirty.
var describeSuffix = regexp.MustCompile(`^-[0-9]+-g[0-9a-f]+(-dirty)?$`)

// prerelease reports whether v is vX.Y.Z with a suffix that marks a build
// before that release (v0.7.14-tailnet.1), not git describe's after it.
func prerelease(v string) bool {
	m := semver.FindStringIndex(v)
	if m == nil {
		return false
	}
	rest := v[m[1]:]
	return strings.HasPrefix(rest, "-") && !describeSuffix.MatchString(rest)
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
type HTTPError struct {
	Status             string
	StatusCode         int
	RateLimitRemaining string
}

func (e *HTTPError) Error() string { return "download: HTTP " + e.Status }

// Download saves url to dir/name, checking its SHA-256 against want; a
// file that does not match is removed. It returns the file's path.
func Download(ctx context.Context, client *http.Client, url, dir, name, want string) (string, error) {
	return DownloadProgress(ctx, client, url, dir, name, want, nil)
}

// DownloadProgress is Download telling progress how many bytes it has and
// how many there are (0 when the server does not say) as it goes.
//
// A download cut short (a dropped connection, a stalled server, Linker
// reloading its core under a download through it) keeps what it has in
// name.part, and the next call asks only for the rest (an HTTP Range
// request). The whole file is still checked against want; a resumed file
// that does not match is fetched again from the start once. A cancelled
// download (ctx cancelled) leaves nothing behind.
func DownloadProgress(ctx context.Context, client *http.Client, url, dir, name, want string, progress func(done, total int64)) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	tmp := path + ".part"
	removeOtherParts(dir, filepath.Base(tmp))
	resumed, err := download(ctx, client, url, tmp, progress)
	if err == nil {
		err = verify(tmp, name, want)
		if err != nil && resumed {
			// The part kept from before was not of this file after all.
			os.Remove(tmp)
			if _, err = download(ctx, client, url, tmp, progress); err == nil {
				err = verify(tmp, name, want)
			}
		}
		if err != nil {
			os.Remove(tmp)
			return "", err
		}
		return path, os.Rename(tmp, path)
	}
	// Cancelled on purpose: nothing to resume later. Anything else keeps
	// the part for the next try.
	if errors.Is(context.Cause(ctx), context.Canceled) {
		os.Remove(tmp)
	}
	return "", err
}

// download fetches url into tmp, continuing what tmp holds when the server
// can send just the rest. resumed says it did.
func download(ctx context.Context, client *http.Client, url, tmp string, progress func(done, total int64)) (resumed bool, err error) {
	// A server that stops sending (a throttled or half-blocked host) is
	// given up on after StallTimeout without data, so the caller can try
	// another way instead of waiting for the whole timeout.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(StallTimeout, func() { cancel(errStalled) })
	defer stall.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	var have int64
	if fi, err := os.Stat(tmp); err == nil && fi.Mode().IsRegular() {
		have = fi.Size()
	}
	if have > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(have, 10)+"-")
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	total := max(resp.ContentLength, 0)
	switch {
	case have > 0 && resp.StatusCode == http.StatusPartialContent && rangeStart(resp) == have:
		flags = os.O_WRONLY | os.O_APPEND
		resumed = true
		if total > 0 {
			total += have
		}
	case have > 0 && resp.StatusCode == http.StatusPartialContent:
		// Some other range than asked for: start over next time.
		os.Remove(tmp)
		return false, fmt.Errorf("download: the server sent %q for bytes %d on", resp.Header.Get("Content-Range"), have)
	case have > 0 && resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		// Nothing after what is here: the part may be the whole file,
		// which the checksum decides.
		if progress != nil {
			progress(have, have)
		}
		return true, nil
	case resp.StatusCode != http.StatusOK:
		return false, responseError(resp)
	default:
		have = 0 // the whole file, from the start
	}
	f, err := os.OpenFile(tmp, flags, 0o600)
	if err != nil {
		return false, err
	}
	var w io.Writer = f
	if progress != nil {
		progress(have, total)
		w = &counter{w: w, done: have, total: total, report: progress}
	}
	_, err = io.Copy(w, io.LimitReader(&alive{r: resp.Body, t: stall}, 512<<20))
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, errStalled) {
		err = cause
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return resumed, err
}

// rangeStart is where a 206 answer's bytes start ("bytes 100-199/200"),
// or -1.
func rangeStart(resp *http.Response) int64 {
	cr := strings.TrimPrefix(resp.Header.Get("Content-Range"), "bytes ")
	from, _, ok := strings.Cut(cr, "-")
	if !ok {
		return -1
	}
	n, err := strconv.ParseInt(strings.TrimSpace(from), 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// verify checks the downloaded file's SHA-256 against want.
func verify(tmp, name, want string) error {
	f, err := os.Open(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s: checksum %s does not match SHA256SUMS (%s): %w", name, got[:12], short(want), ErrChecksum)
	}
	return nil
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// removeOtherParts removes parts of other downloads (an earlier release's
// file): only the part of the file being downloaded is worth resuming.
func removeOtherParts(dir, keep string) {
	parts, _ := filepath.Glob(filepath.Join(dir, "*.part"))
	for _, p := range parts {
		if filepath.Base(p) != keep {
			os.Remove(p)
		}
	}
}

// StallTimeout is how long a download may go without receiving data.
var StallTimeout = 30 * time.Second

var errStalled = errors.New("the server stopped sending")

// alive restarts t's countdown whenever data arrives.
type alive struct {
	r io.Reader
	t *time.Timer
}

func (a *alive) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.t.Reset(StallTimeout)
	}
	return n, err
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

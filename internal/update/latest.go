package update

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const releaseBase = "https://github.com/chenhg5/linker/releases"

// DefaultSums finds the latest release without using GitHub's API quota.
const DefaultSums = releaseBase + "/latest/download/SHA256SUMS"

// Attempt identifies one way of reaching a release endpoint.
type Attempt struct {
	Way string
	Err error
}

// AttemptsError retains every failed route without exposing request URLs.
type AttemptsError struct{ Attempts []Attempt }

func (e *AttemptsError) Error() string {
	parts := make([]string, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		parts = append(parts, a.Way+": "+BriefError(a.Err))
	}
	return strings.Join(parts, "; ")
}
func (e *AttemptsError) Unwrap() []error {
	out := make([]error, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		out = append(out, a.Err)
	}
	return out
}

// CheckError retains both sources' failures for diagnostics and classification.
type CheckError struct{ API, Fallback error }

func (e *CheckError) Error() string {
	return "GitHub API: " + BriefError(e.API) + "; github.com: " + BriefError(e.Fallback)
}
func (e *CheckError) Unwrap() []error { return []error{e.API, e.Fallback} }

// ErrorKind prefers an explicit rate limit, then a response/parse failure,
// over an unreachable route. The first failure wins within the same kind.
func ErrorKind(err error) string {
	if err == nil {
		return ""
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		kind := "unreachable"
		for _, child := range multi.Unwrap() {
			next := ErrorKind(child)
			if next == "rate_limited" {
				return next
			}
			if next == "failed" {
				kind = next
			}
		}
		return kind
	}
	var he *HTTPError
	if errors.As(err, &he) {
		if he.StatusCode == http.StatusTooManyRequests || (he.StatusCode == http.StatusForbidden && he.RateLimitRemaining == "0") {
			return "rate_limited"
		}
		return "failed"
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "unreachable"
	}
	return "failed"
}

// BriefError describes failures without including URLs, response bodies or tokens.
func BriefError(err error) string {
	if err == nil {
		return ""
	}
	switch e := err.(type) {
	case *AttemptsError:
		return e.Error()
	case *CheckError:
		return e.Error()
	}
	var he *HTTPError
	if errors.As(err, &he) {
		text := fmt.Sprintf("HTTP %d", he.StatusCode)
		if ErrorKind(err) == "rate_limited" {
			text += " rate limit"
		}
		return text
	}
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "DNS lookup failed"
	}
	if ErrorKind(err) == "unreachable" {
		return "connection failed (network/TLS)"
	}
	if strings.Contains(err.Error(), "SHA256SUMS: no release tag") {
		return "SHA256SUMS has no release tag"
	}
	if strings.Contains(err.Error(), "SHA256SUMS: invalid asset name") {
		return "SHA256SUMS has an invalid asset name"
	}
	if err.Error() == "no published release" {
		return "no published release"
	}
	return "invalid response or request failed"
}

// Fetch reads release metadata while keeping HTTP status and rate-limit
// headers as typed errors. The caller supplies its proxy/redirect policy.
func Fetch(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Linker")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, responseError(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}

func responseError(resp *http.Response) *HTTPError {
	return &HTTPError{Status: resp.Status, StatusCode: resp.StatusCode, RateLimitRemaining: strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining"))}
}

// Latest reads the API, then tries the release's checksum manifest on any
// failure. Both requests use the same Getter, including its proxy policy.
func Latest(ctx context.Context, get Getter, api string) (*Release, error) {
	return LatestFrom(ctx, get, api, DefaultSums)
}

// LatestFrom allows a staging/test checksum endpoint in place of DefaultSums.
func LatestFrom(ctx context.Context, get Getter, api, sumsURL string) (*Release, error) {
	// The Getter budgets each route independently, leaving time for this
	// fallback even when the first API route hangs.
	r, first := latestAPI(ctx, get, api)
	if first == nil {
		return r, nil
	}
	sums, err := get(ctx, sumsURL)
	if err == nil {
		r, err = releaseFromSums(sums)
	}
	if err != nil {
		return nil, &CheckError{API: first, Fallback: err}
	}
	return r, nil
}

var assetTag = regexp.MustCompile(`v[0-9]+\.[0-9]+\.[0-9]+`)

func releaseFromSums(body []byte) (*Release, error) {
	names := []string{}
	tag := ""
	sc := bufio.NewScanner(bytes.NewReader(body))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 || len(fields[0]) != 64 {
			continue
		}
		if _, err := hex.DecodeString(fields[0]); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return nil, errors.New("SHA256SUMS: invalid asset name")
		}
		names = append(names, name)
		for _, candidate := range assetTag.FindAllString(name, -1) {
			if _, ok := Parse(candidate); ok && (tag == "" || Newer(tag, candidate)) {
				tag = candidate
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("SHA256SUMS: %w", err)
	}
	if tag == "" {
		return nil, errors.New("SHA256SUMS: no release tag in asset names")
	}
	r := &Release{Tag: tag, URL: releaseBase + "/tag/" + tag, Assets: map[string]string{}}
	for _, name := range append(names, "SHA256SUMS") {
		r.Assets[name] = releaseBase + "/download/" + tag + "/" + url.PathEscape(name)
	}
	return r, nil
}

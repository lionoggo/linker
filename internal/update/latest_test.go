package update

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLatestManifestFallback(t *testing.T) {
	manifest := strings.Repeat("a", 64) + "  Linker_v0.9.99_macos.dmg\n" +
		strings.Repeat("b", 64) + " *linker_v0.10.2_darwin_arm64.zip\n" +
		strings.Repeat("c", 64) + "  Linker_v0.10.11_windows_amd64.exe\n"
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"API success", 200, `{"tag_name":"v0.10.11","body":"notes","assets":[]}`},
		{"API rate limit", 403, "rate limited"},
		{"API throttled", 429, "throttled"},
		{"API server failure", 503, "unavailable"},
		{"API malformed JSON", 200, "not JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fallbackCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api" {
					w.Header().Set("X-RateLimit-Remaining", "0")
					w.WriteHeader(tc.code)
					w.Write([]byte(tc.body))
					return
				}
				fallbackCalls.Add(1)
				w.Write([]byte(manifest))
			}))
			defer srv.Close()
			get := func(ctx context.Context, address string) ([]byte, error) { return Fetch(ctx, srv.Client(), address) }
			r, err := LatestFrom(context.Background(), get, srv.URL+"/api", srv.URL+"/sums")
			if err != nil || r.Tag != "v0.10.11" {
				t.Fatalf("release: %+v, %v", r, err)
			}
			if tc.name == "API success" {
				if fallbackCalls.Load() != 0 || r.Notes != "notes" {
					t.Fatal("successful API response fell back")
				}
				return
			}
			if fallbackCalls.Load() != 1 || r.Notes != "" || len(r.Sizes) != 0 || len(r.Assets) != 4 || r.URL != releaseBase+"/tag/v0.10.11" {
				t.Fatalf("manifest metadata: %+v", r)
			}
			for _, name := range []string{"Linker_v0.9.99_macos.dmg", "linker_v0.10.2_darwin_arm64.zip", "Linker_v0.10.11_windows_amd64.exe", "SHA256SUMS"} {
				if r.Assets[name] != releaseBase+"/download/v0.10.11/"+name {
					t.Fatalf("asset %q: %s", name, r.Assets[name])
				}
			}
		})
	}
}

func TestLatestNetworkFailureFallsBack(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("a", 64) + "  Linker_v1.2.3_macos.dmg\n"))
	}))
	defer srv.Close()
	r, err := LatestFrom(context.Background(), func(ctx context.Context, u string) ([]byte, error) { return Fetch(ctx, srv.Client(), u) }, closed.URL, srv.URL)
	if err != nil || r.Tag != "v1.2.3" {
		t.Fatalf("network fallback: %+v, %v", r, err)
	}
}

func TestLatestBothFailKeepAPIErrorKind(t *testing.T) {
	for _, tc := range []struct {
		name, remaining, body, kind string
		code                        int
	}{
		{"403 rate limit", "0", "quota", "rate_limited", 403},
		{"ordinary 403", "12", "forbidden", "failed", 403},
		{"429", "", "quota", "rate_limited", 429},
		{"5xx", "", "server", "failed", 503},
		{"bad JSON", "", "not JSON", "failed", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api" {
					w.Header().Set("X-RateLimit-Remaining", tc.remaining)
					w.WriteHeader(tc.code)
					w.Write([]byte(tc.body))
					return
				}
				// A successful HTTP response with no tag must still fail.
				w.Write([]byte(strings.Repeat("a", 64) + "  unversioned.zip\n"))
			}))
			defer srv.Close()
			_, err := LatestFrom(context.Background(), func(ctx context.Context, u string) ([]byte, error) { return Fetch(ctx, srv.Client(), u) }, srv.URL+"/api", srv.URL+"/sums")
			var check *CheckError
			if !errors.As(err, &check) || ErrorKind(err) != tc.kind || !strings.Contains(check.Fallback.Error(), "no release tag") {
				t.Fatalf("kind %q, error %v", ErrorKind(err), err)
			}
		})
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	_, err := LatestFrom(context.Background(), func(ctx context.Context, u string) ([]byte, error) { return Fetch(ctx, http.DefaultClient, u) }, closed.URL, closed.URL)
	if ErrorKind(err) != "unreachable" {
		t.Fatalf("network kind %q: %v", ErrorKind(err), err)
	}
}

func TestLatestAPIDeadlineDoesNotCancelFallback(t *testing.T) {
	ctx := context.Background()
	r, err := LatestFrom(ctx, func(c context.Context, address string) ([]byte, error) {
		if address == "api" {
			return nil, context.DeadlineExceeded
		}
		if c.Err() != nil {
			t.Fatal("API cancellation leaked into fallback")
		}
		return []byte(strings.Repeat("a", 64) + "  Linker_v2.0.0_macos.dmg\n"), nil
	}, "api", "sums")
	if err != nil || r.Tag != "v2.0.0" {
		t.Fatalf("fallback: %+v %v", r, err)
	}
}

func TestCheckErrorKindAndRedaction(t *testing.T) {
	network := &url.Error{Op: "Get", URL: "https://example.invalid/?token=never-show", Err: context.DeadlineExceeded}
	cases := []struct {
		name          string
		api, fallback error
		kind          string
	}{
		{"rate limit after network", network, &HTTPError{StatusCode: 429}, "rate_limited"},
		{"rate limit before network", &HTTPError{StatusCode: 403, RateLimitRemaining: "0"}, network, "rate_limited"},
		{"response after network", network, &HTTPError{StatusCode: 503}, "failed"},
		{"network only", network, network, "unreachable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := &CheckError{API: &AttemptsError{Attempts: []Attempt{{Way: "via Linker", Err: tc.api}}}, Fallback: &AttemptsError{Attempts: []Attempt{{Way: "direct", Err: tc.fallback}}}}
			if ErrorKind(err) != tc.kind || strings.Contains(err.Error(), "never-show") || !strings.Contains(err.Error(), "via Linker:") || !strings.Contains(err.Error(), "direct:") {
				t.Fatalf("%s: %v", ErrorKind(err), err)
			}
		})
	}
}

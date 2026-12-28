package daemon

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/version"
)

// Every API answer says which Linker gave it (the linker command warns
// when it is much older), the in-process one too, and errors as well.
func TestAPIAnswersCarryTheVersion(t *testing.T) {
	w, _, _ := webTestServer(t)
	for name, h := range map[string]http.Handler{"api": Handler(w.s, "tok"), "in-process": InProcessHandler(w.s)} {
		srv := httptest.NewServer(h)
		for _, path := range []string{"/v1/status", "/v1/nope"} {
			req, _ := http.NewRequest("GET", srv.URL+path, nil)
			req.Header.Set("Authorization", "Bearer tok")
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if got := res.Header.Get(api.VersionHeader); got != version.Version {
				t.Errorf("%s %s: %s = %q, want %q", name, path, api.VersionHeader, got, version.Version)
			}
		}
		srv.Close()
	}
}

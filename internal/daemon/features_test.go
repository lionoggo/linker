package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/netaudit"
)

// Status says which optional parts work here, so clients can hide the rest.
func TestStatusFeatures(t *testing.T) {
	s, _ := newBackupService(t)
	if got := s.Status().Features.NetworkAudit; got != netaudit.Supported {
		t.Fatalf("features.network_audit = %v, want %v", got, netaudit.Supported)
	}
}

// Outside the desktop app, GET /v1/app says so (the app answers it itself).
func TestAppRouteOutsideTheApp(t *testing.T) {
	s, _ := newBackupService(t)
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/app", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"app":false`) || strings.Contains(rec.Body.String(), "server") {
		t.Fatalf("GET /v1/app = %d %s", rec.Code, rec.Body.String())
	}
	// As a server's service (`linker server install`), it says that too.
	s.server = true
	rec = httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/app", nil))
	if !strings.Contains(rec.Body.String(), `"server":true`) {
		t.Fatalf("server: GET /v1/app = %s", rec.Body.String())
	}
}

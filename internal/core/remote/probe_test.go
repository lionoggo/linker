package remote

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// probeCore answers every probe with what it was asked, so a test sees
// the request arrive whole.
type probeCore struct {
	core.Core
	got *core.ProbeRequest
}

func (c probeCore) Probe(_ context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	*c.got = req
	return core.ProbeResponse{Status: 200, FinalURL: req.URL, Header: map[string]string{"X-Out": outbound}, Body: []byte("body"), Truncated: true}, nil
}

// Probes cross the control channel whole; the helper refuses what a probe
// may not ask for before its core sees it; an older helper says so.
func TestProbe(t *testing.T) {
	var got core.ProbeRequest
	c := serve(t, Handler(probeCore{got: &got}))
	req := core.ProbeRequest{Method: "GET", URL: "https://www.netflix.com/title/1", Header: map[string]string{"Accept-Language": "en"}, FollowRedirects: true, MaxBody: 4096}
	resp, err := c.Probe(context.Background(), "JP 01", req)
	if err != nil || resp.Status != 200 || string(resp.Body) != "body" || !resp.Truncated || resp.Header["X-Out"] != "JP 01" || resp.FinalURL != req.URL {
		t.Fatalf("got %+v, %v", resp, err)
	}
	if got.URL != req.URL || !got.FollowRedirects || got.MaxBody != 4096 || got.Header["Accept-Language"] != "en" {
		t.Fatalf("core got %+v", got)
	}
	got = core.ProbeRequest{}
	if _, err := c.Probe(context.Background(), "JP 01", core.ProbeRequest{Method: "GET", URL: "https://192.168.1.1/"}); err == nil || got.URL != "" {
		t.Fatalf("an address reached the core: %v %+v", err, got)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /info", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) })
	old := serve(t, mux)
	if _, err := old.Probe(context.Background(), "JP 01", req); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("old helper: %v", err)
	}
}

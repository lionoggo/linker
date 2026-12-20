package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

func TestHelperCompatibilityUsesContractAndCoreNotRelease(t *testing.T) {
	for _, tc := range []struct {
		name string
		info infoResp
		want bool
	}{
		{"legacy lacks safe DNS stop", infoResp{Name: "sing-box", Version: "v1.14.6", Linker: "v0.3.16-local.20261217.7", NamedDNS: true, Tailscale: true}, false},
		{"compatible older release", infoResp{Name: "sing-box", Version: "1.14.6", Linker: "older-build", Protocol: core.HelperProtocolVersion}, true},
		{"explicit contract", infoResp{Name: "sing-box", Version: "v1.14.6", Protocol: core.HelperProtocolVersion}, true},
		{"unknown legacy", infoResp{Name: "sing-box", Version: "v1.14.6"}, false},
		{"missing tailnet legacy", infoResp{Name: "sing-box", Version: "v1.14.6", NamedDNS: true}, false},
		{"different protocol", infoResp{Name: "sing-box", Version: "v1.14.6", Protocol: core.HelperProtocolVersion + 1, NamedDNS: true, Tailscale: true}, false},
		{"different engine", infoResp{Name: "other", Version: "v1.14.6", Protocol: core.HelperProtocolVersion}, false},
		{"different core", infoResp{Name: "sing-box", Version: "v1.15.0", Protocol: core.HelperProtocolVersion}, false},
		{"missing version", infoResp{Name: "sing-box", Protocol: core.HelperProtocolVersion}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/info" || r.Method != http.MethodPost {
					t.Errorf("compatibility probe mutated %s", r.URL.Path)
				}
				reads.Add(1)
				_ = json.NewEncoder(w).Encode(tc.info)
			}))
			ok, err := c.CompatibleContext(t.Context(), "sing-box", "v1.14.6")
			if err != nil || ok != tc.want || reads.Load() != 1 {
				t.Fatalf("compatible=%t err=%v reads=%d", ok, err, reads.Load())
			}
			ok, release, err := c.CompatibilityContext(t.Context(), "sing-box", "v1.14.6")
			if err != nil || ok != tc.want || release != tc.info.Linker || reads.Load() != 2 {
				t.Fatalf("compatibility=%t release=%q err=%v reads=%d", ok, release, err, reads.Load())
			}
		})
	}
}

func TestHelperCompatibilityProbeHonorsDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	c := &Client{hc: &http.Client{Transport: transport}}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := c.CompatibleContext(ctx, "sing-box", "v1.14.6"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("probe ignored deadline: %v", err)
	}
}

package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helperrev"
)

// direct answers a client's requests with h, without a socket.
type direct struct{ h http.Handler }

func (d direct) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	d.h.ServeHTTP(w, r)
	return w.Result(), nil
}

func directClient(h http.Handler) *Client { return &Client{hc: &http.Client{Transport: direct{h}}} }

func TestHelperStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		info string // as the Helper writes it
		want core.HelperStatus
	}{
		{"installed before revisions", `{"Name":"sing-box","Version":"v1.14.6","Running":true,"Protocol":2,"Linker":"v0.3.15","NamedDNS":true,"Tailscale":true,"IPv6ULA":true}`,
			core.HelperStatus{Compatible: true, Outdated: true, Linker: "v0.3.15"}},
		{"before the protocol", `{"Name":"sing-box","Version":"v1.14.6","Linker":"v0.3.10"}`,
			core.HelperStatus{Outdated: true, Linker: "v0.3.10"}},
		{"upstream's, without our protocol", `{"Name":"sing-box","Version":"v1.14.6","Linker":"v0.7.23","Revision":"` + helperrev.Revision + `"}`,
			core.HelperStatus{Outdated: true, Linker: "v0.7.23", Revision: helperrev.Revision}},
		{"another revision", `{"Name":"sing-box","Version":"v1.14.6","Protocol":2,"Linker":"v1","Revision":"0000"}`,
			core.HelperStatus{Compatible: true, Outdated: true, Linker: "v1", Revision: "0000"}},
		{"another release, same Helper", `{"Name":"sing-box","Version":"v1.14.6","Protocol":2,"Linker":"v1","Revision":"` + helperrev.Revision + `"}`,
			core.HelperStatus{Compatible: true, Linker: "v1", Revision: helperrev.Revision}},
		{"with features", `{"Name":"sing-box","Version":"v1.14.6","Protocol":2,"Revision":"0000","Features":["limits","ruleset_update"]}`,
			core.HelperStatus{Compatible: true, Outdated: true, Revision: "0000", Features: []string{core.FeatureLimits, core.FeatureRuleSetUpdate}}},
	} {
		reads := 0
		c := directClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reads++
			_, _ = w.Write([]byte(tc.info))
		}))
		got, err := c.StatusContext(t.Context(), "sing-box", "v1.14.6")
		if err != nil || !reflect.DeepEqual(got, tc.want) || reads != 1 {
			t.Errorf("%s: %+v %v in %d reads, want %+v", tc.name, got, err, reads, tc.want)
		}
	}
}

// Today's Helper knows /start with Config and Tailnet, answers {} and has
// none of the newer paths.
func TestOlderHelperStartAndMissingPaths(t *testing.T) {
	c := directClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			_, _ = w.Write([]byte(`{}`))
		case "/connections":
			_, _ = w.Write([]byte(`[]`))
		default:
			http.NotFound(w, r)
		}
	}))
	if fw, err := c.StartForwarding([]byte(`{}`), true); err != nil || fw != "" {
		t.Fatalf("start: %q %v", fw, err)
	}
	if n, err := c.ConnectionCount(); err != nil || n != 0 {
		t.Fatalf("count: %d %v", n, err)
	}
	if h, err := c.DNSHealth(); err != nil || h != (core.DNSHealth{}) {
		t.Fatalf("DNS health: %+v %v", h, err)
	}
}

// startCore records what /start hands it.
type startCore struct {
	core.Core
	st      *core.TailnetState
	forward bool
	err     error
}

func (c *startCore) StartWithTailnetState(_ context.Context, _ []byte, st core.TailnetState, forward bool) (string, error) {
	c.st, c.forward = &st, forward
	return core.ForwardingOn, c.err
}
func (c *startCore) ExportTailnetState(string) (core.TailnetState, error) {
	return core.TailnetState{}, nil
}
func (c *startCore) StartForwardingContext(_ context.Context, _ []byte, forward bool) (string, error) {
	c.st, c.forward = nil, forward
	return "", nil
}

func TestStartForwardingHandsTheTailnetOver(t *testing.T) {
	sc := &startCore{err: errors.New("address already in use")}
	c := directClient(Handler(sc))
	c.SetTailnetState(&core.TailnetState{Name: "tailnet", Generation: 8})
	if _, err := c.StartForwarding([]byte(`{}`), true); err == nil || sc.st == nil {
		t.Fatalf("failed start: %v %v", err, sc.st)
	}
	sc.st, sc.err = nil, nil
	fw, err := c.StartForwarding([]byte(`{}`), true)
	if err != nil || fw != core.ForwardingOn || !sc.forward || sc.st == nil || sc.st.Generation != 8 {
		t.Fatalf("retry: %q %v %+v", fw, err, sc)
	}
	if _, err := c.StartForwarding([]byte(`{}`), true); err != nil || sc.st != nil || !sc.forward {
		t.Fatalf("handed over twice: %v %+v", err, sc)
	}
}

// An old app's stop and start bodies are still understood.
func TestOldClientBodies(t *testing.T) {
	sc := &startCore{}
	h := Handler(sc)
	body, _ := json.Marshal(map[string]any{"Config": []byte(`{}`), "Tailnet": core.TailnetState{Name: "tailnet", Generation: 3}})
	resp, err := (&http.Client{Transport: direct{h}}).Post("http://helper/start", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusOK || sc.st == nil || sc.st.Generation != 3 || sc.forward {
		t.Fatalf("old start: %v %+v", err, sc)
	}
}

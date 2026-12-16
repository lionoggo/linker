package daemon

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// TestTailnetRoutes drives the tailnet and Taildrop endpoints over HTTP.
func TestTailnetRoutes(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Handler(s, "tok"))
	defer srv.Close()
	req := func(method, path string, body io.Reader, length int64) (int, []byte) {
		t.Helper()
		r, err := http.NewRequest(method, srv.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Authorization", "Bearer tok")
		if length >= 0 {
			r.ContentLength = length
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	jsonReq := func(method, path string, in any) (int, []byte) {
		t.Helper()
		var b []byte
		if in != nil {
			b, _ = json.Marshal(in)
		}
		return req(method, path, bytes.NewReader(b), -1)
	}

	// Status: the profile's block and the revision come with it.
	code, b := jsonReq(http.MethodGet, "/v1/tailscale", nil)
	var st api.TailscaleStatus
	if code != 200 || json.Unmarshal(b, &st) != nil || !st.Configured || st.Config == nil || st.Config.ControlURL != "https://hs.example.test" || st.ProfileRevision == "" {
		t.Fatalf("status %d: %s", code, b)
	}
	// Settings: neither or both of config and off.
	for _, in := range []map[string]any{{}, {"config": map[string]any{}, "off": true}} {
		if code, b = jsonReq(http.MethodPut, "/v1/tailscale", in); code != 400 {
			t.Fatalf("put %v: %d %s", in, code, b)
		}
	}
	// Taildrop send: the body is the file, peer and name are the query.
	code, b = req(http.MethodPost, "/v1/taildrop/send?peer=exit&name=a.txt", strings.NewReader("hello"), 5)
	if code != 200 || f.sent["a.txt"] != "nA:hello" {
		t.Fatalf("send %d: %s (%v)", code, b, f.sent)
	}
	// Without a peer or a name.
	if code, b = req(http.MethodPost, "/v1/taildrop/send?name=a.txt", strings.NewReader("hello"), 5); code != 400 {
		t.Fatalf("send without a peer: %d %s", code, b)
	}
	// A stream without a length cannot be sent (the core needs the size).
	pr, pw := io.Pipe()
	go func() { _, _ = pw.Write([]byte("hello")); _ = pw.Close() }()
	if code, b = req(http.MethodPost, "/v1/taildrop/send?peer=exit&name=b.txt", pr, -1); code != 400 || f.sent["b.txt"] != "" {
		t.Fatalf("send without a length: %d %s (%v)", code, b, f.sent)
	}
	// A dry run sends nothing and needs no body.
	if code, b = req(http.MethodPost, "/v1/taildrop/send?peer=exit&name=c.txt&dry_run=true", nil, -1); code != 200 || f.sent["c.txt"] != "" {
		t.Fatalf("dry run: %d %s (%v)", code, b, f.sent)
	}
	// Taildrop list, delete and cancel.
	if code, b = jsonReq(http.MethodGet, "/v1/taildrop", nil); code != 200 || !strings.Contains(string(b), `"dir"`) {
		t.Fatalf("list %d: %s", code, b)
	}
	if code, b = jsonReq(http.MethodPost, "/v1/taildrop/delete", map[string]any{"name": "nothing.txt"}); code != 404 || !strings.Contains(string(b), api.ReasonTaildropNotFound) {
		t.Fatalf("delete %d: %s", code, b)
	}
	if code, b = jsonReq(http.MethodPost, "/v1/taildrop/cancel", map[string]any{"name": "nothing.txt"}); code != 404 {
		t.Fatalf("cancel %d: %s", code, b)
	}
	// Exit node, live.
	if code, b = jsonReq(http.MethodPut, "/v1/tailscale/exit-node", map[string]any{"peer": "exit"}); code != 200 || f.st.ExitNode == nil {
		t.Fatalf("exit node %d: %s", code, b)
	}
	// Login with a key: it is used, never answered back.
	f.starts = 0
	code, b = jsonReq(http.MethodPost, "/v1/tailscale/login", map[string]any{"auth_key": "tskey-auth-SECRET"})
	if code != 200 || strings.Contains(string(b), "SECRET") || f.starts == 0 {
		t.Fatalf("login %d: %s (starts %d)", code, b, f.starts)
	}
	// Logout deletes the identity; the next login is a new device.
	if code, b = jsonReq(http.MethodPost, "/v1/tailscale/logout", map[string]any{}); code != 200 {
		t.Fatalf("logout %d: %s", code, b)
	}
	if s.Tailscale(t.Context()).Joined {
		t.Fatal("the node identity is still there after a logout")
	}
	// The token is required.
	r, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/tailscale", nil)
	if resp, err := http.DefaultClient.Do(r); err != nil || resp.StatusCode != 401 {
		t.Fatalf("without a token: %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
}

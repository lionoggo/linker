package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func runOpts(t *testing.T, call Caller, opts []Option, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, call, opts...); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("bad line %q: %v", l, err)
		}
		res = append(res, m)
	}
	return res
}

func toolText(t *testing.T, res map[string]any) string {
	t.Helper()
	r := res["result"].(map[string]any)
	return r["content"].([]any)[0].(map[string]any)["text"].(string)
}

func TestTailnetTools(t *testing.T) {
	var got []string
	call := func(_ context.Context, method, path string, in, out any) error {
		b, _ := json.Marshal(in)
		got = append(got, method+" "+path+" "+string(b))
		raw := json.RawMessage(`{"applied":true}`)
		if method == http.MethodGet && path == "/v1/tailscale" {
			raw = json.RawMessage(`{"configured":true,"config":{"hostname":"mac","accept_routes":false},"profile_revision":"r1"}`)
		}
		if o, ok := out.(*json.RawMessage); ok {
			*o = raw
			return nil
		}
		return json.Unmarshal(raw, out)
	}
	res := runOpts(t, call, nil,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tailscale_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"set_tailscale","arguments":{"hostname":"other","accept_routes":true,"name":"X","auth_key":"tskey-auth-SECRET","dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tailscale_login","arguments":{"auth_key":"tskey-auth-SECRET","dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"tailscale_logout","arguments":{"dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"set_tailscale_exit_node","arguments":{"peer":"exit","dry_run":true,"auth_key":"x"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_taildrop","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"delete_taildrop","arguments":{"name":"hello.txt","dry_run":true}}}`,
	)
	if len(res) != 7 {
		t.Fatalf("replies: %d", len(res))
	}
	want := []string{
		`GET /v1/tailscale null`,
		`GET /v1/tailscale null`,
		`PUT /v1/tailscale {"config":{"accept_routes":true,"hostname":"other"},"dry_run":true,"profile_revision":"r1"}`,
		`POST /v1/tailscale/login {"dry_run":true}`,
		`POST /v1/tailscale/logout {"dry_run":true}`,
		`PUT /v1/tailscale/exit-node {"dry_run":true,"peer":"exit"}`,
		`GET /v1/taildrop null`,
		`POST /v1/taildrop/delete {"dry_run":true,"name":"hello.txt"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
	if strings.Contains(strings.Join(got, "\n"), "SECRET") {
		t.Fatal("a login key reached the API")
	}
	// The login tool's schema has no key to fill in.
	for _, tl := range tools {
		if tl.Name == "tailscale_login" {
			if _, ok := tl.InputSchema["properties"].(map[string]any)["auth_key"]; ok {
				t.Fatal("the login tool declares auth_key")
			}
		}
	}
}

func TestSendTaildropNeedsConfirmAndUploader(t *testing.T) {
	call := func(context.Context, string, string, any, any) error {
		t.Error("send_taildrop must not use the JSON caller")
		return nil
	}
	// Without an uploader the tool says where to go instead.
	res := runOpts(t, call, nil,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_taildrop","arguments":{"peer":"exit","path":"/tmp/a.txt","confirm":true}}}`)
	if r := res[0]["result"].(map[string]any); r["isError"] != true || !strings.Contains(toolText(t, res[0]), "taildrop send") {
		t.Fatalf("without an uploader: %v", r)
	}
	var calls []string
	up := func(_ context.Context, path string, q url.Values, file string, out any) error {
		calls = append(calls, path+" "+q.Encode()+" "+file)
		*(out.(*json.RawMessage)) = json.RawMessage(`{"applied":true}`)
		return nil
	}
	res = runOpts(t, call, []Option{WithUploader(up)},
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_taildrop","arguments":{"peer":"exit","path":"/tmp/a.txt"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"send_taildrop","arguments":{"peer":"exit","path":"/tmp/a.txt","dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"send_taildrop","arguments":{"peer":"exit","path":"/tmp/a.txt","name":"b.txt","confirm":true}}}`,
	)
	if r := res[0]["result"].(map[string]any); r["isError"] != true || !strings.Contains(toolText(t, res[0]), "confirm") {
		t.Fatalf("without confirm: %v", r)
	}
	want := []string{
		"/v1/taildrop/send dry_run=true&peer=exit /tmp/a.txt",
		"/v1/taildrop/send name=b.txt&peer=exit /tmp/a.txt",
	}
	if strings.Join(calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("uploads:\n%s", strings.Join(calls, "\n"))
	}
}

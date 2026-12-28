package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"

	"github.com/chenhg5/linker/internal/skill"
)

func run(t *testing.T, call Caller, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, call); err != nil {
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

func TestHandshakeAndTools(t *testing.T) {
	var got []string
	call := func(ctx context.Context, method, path string, in, out any) error {
		got = append(got, method+" "+path)
		if path == "/v1/groups/select" {
			return &api.Error{Code: api.CodeNotFound, Message: "no member", Suggestion: "members: A, B"}
		}
		b, _ := json.Marshal(map[string]any{"ok": true, "in": in})
		*(out.(*json.RawMessage)) = b
		return nil
	}
	res := run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"explain_route","arguments":{"host":"api.openai.com"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"select_node","arguments":{"group":"G","member":"X"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"bogus"}`,
	)
	if len(res) != 6 { // the notification gets no reply
		t.Fatalf("got %d replies: %v", len(res), res)
	}
	if res[0]["result"].(map[string]any)["protocolVersion"] != ProtocolVersion {
		t.Fatalf("initialize: %v", res[0])
	}
	if n := len(res[1]["result"].(map[string]any)["tools"].([]any)); n != len(tools) || n < 15 {
		t.Fatalf("tools/list: %d tools", n)
	}
	r3 := res[2]["result"].(map[string]any)
	if r3["isError"] != false || !strings.Contains(r3["content"].([]any)[0].(map[string]any)["text"].(string), "api.openai.com") {
		t.Fatalf("explain_route: %v", r3)
	}
	r4 := res[3]["result"].(map[string]any)
	if r4["isError"] != true || !strings.Contains(r4["content"].([]any)[0].(map[string]any)["text"].(string), "members: A, B") {
		t.Fatalf("select error should carry the suggestion: %v", r4)
	}
	if res[4]["error"] == nil || res[5]["error"].(map[string]any)["code"].(float64) != -32601 {
		t.Fatalf("errors: %v %v", res[4], res[5])
	}
	want := []string{http.MethodPost + " /v1/route/explain", http.MethodPost + " /v1/groups/select"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("calls = %v", got)
	}
}

func TestSurgeImportToolForwardsDryRun(t *testing.T) {
	called := false
	call := func(_ context.Context, method, path string, in, out any) error {
		called = true
		req, ok := in.(map[string]any)
		if method != http.MethodPost || path != "/v1/profile/import-surge" || !ok || req["dry_run"] != true || req["conf"] != "[Proxy]" {
			t.Fatal("Surge tool did not preserve its import request")
		}
		*(out.(*json.RawMessage)) = json.RawMessage(`{"dry_run":true}`)
		return nil
	}
	run(t, call, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"import_surge_profile","arguments":{"conf":"[Proxy]","dry_run":true}}}`)
	if !called {
		t.Fatal("Surge tool did not call the daemon")
	}
}

func TestNetworkAuditReadOnlyDefaultAndRawOption(t *testing.T) {
	var paths []string
	call := func(_ context.Context, method, path string, in, out any) error {
		if method != http.MethodGet {
			t.Fatal("audit mutated backend")
		}
		paths = append(paths, path)
		*(out.(*json.RawMessage)) = json.RawMessage(`{"supported":true}`)
		return nil
	}
	run(t, call, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"audit_network","arguments":{}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"audit_network","arguments":{"redact":false,"targets":["::1"]}}}`)
	if len(paths) != 2 || paths[0] != "/v1/net/audit?redact=true" || !strings.Contains(paths[1], "redact=false") || !strings.Contains(paths[1], "target=%3A%3A1") {
		t.Fatal(paths)
	}
}

func TestDeviceTools(t *testing.T) {
	var got []string
	call := func(ctx context.Context, method, path string, in, out any) error {
		got = append(got, method+" "+path)
		*(out.(*json.RawMessage)) = json.RawMessage(`{"ok":true}`)
		return nil
	}
	res := run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_devices","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_lan_setup","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"route_device","arguments":{"ip":"192.0.2.2","via":"direct","dry_run":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"name_device","arguments":{"mac":"02:00:00:00:00:01","name":"TV","dry_run":true}}}`,
	)
	if strings.Join(got, ",") != "GET /v1/devices,GET /v1/lan,POST /v1/devices/route,POST /v1/devices/name" {
		t.Fatal(got)
	}
	for _, r := range res {
		if r["result"].(map[string]any)["isError"] != false {
			t.Fatal(r)
		}
	}
}

func TestExplainRouteForwardsSourcePortAndProtocol(t *testing.T) {
	called := false
	run(t, func(ctx context.Context, method, path string, in, out any) error {
		b, _ := json.Marshal(in)
		var args map[string]any
		if err := json.Unmarshal(b, &args); err != nil {
			t.Fatal(err)
		}
		if path != "/v1/route/explain" || args["src_port"] != float64(50500) || args["protocol"] != "HTTPS" {
			t.Fatalf("arguments %s", b)
		}
		called = true
		*(out.(*json.RawMessage)) = []byte(`{"policy":"DIRECT"}`)
		return nil
	}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"explain_route","arguments":{"host":"example.com","src_port":50500,"protocol":"HTTPS"}}}`)
	if !called {
		t.Fatal("explain tool not called")
	}
}

func TestProfileBackupTools(t *testing.T) {
	var got []string
	call := func(ctx context.Context, method, path string, in, out any) error {
		got = append(got, method+" "+path)
		*(out.(*json.RawMessage)) = json.RawMessage(`{"ok":true}`)
		return nil
	}
	res := run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"export_profile_backup","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_profile_backups","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"preview_profile_restore","arguments":{"backup_id":"fixture-id"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"restore_profile","arguments":{"preview_id":"fixture-preview","dry_run":true}}}`)
	if strings.Join(got, ",") != "POST /v1/profile/backup,GET /v1/profile/backups,POST /v1/profile/restore/preview,POST /v1/profile/restore" {
		t.Fatal("wrong backup API routes")
	}
	for _, r := range res {
		if r["result"].(map[string]any)["isError"] != false {
			t.Fatal("backup tool failed")
		}
	}
}

// Secrets reach the API only as ?secrets=true and only when asked for.
func TestShareAndExportNodeTools(t *testing.T) {
	var got []string
	call := func(ctx context.Context, method, path string, in, out any) error {
		b, _ := json.Marshal(in)
		got = append(got, method+" "+path+" "+string(b))
		*(out.(*json.RawMessage)) = json.RawMessage(`{"ok":true}`)
		return nil
	}
	run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"share_node","arguments":{"name":"HK 01"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"share_node","arguments":{"name":"HK 01","secrets":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"export_nodes","arguments":{"format":"clash"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"export_nodes","arguments":{"format":"links","names":["A"],"secrets":true}}}`,
	)
	want := []string{
		`GET /v1/nodes/share?name=HK+01 null`,
		`GET /v1/nodes/share?name=HK+01&secrets=true null`,
		`POST /v1/nodes/export {"format":"clash","names":null}`,
		`POST /v1/nodes/export?secrets=true {"format":"links","names":["A"]}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s", strings.Join(got, "\n"))
	}
}

// Every tool is in the skill, so agents learn it exists and when to use
// it; adding a tool without documenting it fails here.
func TestSkillNamesEveryTool(t *testing.T) {
	for _, tl := range tools {
		if !strings.Contains(string(skill.Content), "`"+tl.Name+"`") && !strings.Contains(string(skill.Content), "`"+tl.Name+" ") {
			t.Errorf("SKILL.md does not mention MCP tool %s", tl.Name)
		}
	}
}

func TestProfileMigrationTools(t *testing.T) {
	var got []string
	call := func(_ context.Context, method, path string, in, out any) error {
		got = append(got, method+" "+path)
		if path == "/v1/profile/migrate" {
			args, ok := in.(map[string]any)
			if !ok || args["id"] != "source_fixture" || args["dry_run"] != true {
				t.Fatal("migration request was changed")
			}
		}
		*(out.(*json.RawMessage)) = json.RawMessage(`{}`)
		return nil
	}
	run(t, call, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"detect_profiles","arguments":{}}}`, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"migrate_profile","arguments":{"id":"source_fixture","dry_run":true}}}`)
	if strings.Join(got, ",") != "GET /v1/profile/detect,POST /v1/profile/migrate" {
		t.Fatal("wrong migration routes")
	}
}

func TestBoundedReadTools(t *testing.T) {
	var paths []string
	call := func(_ context.Context, method, path string, in, out any) error {
		paths = append(paths, method+" "+path)
		*(out.(*json.RawMessage)) = json.RawMessage(`{}`)
		return nil
	}
	run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_nodes","arguments":{"source":"subscription:air","q":"JP","limit":20}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_nodes","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"status","arguments":{"brief":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"status","arguments":{"brief":false}}}`,
	)
	want := []string{"GET /v1/nodes?limit=20&q=JP&source=subscription%3Aair", "GET /v1/nodes", "GET /v1/status?brief=true", "GET /v1/status"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", paths)
	}
}

// A query tool's arguments must not stick to its path for later calls.
func TestQueryToolsDoNotKeepArguments(t *testing.T) {
	var paths []string
	call := func(_ context.Context, method, path string, in, out any) error {
		paths = append(paths, path)
		*(out.(*json.RawMessage)) = json.RawMessage(`{}`)
		return nil
	}
	run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_requests","arguments":{"host":"a.example"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_requests","arguments":{"host":"b.example"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_requests","arguments":{}}}`,
	)
	if strings.Join(paths, "|") != "/v1/requests?host=a.example|/v1/requests?host=b.example|/v1/requests" {
		t.Fatalf("%q", paths)
	}
}

func TestProfileRouterAndUpdateTools(t *testing.T) {
	type sent struct {
		call string
		body map[string]any
	}
	var got []sent
	call := func(_ context.Context, method, path string, in, out any) error {
		body, _ := in.(map[string]any)
		got = append(got, sent{method + " " + path, body})
		*(out.(*json.RawMessage)) = json.RawMessage(`{"ok":true}`)
		return nil
	}
	res := run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_profile","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"check_profile","arguments":{"yaml":"mode: rule\n"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"import_clash_profile","arguments":{"yaml":"proxies: []\n","dry_run":true,"override":["mode"]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"cancel_update","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"set_router_mode","arguments":{"enabled":true,"interfaces":["br-lan"],"dry_run":true}}}`,
	)
	want := []string{"GET /v1/profile", "POST /v1/profile/check", "POST /v1/profile/import-clash", "POST /v1/update/cancel", "POST /v1/gateway"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, w := range want {
		if got[i].call != w {
			t.Fatalf("call %d: %s, want %s", i, got[i].call, w)
		}
	}
	// get_profile never asks for secrets.
	if got[0].call != "GET /v1/profile" {
		t.Fatal(got[0])
	}
	if got[1].body["yaml"] != "mode: rule\n" {
		t.Fatal(got[1].body)
	}
	if b := got[2].body; b["yaml"] != "proxies: []\n" || b["dry_run"] != true || len(b["override"].([]any)) != 1 {
		t.Fatal(b)
	}
	if b := got[4].body; b["enabled"] != true || b["dry_run"] != true || b["interfaces"].([]any)[0] != "br-lan" {
		t.Fatal(b)
	}
	for _, r := range res {
		if r["result"].(map[string]any)["isError"] != false {
			t.Fatal(r)
		}
	}
}

func TestNewToolAnnotations(t *testing.T) {
	want := map[string]bool{"get_profile": true, "check_profile": true, "import_clash_profile": false, "cancel_update": false, "set_router_mode": false}
	for _, tl := range tools {
		ro, ok := want[tl.Name]
		if !ok {
			continue
		}
		delete(want, tl.Name)
		if got, _ := tl.Annotations["readOnlyHint"].(bool); got != ro {
			t.Errorf("%s readOnlyHint = %v, want %v", tl.Name, got, ro)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing tools: %v", want)
	}
	for _, tl := range tools {
		if tl.Name == "set_router_mode" && tl.Annotations["destructiveHint"] != true {
			t.Error("set_router_mode changes every LAN device's route: mark it destructive")
		}
	}
}

func TestRemoveToolsIfExists(t *testing.T) {
	var bodies []map[string]any
	call := func(_ context.Context, method, path string, in, out any) error {
		bodies = append(bodies, in.(map[string]any))
		return &api.Error{Code: api.CodeNotFound, Message: "no group \"G\""}
	}
	res := run(t, call,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"remove_group","arguments":{"name":"G","if_exists":true}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"remove_group","arguments":{"name":"G"}}}`,
	)
	if _, sent := bodies[0]["if_exists"]; sent {
		t.Fatal("if_exists went to the daemon")
	}
	first := res[0]["result"].(map[string]any)
	if first["isError"] != false || !strings.Contains(first["content"].([]any)[0].(map[string]any)["text"].(string), `"changed":false`) {
		t.Fatal(first)
	}
	if res[1]["result"].(map[string]any)["isError"] != true {
		t.Fatal(res[1])
	}
}

// get_logs forwards only its own arguments: a stray follow would turn the
// call into an endless stream.
func TestGetLogsForwardsOnlyItsArguments(t *testing.T) {
	var got string
	run(t, func(ctx context.Context, method, path string, in, out any) error {
		got = path
		*(out.(*json.RawMessage)) = []byte(`{"logs":[],"next":0,"level":"info"}`)
		return nil
	}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_logs","arguments":{"level":"warn","q":"tokyo","limit":5,"follow":true}}}`)
	if !strings.HasPrefix(got, "/v1/logs?") || strings.Contains(got, "follow") || !strings.Contains(got, "level=warn") || !strings.Contains(got, "limit=5") || !strings.Contains(got, "q=tokyo") {
		t.Fatalf("path %q", got)
	}
}

// set_webdav never passes a password or passphrase on, whatever it is sent.
func TestSetWebDAVDropsSecrets(t *testing.T) {
	var got map[string]any
	run(t, func(ctx context.Context, method, path string, in, out any) error {
		b, _ := json.Marshal(in)
		_ = json.Unmarshal(b, &got)
		*(out.(*json.RawMessage)) = []byte(`{}`)
		return nil
	}, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"set_webdav","arguments":{"url":"https://dav.example.com/x","password":"pw","passphrase":"pp","clear_password":true}}}`)
	if got["url"] != "https://dav.example.com/x" || got["password"] != nil || got["passphrase"] != nil || got["clear_password"] != nil {
		t.Fatalf("sent %v", got)
	}
}

// ServeTools serves another tool list and runs calls through its function.
func TestServeTools(t *testing.T) {
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"x","arguments":{"a":1}}}` + "\n")
	var out bytes.Buffer
	var got string
	err := ServeTools(context.Background(), in, &out, "hi", []ToolDef{{Name: "x", Description: "d", InputSchema: map[string]any{"type": "object"}}},
		func(ctx context.Context, name string, args map[string]any) (string, bool, error) {
			got = fmt.Sprint(name, args)
			return `{"proposal":"p-1"}`, false, nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if got != "xmap[a:1]" || !strings.Contains(out.String(), `"name":"x"`) || !strings.Contains(out.String(), `p-1`) {
		t.Fatalf("got %q, out %s", got, out.String())
	}
}

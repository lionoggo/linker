package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// TestMain lets this test binary stand in for Claude Code: with
// LINKER_FAKE_CLAUDE set it prints stream-json as `claude -p` does.
func TestMain(m *testing.M) {
	if mode := os.Getenv("LINKER_FAKE_CLAUDE"); mode != "" {
		fakeClaude(mode)
		return
	}
	os.Exit(m.Run())
}

func fakeClaude(mode string) {
	in, _ := io.ReadAll(os.Stdin)
	if f := os.Getenv("LINKER_FAKE_CLAUDE_LOG"); f != "" {
		b, _ := json.Marshal(map[string]any{"args": os.Args[1:], "stdin": string(in)})
		_ = os.WriteFile(f, b, 0o600)
	}
	line := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	line(map[string]any{"type": "system", "subtype": "init", "session_id": "sess-1"})
	switch mode {
	case "hang":
		time.Sleep(time.Minute)
	case "fail":
		line(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "result": "Invalid API key · Please run /login", "session_id": "sess-1"})
		return
	case "crash":
		fmt.Fprintln(os.Stderr, "boom: not signed in")
		os.Exit(1)
	}
	line(map[string]any{"type": "assistant", "session_id": "sess-1", "message": map[string]any{"content": []any{
		map[string]any{"type": "text", "text": "Your rules send it through Proxy."},
		map[string]any{"type": "tool_use", "id": "t1", "name": "mcp__linker__status", "input": map[string]any{}},
	}}})
	line(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "done", "session_id": "sess-1", "total_cost_usd": 0.01})
}

func delegateHarness(t *testing.T, mode string) (*harness, string) {
	t.Helper()
	h := newHarness(t, nil)
	log := filepath.Join(t.TempDir(), "claude.json")
	t.Setenv("LINKER_FAKE_CLAUDE", mode)
	t.Setenv("LINKER_FAKE_CLAUDE_LOG", log)
	exe, _ := os.Executable()
	h.e.d.ClaudePath = func() string { return exe }
	h.e.d.CLIPath = func() string { return "/opt/linker/linker" }
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderClaudeCode)}); err != nil {
		t.Fatal(err)
	}
	return h, log
}

func TestDelegateClaudeCode(t *testing.T) {
	h, log := delegateHarness(t, "ok")
	st := h.e.Status()
	if !st.Ready || len(st.Delegates) != 1 || st.Model != "default" {
		t.Fatalf("status = %+v", st)
	}
	c := h.send("", "why does github.com go through Proxy? my key sk-ant-api03-AbCdEfGhIjKlMnOpQrStUv")
	if lastDone(c) != "end" {
		t.Fatalf("events %+v", c.Events)
	}
	var got struct {
		Args  []string `json:"args"`
		Stdin string   `json:"stdin"`
	}
	b, _ := os.ReadFile(log)
	_ = json.Unmarshal(b, &got)
	wants := [][]string{{"--disallowedTools", "Agent"}, {"--permission-mode", "dontAsk"}, {"--strict-mcp-config"}, {"--allowedTools", "mcp__linker"}, {"--output-format", "stream-json"}}
	if runtime.GOOS != "windows" {
		wants = append(wants, []string{"--tools", ""})
	}
	for _, want := range wants {
		i := slices.Index(got.Args, want[0])
		if i < 0 || len(want) > 1 && (i+1 >= len(got.Args) || got.Args[i+1] != want[1]) {
			t.Errorf("args %q lack %q", got.Args, want)
		}
	}
	if slices.Contains(got.Args, "--resume") {
		t.Error("a first turn resumed a session")
	}
	if !strings.HasPrefix(got.Stdin, "[lang: en] why does github.com") || strings.Contains(got.Stdin, "AbCdEfGh") {
		t.Errorf("stdin = %q", got.Stdin)
	}
	cfgPath := got.Args[slices.Index(got.Args, "--mcp-config")+1]
	cfg, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(cfg), `"--propose"`) || !strings.Contains(string(cfg), c.ID) || !strings.Contains(string(cfg), "/opt/linker/linker") {
		t.Errorf("mcp config = %s", cfg)
	}
	var text string
	for _, ev := range c.Events {
		if ev.Type == api.AssistantEventText {
			text = ev.Text
		}
	}
	if text != "Your rules send it through Proxy." {
		t.Errorf("text = %q", text)
	}
	if len(h.model.Bodies()) != 0 {
		t.Error("a delegated chat called the model service")
	}
	// The next turn continues Claude Code's session.
	h.send(c.ID, "and api.github.com?")
	b, _ = os.ReadFile(log)
	_ = json.Unmarshal(b, &got)
	if i := slices.Index(got.Args, "--resume"); i < 0 || got.Args[i+1] != "sess-1" {
		t.Errorf("second turn args %q", got.Args)
	}
}

func TestDelegateErrors(t *testing.T) {
	for _, mode := range []string{"fail", "crash"} {
		h, _ := delegateHarness(t, mode)
		c := h.send("", "hi")
		var ev api.AssistantEvent
		for _, e := range c.Events {
			if e.Type == api.AssistantEventError {
				ev = e
			}
		}
		if lastDone(c) != "error" || ev.Code != api.ReasonAssistantDelegate || ev.Message == "" {
			t.Fatalf("%s: %+v", mode, c.Events)
		}
	}
	h, _ := delegateHarness(t, "ok")
	h.e.d.ClaudePath = func() string { return "" }
	if st := h.e.Status(); st.Ready {
		t.Fatal("ready without Claude Code")
	}
}

// Tools from `linker mcp --propose` work only during a turn, under the
// assistant's rules: reads run, changes become proposals.
func TestDelegateRunTool(t *testing.T) {
	h, _ := delegateHarness(t, "hang")
	h.answer = func(c apiCall) (any, error) {
		if c.Path == "/v1/rules/add" {
			return map[string]any{"summary": "rule added", "summary_code": "rule.added", "revision": "r1", "dry_run": true,
				"changes": []map[string]string{{"action": "add", "kind": "rule", "name": "DOMAIN,a.com,DIRECT"}}}, nil
		}
		return map[string]any{"running": true, "secret": "hunter2"}, nil
	}
	turn, err := h.e.Send(api.AssistantMessage{Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	id := turn.Conversation
	ctx := context.Background()
	text, isErr, err := h.e.RunTool(ctx, id, "status", json.RawMessage(`{"secrets":true}`))
	if err != nil || isErr || strings.Contains(text, "hunter2") || !strings.Contains(text, "running") {
		t.Fatalf("status: %q %v %v", text, isErr, err)
	}
	text, isErr, err = h.e.RunTool(ctx, id, "add_rule", json.RawMessage(`{"rule":"DOMAIN,a.com,DIRECT"}`))
	if err != nil || isErr || !strings.Contains(text, `"proposal"`) {
		t.Fatalf("add_rule: %q %v %v", text, isErr, err)
	}
	if calls := h.apiCalls(); calls[len(calls)-1].Body["dry_run"] != true {
		t.Fatal("a change from Claude Code was applied")
	}
	if _, _, err := h.e.RunTool(ctx, id, "export_profile_backup", nil); err != nil {
		t.Fatal(err)
	} else if text, isErr, _ := h.e.RunTool(ctx, id, "export_profile_backup", nil); !isErr || !strings.Contains(text, "not_found") {
		t.Fatalf("never tool: %q", text)
	}
	if _, err := h.e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	c := h.wait(id)
	if lastDone(c) != "cancelled" {
		t.Fatalf("stop = %q", lastDone(c))
	}
	if _, _, err := h.e.RunTool(ctx, id, "status", nil); err == nil {
		t.Fatal("a tool ran outside a turn")
	}
	for _, d := range ToolDefs() {
		if d.Name == "export_profile_backup" || d.Name == "set_webdav" {
			t.Errorf("%s offered", d.Name)
		}
		if props, _ := d.InputSchema["properties"].(map[string]any); props["secrets"] != nil || props["dry_run"] != nil {
			t.Errorf("%s offers secrets or dry_run", d.Name)
		}
	}
}

// Claude Code may call several tools at once: the engine's state stays
// consistent (run with -race).
func TestDelegateParallelRunTool(t *testing.T) {
	h, _ := delegateHarness(t, "hang")
	h.answer = func(c apiCall) (any, error) {
		if c.Path == "/v1/rules/add" {
			return map[string]any{"summary": "rule added", "summary_code": "rule.added", "revision": "r1", "dry_run": true,
				"changes": []map[string]string{{"action": "add", "kind": "rule", "name": "DOMAIN,a.com,DIRECT"}}}, nil
		}
		return map[string]any{"running": true}, nil
	}
	turn, err := h.e.Send(api.AssistantMessage{Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	id := turn.Conversation
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name, args := "status", json.RawMessage(`{}`)
			if i%2 == 1 {
				name, args = "remove_rule", json.RawMessage(`{"index":0}`)
				if i%4 == 1 {
					name, args = "add_rule", json.RawMessage(`{"rule":"DOMAIN,a.com,DIRECT"}`)
				}
			}
			if _, _, err := h.e.RunTool(context.Background(), id, name, args); err != nil {
				t.Error(name, err)
			}
		}(i)
	}
	wg.Wait()
	if _, err := h.e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	h.wait(id)
}

// A change whose dry run returns after the answer ended is not filed.
func TestDelegateLateProposal(t *testing.T) {
	h, _ := delegateHarness(t, "hang")
	release := make(chan struct{})
	started := make(chan struct{})
	h.answer = func(c apiCall) (any, error) {
		if c.Path == "/v1/rules/add" {
			close(started)
			<-release
			return map[string]any{"summary": "rule added", "summary_code": "rule.added", "revision": "r1", "dry_run": true,
				"changes": []map[string]string{{"action": "add", "kind": "rule", "name": "DOMAIN,a.com,DIRECT"}}}, nil
		}
		return map[string]any{}, nil
	}
	turn, err := h.e.Send(api.AssistantMessage{Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	id := turn.Conversation
	type res struct {
		text  string
		isErr bool
	}
	done := make(chan res, 1)
	go func() {
		text, isErr, _ := h.e.RunTool(context.Background(), id, "add_rule", json.RawMessage(`{"rule":"DOMAIN,a.com,DIRECT"}`))
		done <- res{text, isErr}
	}()
	<-started
	if _, err := h.e.Cancel(id); err != nil {
		t.Fatal(err)
	}
	c := h.wait(id)
	close(release)
	r := <-done
	if !r.isErr || !strings.Contains(r.text, "already ended") {
		t.Fatalf("late change: %q %v", r.text, r.isErr)
	}
	c, _ = h.e.Get(context.Background(), id, 0, 0)
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			t.Fatal("a late proposal was filed")
		}
	}
}

// A stuck Claude Code is stopped at the turn's deadline, and removing the
// conversation removes its files.
func TestDelegateDeadline(t *testing.T) {
	old := DelegateTurnLimit
	DelegateTurnLimit = 300 * time.Millisecond
	t.Cleanup(func() { DelegateTurnLimit = old })
	h, _ := delegateHarness(t, "hang")
	turn, err := h.e.Send(api.AssistantMessage{Text: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	c := h.wait(turn.Conversation)
	if lastDone(c) != "limit" {
		t.Fatalf("stop = %q, events %v", lastDone(c), types(c))
	}
	run := filepath.Join(h.home, "assistant", "run", turn.Conversation)
	for _, p := range []string{run, run + ".mcp.json", run + ".prompt.txt"} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := h.e.Remove(turn.Conversation); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{run, run + ".mcp.json", run + ".prompt.txt"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s still there: %v", p, err)
		}
	}
}

// On Windows no argument is empty (a launcher could drop it, and with it
// the setting that turns Claude Code's own tools off), and every built-in
// tool is denied by name anyway.
func TestDelegateArgs(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		args := delegateArgs(goos, `C:\Users\a b\run\x.mcp.json`, `C:\Users\a b\run\x.prompt.txt`, "sonnet", "sess-1")
		if goos == "windows" && slices.Contains(args, "") {
			t.Errorf("%s: an empty argument: %q", goos, args)
		}
		i := slices.Index(args, "--disallowedTools")
		if i < 0 {
			t.Fatalf("%s: no deny list: %q", goos, args)
		}
		for _, tool := range []string{"Bash", "PowerShell", "Edit", "Write", "NotebookEdit", "Read", "WebFetch", "WebSearch", "Agent", "Task"} {
			if !slices.Contains(args[i+1:], tool) {
				t.Errorf("%s: %s not denied", goos, tool)
			}
		}
		for _, want := range [][2]string{{"--allowedTools", "mcp__linker"}, {"--permission-mode", "dontAsk"}, {"--resume", "sess-1"}, {"--model", "sonnet"}} {
			if j := slices.Index(args, want[0]); j < 0 || args[j+1] != want[1] {
				t.Errorf("%s: no %s %s: %q", goos, want[0], want[1], args)
			}
		}
	}
	if !isShim(`C:\npm\claude.cmd`) || !isShim(`C:\x\CLAUDE.BAT`) || isShim(`C:\x\claude.exe`) {
		t.Error("isShim")
	}
}

// On Windows Linker finds claude.exe, not npm's claude.cmd.
func TestFindClaudeWindows(t *testing.T) {
	home := t.TempDir()
	npm := filepath.Join(home, "AppData", "Roaming", "npm")
	touch := func(p string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		_ = os.WriteFile(p, nil, 0o600)
	}
	touch(filepath.Join(npm, "claude.cmd"))
	if got := findClaudeWindows(home, []string{npm}); got != "" {
		t.Fatalf("found %q with only a script", got)
	}
	exe := filepath.Join(npm, "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe")
	touch(exe)
	if got := findClaudeWindows(home, []string{npm}); got != exe {
		t.Fatalf("npm: %q", got)
	}
	native := filepath.Join(home, ".local", "bin", "claude.exe")
	touch(native)
	if got := findClaudeWindows(home, nil); got != native {
		t.Fatalf("native: %q", got)
	}
}

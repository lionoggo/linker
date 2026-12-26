package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant/fakemodel"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/daemon"
)

// The assistant through the CLI against a real core: set up (the key on
// stdin), ask, get a proposal, apply it; the rule is then in the profile
// and the recovery point is named for Undo.
func TestAssistantThroughCLI(t *testing.T) {
	h := newHarness(t)
	model := &fakemodel.Server{Script: func(n int, body []byte) fakemodel.Reply {
		switch n {
		case 0:
			return fakemodel.Reply{Text: "Let me check.", Calls: []fakemodel.Call{{Name: "explain_route", Input: map[string]any{"host": "example.org"}}}}
		case 1:
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN-SUFFIX,example.org,DIRECT"}}}}
		}
		return fakemodel.Reply{Text: "Apply the card to send example.org direct."}
	}}
	srv := httptest.NewServer(model)
	defer srv.Close()

	if code, _, _ := h.run("assistant", "set-key", "--provider", "openai", "--key", "sk-on-the-command-line"); code == 0 {
		t.Fatal("a key on the command line was taken")
	}
	// The key goes with the address: set the address first.
	h.ok(nil, "assistant", "set", "--provider", "openai", "--base-url", srv.URL+"/v1", "--model", "fake-model")
	if code, out, errs := h.runIn("sk-openai-fixture-key-123456\n", "assistant", "set-key", "--provider", "openai", "--key", "-"); code != 0 {
		t.Fatalf("set-key: %d %s %s", code, out, errs)
	}
	var st api.Assistant
	h.ok(&st, "assistant", "show")
	if !st.Ready || !st.KeySet || st.Provider != "openai" {
		t.Fatalf("show = %+v", st)
	}

	code, out, errs := h.run("assistant", "ask", "--text", "send example.org direct")
	if code != 0 {
		t.Fatalf("ask: %d %s %s", code, out, errs)
	}
	var res struct {
		Conversation string               `json:"conversation"`
		Events       []api.AssistantEvent `json:"events"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	var p *api.AssistantProposal
	for _, ev := range res.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil || p.Status != api.ProposalPending {
		t.Fatalf("no pending proposal in %s", out)
	}
	if h.model(model) != 3 {
		t.Fatalf("%d model calls", h.model(model))
	}
	if auth := model.Headers()[0].Get("Authorization"); auth != "Bearer sk-openai-fixture-key-123456" {
		t.Fatalf("authorization = %q", auth)
	}
	_, before, _ := h.run("rule", "list")
	if strings.Contains(before, "example.org") {
		t.Fatal("the proposal changed the rules before it was applied")
	}
	if code, _, _ := h.run("assistant", "apply", "--proposal", p.ID, "--dry-run"); code != 10 {
		t.Fatalf("apply --dry-run exit %d", code)
	}
	var applied api.AssistantApplied
	h.ok(&applied, "assistant", "apply", "--proposal", p.ID)
	if applied.Proposal.Status != api.ProposalApplied || applied.Proposal.BackupID == "" {
		t.Fatalf("applied = %+v", applied.Proposal)
	}
	if _, after, _ := h.run("rule", "list"); !strings.Contains(after, "DOMAIN-SUFFIX,example.org,DIRECT") {
		t.Fatalf("rules = %s", after)
	}
	var list []api.AssistantConversationInfo
	h.ok(&list, "assistant", "list")
	if len(list) != 1 || list[0].ID != res.Conversation {
		t.Fatalf("list = %+v", list)
	}
	h.ok(nil, "assistant", "remove", "--id", "all")
	// The key never shows.
	_, out, _ = h.run("assistant", "show")
	if strings.Contains(out, "sk-openai-fixture") {
		t.Fatal("assistant show prints the key")
	}
}

func (h *harness) model(m *fakemodel.Server) int { return len(m.Bodies()) }

// TestMain lets this test binary stand in for Claude Code: it reads the
// prompt and waits, as a turn still being answered does.
func TestMain(m *testing.M) {
	if os.Getenv("LINKER_FAKE_CLAUDE") == "hang" {
		_, _ = io.ReadAll(os.Stdin)
		fmt.Println(`{"type":"system","subtype":"init","session_id":"s"}`)
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

// A chat handed to Claude Code: `linker mcp --propose` (what Claude Code
// starts) offers no tool that hands out secrets, reads with secrets
// masked, and turns a change into a proposal the person applies.
func TestAssistantProposeMCP(t *testing.T) {
	exe, _ := os.Executable()
	t.Setenv("LINKER_FAKE_CLAUDE", "hang")
	harnessConfig = func(c *daemon.Config) { c.ClaudeCode, c.LinkerCLI = exe, exe }
	defer func() { harnessConfig = nil }()
	h := newHarness(t)
	const pw = "ProposeFixturePw-1"
	h.ok(nil, "node", "import", "--text", "trojan://"+pw+"@127.0.0.1:9#pr-tr")
	h.ok(nil, "assistant", "set", "--provider", "claude-code")
	c, err := client.New(h.home)
	if err != nil {
		t.Fatal(err)
	}
	var turn api.AssistantTurn
	if err := c.Do(context.Background(), http.MethodPost, "/v1/assistant/conversations", api.AssistantMessage{Text: "route example.org direct"}, &turn); err != nil {
		t.Fatal(err)
	}
	rpc := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_nodes","arguments":{"secrets":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"add_rule","arguments":{"rule":"DOMAIN-SUFFIX,example.org,DIRECT"}}}`,
	}, "\n") + "\n"
	code, out, errs := h.runIn(rpc, "mcp", "--propose", "--conversation", turn.Conversation)
	if code != 0 {
		t.Fatalf("mcp --propose: %d %s %s", code, out, errs)
	}
	if strings.Contains(out, pw) {
		t.Fatal("a secret reached Claude Code")
	}
	if strings.Contains(out, `"name":"export_profile_backup"`) || strings.Contains(out, `"name":"set_webdav"`) {
		t.Fatal("a tool that hands out secrets is offered")
	}
	if !strings.Contains(out, "pr-tr") || !strings.Contains(out, `\"proposal\"`) {
		t.Fatalf("out = %s", out)
	}
	if _, rules, _ := h.run("rule", "list"); strings.Contains(rules, "example.org") {
		t.Fatal("a change from Claude Code was applied")
	}
	var conv api.AssistantConversation
	h.ok(&conv, "assistant", "get", "--id", turn.Conversation)
	h.ok(nil, "assistant", "cancel", "--id", turn.Conversation)
	// Outside a turn the tools are refused.
	_, out, _ = h.runIn(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"status","arguments":{}}}`+"\n", "mcp", "--propose", "--conversation", turn.Conversation)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(out, "assistant.delegate") && time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond)
		_, out, _ = h.runIn(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"status","arguments":{}}}`+"\n", "mcp", "--propose", "--conversation", turn.Conversation)
	}
	if !strings.Contains(out, "assistant.delegate") {
		t.Fatalf("after cancel: %s", out)
	}
}

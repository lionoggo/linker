package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant/fakemodel"
)

type memSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSecrets) Get(n string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[n]
	return v, ok, nil
}
func (s *memSecrets) Set(n, v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[n] = v
	return nil
}
func (s *memSecrets) Delete(n string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, n)
	return nil
}

// apiCall is one request the engine made to the daemon API.
type apiCall struct {
	Client, Method, Path string
	Body                 map[string]any
}

type harness struct {
	t       *testing.T
	e       *Engine
	model   *fakemodel.Server
	srv     *httptest.Server
	secrets *memSecrets
	home    string
	rev     string
	mu      sync.Mutex
	calls   []apiCall
	answer  func(c apiCall) (any, error)
}

func newHarness(t *testing.T, script func(n int, body []byte) fakemodel.Reply) *harness {
	t.Helper()
	h := &harness{t: t, home: t.TempDir(), secrets: &memSecrets{m: map[string]string{}}, rev: "r1"}
	h.model = &fakemodel.Server{Script: script}
	h.srv = httptest.NewServer(h.model)
	t.Cleanup(h.srv.Close)
	h.secrets.m[keyName(ProviderAnthropic)] = "sk-ant-test-key-0123456789"
	h.e = h.engine()
	return h
}

func (h *harness) engine() *Engine {
	return New(Deps{
		Home:    h.home,
		Secrets: h.secrets,
		Call: func(ctx context.Context, client, method, path string, in, out any) error {
			c := apiCall{Client: client, Method: method, Path: path}
			if in != nil {
				b, _ := json.Marshal(in)
				_ = json.Unmarshal(b, &c.Body)
			}
			h.mu.Lock()
			h.calls = append(h.calls, c)
			answer := h.answer
			h.mu.Unlock()
			var v any = map[string]any{"ok": true}
			if answer != nil {
				var err error
				if v, err = answer(c); err != nil {
					return err
				}
			}
			b, _ := json.Marshal(v)
			if raw, ok := out.(*json.RawMessage); ok {
				*raw = b
				return nil
			}
			return json.Unmarshal(b, out)
		},
		Redact:        func(s string) string { return strings.ReplaceAll(s, "hunter2", "***") },
		Revision:      func() string { h.mu.Lock(); defer h.mu.Unlock(); return h.rev },
		AnthropicBase: h.srv.URL,
	})
}

func (h *harness) apiCalls() []apiCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]apiCall(nil), h.calls...)
}

// send sends a message and waits for the turn to end.
func (h *harness) send(conv, text string) api.AssistantConversation {
	h.t.Helper()
	turn, err := h.e.Send(api.AssistantMessage{Text: text, Conversation: conv, Lang: "en"})
	if err != nil {
		h.t.Fatal(err)
	}
	return h.wait(turn.Conversation)
}

func (h *harness) wait(id string) api.AssistantConversation {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		c, err := h.e.Get(context.Background(), id, 0, 0)
		if err != nil {
			h.t.Fatal(err)
		}
		if !c.Running {
			return c
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatal("turn did not end")
	return api.AssistantConversation{}
}

func types(c api.AssistantConversation) []string {
	var out []string
	for _, ev := range c.Events {
		out = append(out, ev.Type)
	}
	return out
}

func lastDone(c api.AssistantConversation) string {
	for i := len(c.Events) - 1; i >= 0; i-- {
		if c.Events[i].Type == api.AssistantEventDone {
			return c.Events[i].Stop
		}
	}
	return ""
}

func TestReadToolThenAnswer(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Text: "Let me look.", Calls: []fakemodel.Call{{Name: "status", Input: map[string]any{"brief": true}}}}
		}
		return fakemodel.Reply{Text: "Linker is on, in rule mode."}
	})
	h.answer = func(c apiCall) (any, error) {
		return map[string]any{"running": true, "mode": "rule", "secret": "hunter2"}, nil
	}
	c := h.send("", "Is Linker on?")
	if got := lastDone(c); got != "end" {
		t.Fatalf("stop = %q, events %v", got, types(c))
	}
	calls := h.apiCalls()
	if len(calls) != 1 || calls[0].Path != "/v1/status?brief=true" || calls[0].Client != ClientPrefix+c.ID {
		t.Fatalf("api calls = %+v", calls)
	}
	bodies := h.model.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("%d model calls", len(bodies))
	}
	var req map[string]any
	_ = json.Unmarshal(bodies[0], &req)
	if req["model"] != DefaultModel {
		t.Errorf("model = %v", req["model"])
	}
	if oc, _ := req["output_config"].(map[string]any); oc["effort"] != DefaultEffort {
		t.Errorf("output_config = %v", req["output_config"])
	}
	if req["fallbacks"] != "default" {
		t.Errorf("fallbacks = %v", req["fallbacks"])
	}
	if !strings.Contains(string(bodies[0]), `"cache_control"`) {
		t.Error("no cache_control")
	}
	if !strings.Contains(string(bodies[0]), "[lang: en] Is Linker on?") {
		t.Error("the message was not sent with its language")
	}
	if !strings.Contains(string(bodies[1]), "rule") || strings.Contains(string(bodies[1]), "hunter2") {
		t.Errorf("second call's tool result: %s", bodies[1])
	}
	if got := h.model.Headers()[0].Get("Authorization"); got != "Bearer sk-ant-test-key-0123456789" {
		t.Errorf("authorization = %q", got)
	}
	var text string
	for _, ev := range c.Events {
		if ev.Type == api.AssistantEventText {
			text = ev.Text
		}
		if ev.Type == api.AssistantEventTool && ev.Tool.Status != "done" {
			t.Errorf("tool step %+v", ev.Tool)
		}
	}
	if text != "Linker is on, in rule mode." {
		t.Errorf("last text = %q", text)
	}
	st := h.e.Status()
	if st.Usage.Input == 0 || st.Usage.CostEstimate <= 0 {
		t.Errorf("usage = %+v", st.Usage)
	}
}

func TestChangeBecomesProposal(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN-SUFFIX,a.com,DIRECT", "dry_run": false}}}}
		}
		return fakemodel.Reply{Text: "I suggest a rule; apply it if it looks right."}
	})
	h.answer = func(c apiCall) (any, error) {
		ch := map[string]any{"summary": "rule added", "summary_code": "rule.added", "summary_args": map[string]string{"rule": "DOMAIN-SUFFIX,a.com,DIRECT", "pos": "0"}, "revision": "r1",
			"changes": []map[string]string{{"action": "add", "kind": "rule", "name": "DOMAIN-SUFFIX,a.com,DIRECT"}}}
		if c.Body["dry_run"] == true {
			ch["dry_run"] = true
		} else {
			ch["applied"], ch["backup_id"] = true, "b-1"
		}
		return ch, nil
	}
	c := h.send("", "send a.com direct")
	if len(h.apiCalls()) != 1 || h.apiCalls()[0].Body["dry_run"] != true {
		t.Fatalf("the change was not only checked: %+v", h.apiCalls())
	}
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil || p.Status != api.ProposalPending || p.TitleCode != "rule.added" || p.Revision != "r1" || !p.DryRun {
		t.Fatalf("proposal = %+v", p)
	}
	if !strings.Contains(string(h.model.Bodies()[1]), p.ID) {
		t.Error("the model was not told the proposal id")
	}
	// The assistant may not apply it.
	if _, err := h.e.Apply(context.Background(), p.ID, ClientPrefix+c.ID, false); err == nil {
		t.Fatal("the assistant applied its own proposal")
	}
	// The settings changed meanwhile: checked again, not applied.
	h.mu.Lock()
	h.rev = "r2"
	h.mu.Unlock()
	if _, err := h.e.Apply(context.Background(), p.ID, "app", false); err == nil || err.(*api.Error).ReasonCode != "assistant.preview_stale" {
		t.Fatalf("stale apply: %v", err)
	}
	if calls := h.apiCalls(); calls[len(calls)-1].Body["dry_run"] != true {
		t.Fatal("a stale proposal was applied")
	}
	h.mu.Lock()
	h.rev = "r1"
	h.mu.Unlock()
	res, err := h.e.Apply(context.Background(), p.ID, "app", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Proposal.Status != api.ProposalApplied || res.Proposal.BackupID != "b-1" {
		t.Fatalf("applied = %+v", res.Proposal)
	}
	last := h.apiCalls()[len(h.apiCalls())-1]
	if _, has := last.Body["dry_run"]; has || last.Client != "app" || last.Path != "/v1/rules/add" {
		t.Fatalf("apply call = %+v", last)
	}
	if _, err := h.e.Apply(context.Background(), p.ID, "app", false); err == nil {
		t.Fatal("applied twice")
	}
	// The model hears about it with the next message.
	n := len(h.model.Bodies())
	h.send(c.ID, "thanks")
	if !strings.Contains(string(h.model.Bodies()[n]), "the person applied proposal "+p.ID) {
		t.Error("the model was not told the proposal was applied")
	}
}

// A card shows only the warnings its change brings, not the ones the
// profile has already.
func TestProposalShowsNewWarningsOnly(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN-SUFFIX,a.com,DIRECT"}}}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	h.e.d.ProfileWarnings = func() []string { return []string{`group "Smart": a Linker extension`} }
	h.answer = func(c apiCall) (any, error) {
		return map[string]any{"summary": "rule added", "summary_code": "rule.added", "revision": "r1", "dry_run": true,
			"warnings": []string{`group "Smart": a Linker extension`, "rule 3 is never reached"}}, nil
	}
	c := h.send("", "send a.com direct")
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			var pv struct{ Warnings []string }
			_ = json.Unmarshal(ev.Proposal.Preview, &pv)
			if len(pv.Warnings) != 1 || pv.Warnings[0] != "rule 3 is never reached" {
				t.Fatalf("warnings = %q", pv.Warnings)
			}
			return
		}
	}
	t.Fatal("no proposal")
}

func TestDestructiveAfterReadingIsMarked(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		switch n {
		case 0:
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "list_nodes"}}}
		case 1:
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "stop"}}}
		}
		return fakemodel.Reply{Text: "done"}
	})
	c := h.send("", "turn it off")
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil || p.Class != ClassDestructive || !p.Untrusted {
		t.Fatalf("proposal = %+v", p)
	}
	if _, err := h.e.Reject(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.e.Apply(context.Background(), p.ID, "app", false); err == nil {
		t.Fatal("a declined proposal was applied")
	}
}

func TestSecretsStrippedAndNeverTools(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{
				{Name: "list_listeners", Input: map[string]any{"secrets": true}},
				{Name: "export_profile_backup", Input: map[string]any{"include_secrets": true}},
			}}
		}
		return fakemodel.Reply{Text: "ok"}
	})
	h.send("", "show me the passwords")
	calls := h.apiCalls()
	if len(calls) != 1 || calls[0].Path != "/v1/listeners" {
		t.Fatalf("api calls = %+v", calls)
	}
	body := string(h.model.Bodies()[0])
	if strings.Contains(body, `"name":"export_profile_backup"`) || strings.Contains(body, `"name":"set_webdav"`) {
		t.Error("a never tool was offered")
	}
	if strings.Contains(body, `"secrets":{`) || strings.Contains(body, `"include_secrets":{`) {
		t.Error("an unmasking argument was offered")
	}
}

func TestPastedLinkStaysLocal(t *testing.T) {
	link := "vless://0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0@203.0.113.9:443?security=reality#Home"
	sub := "https://provider.example/api/v1/client/subscribe?token=abcdef0123456789"
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_subscription", Input: map[string]any{"name": "air", "url": "⟨secret:2⟩"}}}}
		}
		return fakemodel.Reply{Text: "proposed"}
	})
	turn, err := h.e.Send(api.AssistantMessage{Text: "my node " + link + " and my subscription " + sub + " please"})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Handles != 2 {
		t.Fatalf("handles = %d", turn.Handles)
	}
	c := h.wait(turn.Conversation)
	for _, b := range h.model.Bodies() {
		if strings.Contains(string(b), "0f1e2d3c") || strings.Contains(string(b), "abcdef0123456789") {
			t.Fatal("a pasted secret reached the model")
		}
	}
	files, _ := filepath.Glob(filepath.Join(h.home, "assistant", "conversations", "*.json"))
	for _, f := range files {
		b, _ := os.ReadFile(f)
		if strings.Contains(string(b), "abcdef0123456789") {
			t.Fatal("a pasted secret was stored in clear text")
		}
		if fi, _ := os.Stat(f); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", f, fi.Mode().Perm())
		}
	}
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil {
		t.Fatal("no proposal")
	}
	// A change that uses a pasted link is not dry-run: the secret goes to
	// no tool before the person applies it.
	if calls := h.apiCalls(); len(calls) != 0 || p.DryRun {
		t.Fatalf("calls before apply: %+v (dry_run %v)", calls, p.DryRun)
	}
	// A new engine (Linker restarted) still has the handles.
	h.e = h.engine()
	if _, err := h.e.Apply(context.Background(), p.ID, "app", false); err != nil {
		t.Fatal(err)
	}
	if last := h.apiCalls()[len(h.apiCalls())-1]; last.Body["url"] != sub {
		t.Fatalf("applied url = %v", last.Body["url"])
	}
}

func TestOpenAIProvider(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "status"}}}
		}
		return fakemodel.Reply{Text: "fine"}
	})
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp("qwen3:14b"), BaseURL: strp(h.srv.URL + "/v1")}); err != nil {
		t.Fatal(err)
	}
	if st := h.e.Status(); !st.Ready || st.KeySet {
		t.Fatalf("status = %+v", st)
	}
	c := h.send("", "hi")
	if lastDone(c) != "end" || len(h.apiCalls()) != 1 {
		t.Fatalf("events %v, calls %v", types(c), h.apiCalls())
	}
	b := h.model.Bodies()
	if !strings.Contains(string(b[1]), `"role":"tool"`) || !strings.Contains(string(b[1]), `"tool_calls"`) {
		t.Errorf("second request: %s", b[1])
	}
	if h.model.Headers()[0].Get("Authorization") != "" {
		t.Error("sent a key that is not set")
	}
}

func TestLimitsAndErrors(t *testing.T) {
	h := newHarness(t, func(n int, body []byte) fakemodel.Reply {
		return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "traffic"}}}
	})
	c := h.send("", "loop")
	if lastDone(c) != "limit" || len(h.model.Bodies()) != MaxModelCalls {
		t.Fatalf("stop %q after %d calls", lastDone(c), len(h.model.Bodies()))
	}

	h = newHarness(t, func(n int, body []byte) fakemodel.Reply { return fakemodel.Reply{Status: 401} })
	c = h.send("", "hi")
	var code string
	for _, ev := range c.Events {
		if ev.Type == api.AssistantEventError {
			code = ev.Code
		}
	}
	if code != "assistant.key_invalid" || lastDone(c) != "error" {
		t.Fatalf("events %+v", c.Events)
	}
	// A failed turn leaves the conversation usable.
	h.model.Script = nil
	if c2 := h.send(c.ID, "again"); lastDone(c2) != "end" {
		t.Fatalf("after an error: %v", types(c2))
	}
}

func TestBudget(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.e.Set(api.AssistantSettings{BudgetUSDMonth: f64(0.0000001)}); err != nil {
		t.Fatal(err)
	}
	h.send("", "hi")
	if _, err := h.e.Send(api.AssistantMessage{Text: "more"}); err == nil || err.(*api.Error).ReasonCode != "assistant.budget" {
		t.Fatalf("over budget: %v", err)
	}
}

func TestNotSetUp(t *testing.T) {
	h := newHarness(t, nil)
	_ = h.secrets.Delete(keyName(ProviderAnthropic))
	if _, err := h.e.Send(api.AssistantMessage{Text: "hi"}); err == nil || err.(*api.Error).ReasonCode != "assistant.not_setup" {
		t.Fatalf("no key: %v", err)
	}
	if err := h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderAnthropic, Key: "sk-ant-new-key-abcdefghij", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if h.e.Status().KeySet {
		t.Fatal("a checked key was saved")
	}
	if err := h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderAnthropic, Key: "sk-ant-new-key-abcdefghij"}); err != nil {
		t.Fatal(err)
	}
	if !h.e.Status().Ready {
		t.Fatal("not ready with a key")
	}
	b, _ := json.Marshal(h.e.Status())
	if strings.Contains(string(b), "sk-ant-new") {
		t.Fatal("the status shows the key")
	}
}

func TestPersistAndRemove(t *testing.T) {
	h := newHarness(t, nil)
	c := h.send("", "hello there")
	e2 := h.engine()
	list := e2.List()
	if len(list) != 1 || list[0].ID != c.ID || list[0].Title != "hello there" {
		t.Fatalf("list = %+v", list)
	}
	got, err := e2.Get(context.Background(), c.ID, c.Seq-1, 0)
	if err != nil || len(got.Events) != 1 {
		t.Fatalf("after: %+v %v", got.Events, err)
	}
	if n, err := e2.Remove("all"); err != nil || n != 1 {
		t.Fatalf("remove = %d %v", n, err)
	}
	if files, _ := filepath.Glob(filepath.Join(h.home, "assistant", "conversations", "*")); len(files) != 0 {
		t.Fatalf("left %v", files)
	}
}

func TestHandlesMask(t *testing.T) {
	for _, tc := range []struct {
		in   string
		keep bool
	}{
		{"https://github.com/chenhg5/linker", true},
		{"why is api.openai.com slow", true},
		{"DOMAIN-SUFFIX,googleusercontent.com,Proxy", true},
		{"ss://YWVzLTI1Ni1nY206cGFzcw@1.2.3.4:8388#x", false},
		{"https://example.com/sub?token=x", false},
		{"https://example.com/s/9fK2mQ8zL1pX7vB3nR5t", false},
		{"sk-ant-api03-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789", false},
		{"0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0", false},
	} {
		h := Handles{}
		out, n := h.Mask(tc.in)
		if tc.keep && (n != 0 || out != tc.in) {
			t.Errorf("%q masked to %q", tc.in, out)
		}
		if !tc.keep && (n == 0 || strings.Contains(out, tc.in)) {
			t.Errorf("%q kept: %q", tc.in, out)
		}
	}
	h := Handles{1: "x"}
	args := map[string]any{"a": "⟨secret:1⟩", "b": []any{"⟨secret:2⟩"}}
	if err := h.Fill(args); err == nil {
		t.Error("an unknown handle was accepted")
	}
	if args["a"] != "x" {
		t.Errorf("filled %v", args)
	}
}

func f64(v float64) *float64 { return &v }

var _ = http.StatusOK

// Change tools without a dry run show only their arguments on the card:
// keep the list short and known, so a new one is a decision.
func TestChangeToolsHaveDryRun(t *testing.T) {
	known := []string{"install_update", "cancel_update"}
	for _, tool := range New(Deps{}).d.Tools {
		c := Class(tool)
		if (c == ClassChange || c == ClassDestructive) && !tool.DryRun() && !slices.Contains(known, tool.Name()) {
			t.Errorf("%s changes something and has no dry_run: add one, or classify it here", tool.Name())
		}
	}
}

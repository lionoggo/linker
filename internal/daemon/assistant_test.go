package daemon

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant"
	"github.com/chenhg5/linker/internal/assistant/fakemodel"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/mcp"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/secretstore"
)

const assistantKey = "sk-ant-api03-assistant-test-key-4f3e2d1c"

// offline are read tools that would reach the internet or other apps'
// files: left out of the leak test (they return the same masked shapes).
var offline = []string{"check_update", "check_unlock", "check_network", "audit_network", "dns_query",
	"locate_nodes", "check_sites", "detect_profiles", "probe_group", "test_latency", "pick_fastest", "update_subscriptions",
	"update_rule_lists", "list_webdav_backups", "test_webdav"}

func assistantService(t *testing.T, script func(n int, body []byte) fakemodel.Reply) (*Service, *fakemodel.Server, func(core.LogLine)) {
	t.Helper()
	s, sink := logService(t)
	s.secrets = secretstore.NewFileStore(filepath.Join(s.home, "secrets"))
	model := &fakemodel.Server{Script: script}
	srv := httptest.NewServer(model)
	t.Cleanup(srv.Close)
	s.assistantBase = srv.URL
	return s, model, sink
}

func apiDo(t *testing.T, s *Service, method, path string, in any, client string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	if in != nil {
		_ = json.NewEncoder(&body).Encode(in)
	}
	req := httptest.NewRequest(method, path, &body)
	if client != "" {
		req.Header.Set(assistant.ClientHeader, client)
	}
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func waitTurn(t *testing.T, s *Service, id string) api.AssistantConversation {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		code, b := apiDo(t, s, http.MethodGet, "/v1/assistant/conversations/"+id+"?wait=5", nil, "")
		if code != http.StatusOK {
			t.Fatalf("%d %s", code, b)
		}
		var c api.AssistantConversation
		_ = json.Unmarshal(b, &c)
		if !c.Running {
			code, b = apiDo(t, s, http.MethodGet, "/v1/assistant/conversations/"+id, nil, "")
			_ = json.Unmarshal(b, &c)
			return c
		}
	}
	t.Fatal("turn did not end")
	return api.AssistantConversation{}
}

// TestAssistantSendsNoSecrets runs every read tool the assistant may use
// (asking for secrets where a tool takes that) against a profile full of
// secrets and checks that none reaches the model: not in tool results,
// logs, errors or the system prompt.
func TestAssistantSendsNoSecrets(t *testing.T) {
	const (
		dohPath   = "doh-account-id-0123456789"
		moduleTok = "module-token-zz99yy88"
		ruleTok   = "ruleset-key-77gg88hh"
		listenPW  = "listener-password-5150"
	)
	var reads []string
	for _, tool := range mcp.Tools() {
		c := assistant.Class(tool)
		if (c == assistant.ClassRead || c == assistant.ClassAction) && !slices.Contains(offline, tool.Name()) {
			reads = append(reads, tool.Name())
		}
	}
	if len(reads) < 40 {
		t.Fatalf("only %d read tools", len(reads))
	}
	// Each turn calls up to 30 tools (the limit is 40), 10 per model call.
	const perTurn = 30
	s, model, sink := assistantService(t, func(n int, body []byte) fakemodel.Reply {
		return fakemodel.Reply{Text: "done"}
	})
	model.Script = func(n int, body []byte) fakemodel.Reply {
		// n counts all model calls; each turn makes 4: three with tools, one answer.
		step := n % 4
		if step == 3 {
			return fakemodel.Reply{Text: "done"}
		}
		turnStart := (n / 4) * perTurn
		lo := turnStart + step*10
		hi := min(lo+10, turnStart+perTurn, len(reads))
		var calls []fakemodel.Call
		for _, name := range reads[min(lo, len(reads)):max(hi, min(lo, len(reads)))] {
			calls = append(calls, fakemodel.Call{Name: name, Input: map[string]any{"secrets": true, "include_secrets": true, "name": "hk", "limit": 50}})
		}
		if len(calls) == 0 {
			return fakemodel.Reply{Text: "done"}
		}
		return fakemodel.Reply{Calls: calls}
	}
	s.mu.Lock()
	s.prof.DNS.Remote = []string{"https://dns.example.net/" + dohPath, "1.1.1.1"}
	s.prof.RuleSets = append(s.prof.RuleSets, profile.RuleSet{Name: "ads-list", URL: "https://lists.example.org/ads.txt?key=" + ruleTok})
	s.prof.Listeners = append(s.prof.Listeners, profile.Listener{Name: "lan", Listen: "127.0.0.1:7920", Users: []profile.ListenerUser{{Username: "u", Password: listenPW}}})
	s.st.Modules = append(s.st.Modules, moduleMeta{Name: "ads", URL: "https://rules.example.com/ads.sgmodule?token=" + moduleTok, Enabled: true})
	s.updateLogSecrets()
	s.mu.Unlock()

	code, b := apiDo(t, s, http.MethodPost, "/v1/assistant/key", api.AssistantKey{Provider: "anthropic", Key: assistantKey}, "")
	if code != http.StatusOK {
		t.Fatalf("key: %d %s", code, b)
	}
	sink(core.LogLine{Time: time.Now(), Level: "error", Text: "outbound/shadowsocks[hk]: password " + secretPassword + " rejected; key " + assistantKey})
	sink(core.LogLine{Time: time.Now(), Level: "warn", Text: "fetch https://sub.example.com/" + secretPath + "/api?token=" + secretToken + " failed; vless://" + secretUUID + "@203.0.113.7:443"})

	conv := ""
	for turnStart := 0; turnStart < len(reads); turnStart += perTurn {
		msg := api.AssistantMessage{Text: "check everything", Conversation: conv}
		code, b := apiDo(t, s, http.MethodPost, "/v1/assistant/conversations", msg, "")
		if code != http.StatusOK {
			t.Fatalf("send: %d %s", code, b)
		}
		var turn api.AssistantTurn
		_ = json.Unmarshal(b, &turn)
		conv = turn.Conversation
		c := waitTurn(t, s, conv)
		for _, ev := range c.Events {
			if ev.Type == api.AssistantEventError {
				t.Fatalf("turn error: %+v", ev)
			}
		}
	}
	secrets := []string{secretPassword, secretUUID, secretToken, secretSubPass, secretPath, dohPath, moduleTok, ruleTok, listenPW, assistantKey,
		"203.0.113.5", "203.0.113.7", "203.0.113.9"}
	called := map[string]bool{}
	bodies := model.Bodies()
	for i, body := range bodies {
		for _, sec := range secrets {
			if bytes.Contains(body, []byte(sec)) {
				at := bytes.Index(body, []byte(sec))
				t.Errorf("model call %d contains %q: …%s…", i, sec, body[max(0, at-200):min(len(body), at+60)])
			}
		}
		var req struct {
			Messages []struct {
				Content []struct {
					Type string `json:"type"`
					Name string `json:"name"`
				} `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		for _, m := range req.Messages {
			for _, c := range m.Content {
				if c.Type == "tool_use" {
					called[c.Name] = true
				}
			}
		}
	}
	for _, name := range reads {
		if !called[name] {
			t.Errorf("%s was never called", name)
		}
	}
	// Nor is any secret kept in the conversation files.
	files, _ := filepath.Glob(filepath.Join(s.home, "assistant", "conversations", "*.json"))
	if len(files) == 0 {
		t.Fatal("no conversation file")
	}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, sec := range secrets {
			if strings.Contains(string(b), sec) {
				t.Errorf("%s contains %q", filepath.Base(f), sec)
			}
		}
	}
	// The status never shows the key.
	_, b = apiDo(t, s, http.MethodGet, "/v1/assistant", nil, "")
	if bytes.Contains(b, []byte(assistantKey)) {
		t.Fatal("GET /v1/assistant shows the key")
	}
	var st api.Assistant
	_ = json.Unmarshal(b, &st)
	if !st.KeySet || !st.Ready || st.Store != secretstore.KindFile {
		t.Fatalf("status = %+v", st)
	}
}

// A change the assistant asks for is only checked; the person applies it
// through the API, the assistant cannot, and Undo has a recovery point.
func TestAssistantProposalThroughAPI(t *testing.T) {
	s, _, _ := assistantService(t, func(n int, body []byte) fakemodel.Reply {
		if n == 0 {
			return fakemodel.Reply{Calls: []fakemodel.Call{{Name: "add_rule", Input: map[string]any{"rule": "DOMAIN-SUFFIX,example.org,DIRECT"}}}}
		}
		return fakemodel.Reply{Text: "Apply the card to send example.org direct."}
	})
	if code, b := apiDo(t, s, http.MethodPost, "/v1/assistant/key", api.AssistantKey{Provider: "anthropic", Key: assistantKey}, ""); code != http.StatusOK {
		t.Fatalf("%d %s", code, b)
	}
	before := len(profRules(s))
	_, b := apiDo(t, s, http.MethodPost, "/v1/assistant/conversations", api.AssistantMessage{Text: "example.org direct please"}, "")
	var turn api.AssistantTurn
	_ = json.Unmarshal(b, &turn)
	c := waitTurn(t, s, turn.Conversation)
	var p *api.AssistantProposal
	for _, ev := range c.Events {
		if ev.Proposal != nil {
			p = ev.Proposal
		}
	}
	if p == nil || p.TitleCode != api.SumRuleAdded || len(p.Preview) == 0 {
		t.Fatalf("proposal = %+v", p)
	}
	if len(profRules(s)) != before {
		t.Fatal("the proposal changed the profile before it was applied")
	}
	code, b := apiDo(t, s, http.MethodPost, "/v1/assistant/proposals/"+p.ID+"/apply", nil, assistant.ClientPrefix+c.ID)
	if code == http.StatusOK {
		t.Fatal("the assistant's own client applied a proposal")
	}
	code, b = apiDo(t, s, http.MethodPost, "/v1/assistant/proposals/"+p.ID+"/apply", nil, "")
	if code != http.StatusOK {
		t.Fatalf("apply: %d %s", code, b)
	}
	var applied api.AssistantApplied
	_ = json.Unmarshal(b, &applied)
	if applied.Proposal.Status != api.ProposalApplied {
		t.Fatalf("applied = %+v", applied.Proposal)
	}
	if !slices.Contains(profRules(s), "DOMAIN-SUFFIX,example.org,DIRECT") {
		t.Fatalf("rules = %v", profRules(s))
	}
}

// The LAN web page gets the assistant only when the router allows it.
func TestAssistantLANWeb(t *testing.T) {
	s, _, _ := assistantService(t, nil)
	rw := httptest.NewRecorder()
	if !s.assistantFromWeb(rw, httptest.NewRequest(http.MethodGet, "/v1/assistant/conversations", nil)) || rw.Code != http.StatusBadRequest {
		t.Fatalf("off: %d", rw.Code)
	}
	if s.assistantFromWeb(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/assistant", nil)) {
		t.Fatal("the status is refused")
	}
	on := true
	if _, err := s.AssistantSet(api.AssistantSettings{LANWeb: &on}); err != nil {
		t.Fatal(err)
	}
	if s.assistantFromWeb(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/assistant/conversations", nil)) {
		t.Fatal("refused while allowed")
	}
}

func profRules(s *Service) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.prof.Rules)
}

// An answer that cannot be encoded is a 500 with an error, not a 200
// with an empty body.
func TestWriteJSONUnencodable(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSON(rec, http.StatusOK, map[string]any{"x": json.RawMessage(`{"a":`)})
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), `"internal"`) {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

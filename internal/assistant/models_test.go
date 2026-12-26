package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

const testOpenAIKey = "sk-test-secret-0123456789abcdef"

func TestModelList(t *testing.T) {
	for in, want := range map[string][]string{
		"qwen3.7-flash, qwen3.8-flash, qwen4-35b-a3b, deepseek-v4.1-flash-1214": {"qwen3.7-flash", "qwen3.8-flash", "qwen4-35b-a3b", "deepseek-v4.1-flash-1214"},
		" qwen-plus ":             {"qwen-plus"},
		"a，b、 a ;`c`,, \"d\"\n e": {"a", "b", "c", "d", "e"},
		"qwen3:14b":               {"qwen3:14b"},
		" , ":                     nil,
	} {
		if got := modelList(in); !slices.Equal(got, want) {
			t.Errorf("modelList(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSetModelList(t *testing.T) {
	h := newHarness(t, nil)
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp("qwen3.7-flash, qwen3.8-flash,qwen-plus"), BaseURL: strp("https://dashscope.example/compatible-mode/v1")}); err != nil {
		t.Fatal(err)
	}
	if m := h.e.Status().Model; m != "qwen3.7-flash, qwen3.8-flash, qwen-plus" {
		t.Errorf("model = %q", m)
	}
	_, err := h.e.Set(api.AssistantSettings{Model: strp("qwen-plus, qwen\x00flash")})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonAssistantModelBad || ae.ReasonArgs["model"] != "qwen?flash" {
		t.Errorf("a control character: %v (%+v)", err, ae)
	}
	if _, err := h.e.Set(api.AssistantSettings{Model: strp(strings.Repeat("m", 201))}); !errors.As(err, &ae) || ae.ReasonCode != api.ReasonAssistantModelBad {
		t.Errorf("a long id: %v", err)
	}
	if _, err := h.e.Set(api.AssistantSettings{Model: strp("a b c d e f g h i")}); err == nil {
		t.Error("nine models were taken")
	}
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderClaudeCode), Model: strp("sonnet, opus")}); err == nil {
		t.Error("Claude Code took two models")
	}
}

// bailian is an OpenAI-compatible service that knows only the models in
// good, and answers the others the way DashScope and OpenAI do.
type bailian struct {
	good  []string
	mu    sync.Mutex
	asked []string
}

func (b *bailian) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &req)
	b.mu.Lock()
	b.asked = append(b.asked, req.Model)
	b.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+testOpenAIKey:
		w.WriteHeader(401)
		fmt.Fprintf(w, `{"error":{"code":"invalid_api_key","message":"Incorrect API key provided: %s"}}`, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	case slices.Contains(b.good, req.Model):
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	case strings.HasPrefix(req.Model, "qwen4"):
		w.WriteHeader(400) // DashScope's own form; this one quotes the key back
		fmt.Fprintf(w, `{"code":"InvalidParameter","message":"Model not exist. (key %s)","request_id":"1"}`, testOpenAIKey)
	default:
		w.WriteHeader(404)
		fmt.Fprintf(w, `{"error":{"code":"model_not_found","message":"The model %s does not exist or you do not have access to it.","type":"invalid_request_error"}}`, req.Model)
	}
}

func (b *bailian) models() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked)
}

func openAIHarness(t *testing.T, svc *bailian, model string) *harness {
	t.Helper()
	srv := httptest.NewServer(svc)
	t.Cleanup(srv.Close)
	h := newHarness(t, nil)
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp(model), BaseURL: strp(srv.URL + "/compatible-mode/v1")}); err != nil {
		t.Fatal(err)
	}
	return h
}

// The report: Bailian, four models typed with spaces; only deepseek's
// id exists there. The check names the three the service does not know,
// with its own answer, and never the key.
func TestCheckEachModel(t *testing.T) {
	svc := &bailian{good: []string{"deepseek-v4.1-flash-1214"}}
	h := openAIHarness(t, svc, "qwen3.7-flash, qwen3.8-flash, qwen4-35b-a3b, deepseek-v4.1-flash-1214")
	err := h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderOpenAI, Key: testOpenAIKey, DryRun: true})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonAssistantModelMissing {
		t.Fatalf("err = %v", err)
	}
	if got := ae.ReasonArgs["model"]; got != "qwen3.7-flash, qwen3.8-flash, qwen4-35b-a3b" {
		t.Errorf("model = %q", got)
	}
	if !strings.Contains(ae.Message, "qwen3.7-flash") || !strings.Contains(ae.Message, "HTTP 404") || !strings.Contains(ae.ReasonArgs["detail"], "model_not_found") {
		t.Errorf("error = %+v", ae)
	}
	if got := svc.models(); len(got) != 4 {
		t.Errorf("asked about %q", got)
	}

	// The provider's own words, without the key it quoted.
	h = openAIHarness(t, svc, "qwen4-35b-a3b")
	err = h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderOpenAI, Key: testOpenAIKey, DryRun: true})
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonAssistantModelMissing || ae.ReasonArgs["status"] != "400" ||
		!strings.HasPrefix(ae.ReasonArgs["detail"], "InvalidParameter: Model not exist.") {
		t.Fatalf("err = %v (%+v)", err, ae)
	}
	if b, _ := json.Marshal(ae); strings.Contains(string(b), testOpenAIKey) {
		t.Errorf("the key is in the error: %s", b)
	}

	// A good one passes.
	h = openAIHarness(t, svc, "deepseek-v4.1-flash-1214")
	if err := h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderOpenAI, Key: testOpenAIKey, DryRun: true}); err != nil {
		t.Fatal(err)
	}

	// A wrong key is the key's fault, and its text (which quotes the
	// key) is not passed on.
	err = h.e.SetKey(context.Background(), api.AssistantKey{Provider: ProviderOpenAI, Key: "sk-wrong-key-0123456789abcdef", DryRun: true})
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonAssistantKeyInvalid {
		t.Fatalf("err = %v", err)
	}
	if b, _ := json.Marshal(ae); strings.Contains(string(b), "sk-wrong") {
		t.Errorf("the key is in the error: %s", b)
	}
}

// In a chat the next model of the list answers when the service has no
// model by the first name, and later calls start from it.
func TestChatFallsBackToNextModel(t *testing.T) {
	svc := &bailian{good: []string{"qwen-plus"}}
	h := openAIHarness(t, svc, "qwen3.7-flash, qwen-plus")
	h.secrets.m[keyName(ProviderOpenAI)] = testOpenAIKey
	c := h.send("", "hi")
	if lastDone(c) != "end" {
		t.Fatalf("events %v", types(c))
	}
	h.send(c.ID, "again")
	if got := svc.models(); !slices.Equal(got, []string{"qwen3.7-flash", "qwen-plus", "qwen-plus"}) {
		t.Errorf("asked for %q", got)
	}

	// None known: the chat says which model the service does not have.
	svc = &bailian{}
	h = openAIHarness(t, svc, "qwen3.7-flash")
	h.secrets.m[keyName(ProviderOpenAI)] = testOpenAIKey
	c = h.send("", "hi")
	var ev api.AssistantEvent
	for _, e := range c.Events {
		if e.Type == api.AssistantEventError {
			ev = e
		}
	}
	if ev.Code != api.ReasonAssistantModelMissing || ev.Args["model"] != "qwen3.7-flash" || ev.Args["status"] != "404" {
		t.Errorf("error event = %+v", ev)
	}
}

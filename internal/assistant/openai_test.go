package assistant

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/assistant/fakemodel"
)

// Gemini 3 and later sign the first tool call of a round and answer 400
// to the next request when the signature is not sent back as it came. It
// also gives calls made together the same index.
func TestGeminiThoughtSignature(t *testing.T) {
	const sign = `{"google":{"thought_signature":"c2lnbmF0dXJl+/=="}}`
	rounds := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role  string `json:"role"`
				Calls []struct {
					ID       string          `json:"id"`
					Extra    json.RawMessage `json:"extra_content"`
					Function struct {
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"messages"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &req)
		w.Header().Set("Content-Type", "text/event-stream")
		tools := 0
		for _, m := range req.Messages {
			if m.Role == "tool" {
				tools++
			}
			if len(m.Calls) == 0 {
				continue
			}
			if len(m.Calls) != 2 || string(m.Calls[0].Extra) != sign || m.Calls[1].Extra != nil ||
				m.Calls[0].ID != "a" || m.Calls[1].ID != "b" || m.Calls[0].Function.Arguments != "{}" {
				t.Errorf("calls came back as %+v", m.Calls)
				http.Error(w, "Function call is missing a thought_signature", http.StatusBadRequest)
				return
			}
		}
		rounds++
		if tools == 0 {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"a\",\"type\":\"function\",\"extra_content\":%s,\"function\":{\"name\":\"status\",\"arguments\":\"{}\"}}]}}]}\n\n", sign)
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"b\",\"type\":\"function\",\"function\":{\"name\":\"status\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
		} else {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"fine\"},\"finish_reason\":\"stop\"}]}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	h := newHarness(t, func(int, []byte) fakemodel.Reply { return fakemodel.Reply{Text: "not used"} })
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp("gemini-3.5-flash-lite"), BaseURL: strp(srv.URL + "/v1beta/openai/")}); err != nil {
		t.Fatal(err)
	}
	c := h.send("", "WeChat is slow")
	if lastDone(c) != "end" || rounds != 2 || len(h.apiCalls()) != 2 {
		t.Fatalf("rounds %d, events %v, calls %v", rounds, types(c), h.apiCalls())
	}
}

// What a service attached goes back only to that service, also after the
// conversation was saved and read again.
func TestToolCallExtraStaysWithItsService(t *testing.T) {
	b, err := json.Marshal([]histMsg{{Role: "assistant", Calls: []toolCall{{ID: "a", Name: "status", Input: json.RawMessage("{}"), Extra: json.RawMessage(`{"google":{"thought_signature":"s"}}`), From: "https://one/v1"}}}})
	if err != nil {
		t.Fatal(err)
	}
	var hist []histMsg
	if err := json.Unmarshal(b, &hist); err != nil {
		t.Fatal(err)
	}
	for base, want := range map[string]bool{"https://one/v1": true, "https://two/v1": false} {
		out, _ := json.Marshal(openAIMessages("", hist, base))
		if got := strings.Contains(string(out), `"extra_content":{"google":{"thought_signature":"s"}}`); got != want {
			t.Errorf("%s: %s", base, out)
		}
	}
}

// deepSeek is a fake DeepSeek in thinking mode: with tools, a request
// whose earlier assistant messages leave out their reasoning_content is
// refused with 400 (api-docs.deepseek.com/guides/thinking_mode).
type deepSeek struct {
	mu       sync.Mutex
	thinking bool // the reply streams reasoning_content first
	n        int  // requests answered
	refused  int
	sentBack []string // each assistant message's reasoning_content, as received
}

func (d *deepSeek) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var req struct {
		Messages []map[string]json.RawMessage `json:"messages"`
		Tools    []json.RawMessage            `json:"tools"`
	}
	b, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(b, &req)
	tools, results := len(req.Tools) > 0, 0
	d.sentBack = nil
	for _, m := range req.Messages {
		var role, rc string
		_ = json.Unmarshal(m["role"], &role)
		_ = json.Unmarshal(m["reasoning_content"], &rc)
		if role == "tool" {
			results++
		}
		if role != "assistant" {
			continue
		}
		d.sentBack = append(d.sentBack, rc)
		if d.thinking && tools && rc == "" {
			d.refused++
			http.Error(w, `{"error":{"message":"The reasoning_content in the thinking mode must be passed back to the API."}}`, http.StatusBadRequest)
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	d.n++
	if d.thinking {
		for _, piece := range []string{fmt.Sprintf("thinking %d, ", d.n), "secret-ish detail"} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":%q}}]}\n\n", piece)
		}
	}
	if results == 0 && d.n == 1 { // the first question looks something up
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\",\"type\":\"function\",\"function\":{\"name\":\"status\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n")
	} else {
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer %d\"},\"finish_reason\":\"stop\"}]}\n\n", d.n)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (d *deepSeek) state() (n, refused int, sentBack []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.n, d.refused, append([]string(nil), d.sentBack...)
}

// DeepSeek's thinking (and Kimi's) comes back with every assistant
// message, unchanged, in later requests: without it DeepSeek answers 400
// to the next round. It is never shown or counted as the answer.
func TestDeepSeekReasoningContent(t *testing.T) {
	ds := &deepSeek{thinking: true}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	h := newHarness(t, func(int, []byte) fakemodel.Reply { return fakemodel.Reply{Text: "not used"} })
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp("deepseek-reasoner"), BaseURL: strp(srv.URL + "/v1")}); err != nil {
		t.Fatal(err)
	}
	// A tool round, then the answer; then a second question in the same
	// chat, which sends both earlier assistant messages back.
	c := h.send("", "Is Linker on?")
	if lastDone(c) != "end" || len(h.apiCalls()) != 1 {
		t.Fatalf("first turn: %v, calls %v", types(c), h.apiCalls())
	}
	c = h.send(c.ID, "And now?")
	n, refused, sentBack := ds.state()
	if lastDone(c) != "end" || refused != 0 || n != 3 {
		t.Fatalf("second turn: %v, requests %d, refused %d", types(c), n, refused)
	}
	want := []string{"thinking 1, secret-ish detail", "thinking 2, secret-ish detail"}
	if strings.Join(sentBack, "|") != strings.Join(want, "|") {
		t.Fatalf("reasoning sent back %q, want %q", sentBack, want)
	}
	var texts []string
	for _, ev := range c.Events {
		if strings.Contains(ev.Text, "thinking") || strings.Contains(ev.Text, "secret-ish") {
			t.Fatalf("an event shows the reasoning: %+v", ev)
		}
		if ev.Type == api.AssistantEventText {
			texts = append(texts, ev.Text)
		}
	}
	if strings.Join(texts, "|") != "answer 2|answer 3" {
		t.Fatalf("answers %q", texts)
	}
}

// A chat from before (its assistant messages saved without the reasoning)
// gets DeepSeek's 400 on its next turn, shown as an error that says so;
// a new chat works.
func TestDeepSeekOldConversation(t *testing.T) {
	ds := &deepSeek{}
	srv := httptest.NewServer(ds)
	defer srv.Close()
	h := newHarness(t, func(int, []byte) fakemodel.Reply { return fakemodel.Reply{Text: "not used"} })
	if _, err := h.e.Set(api.AssistantSettings{Provider: strp(ProviderOpenAI), Model: strp("deepseek-reasoner"), BaseURL: strp(srv.URL + "/v1")}); err != nil {
		t.Fatal(err)
	}
	old := h.send("", "Is Linker on?") // no reasoning given: none kept, none sent
	if lastDone(old) != "end" {
		t.Fatalf("old chat: %v", types(old))
	}
	ds.mu.Lock()
	ds.thinking = true
	ds.mu.Unlock()
	c := h.send(old.ID, "And now?")
	if lastDone(c) != "error" {
		t.Fatalf("old chat, next turn: %v", types(c))
	}
	if ev := c.Events[len(c.Events)-2]; ev.Type != api.AssistantEventError || ev.Args["status"] != "400" || !strings.Contains(ev.Message, "HTTP 400") {
		t.Fatalf("error event %+v", ev)
	}
	if c := h.send("", "Is Linker on?"); lastDone(c) != "end" {
		t.Fatalf("new chat: %v", types(c))
	}
}

// The reasoning goes back only to the service that gave it, and only
// when it gave one.
func TestReasoningStaysWithItsService(t *testing.T) {
	hist := []histMsg{
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: "a", Reasoning: "why", From: "https://one/v1"},
		{Role: "user", Text: "q2"},
		{Role: "assistant", Text: "b"},
	}
	for base, want := range map[string]int{"https://one/v1": 1, "https://two/v1": 0} {
		out, _ := json.Marshal(openAIMessages("", hist, base))
		if got := strings.Count(string(out), `"reasoning_content"`); got != want {
			t.Errorf("%s: %s", base, out)
		}
	}
}

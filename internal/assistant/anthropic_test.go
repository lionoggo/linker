package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// anthropicSrv is a Messages API that answers call n with answer.
type anthropicSrv struct {
	*httptest.Server
	mu     sync.Mutex
	paths  []string
	heads  []http.Header
	bodies []string
}

func newAnthropicSrv(t *testing.T, answer func(n int, w http.ResponseWriter, r *http.Request)) *anthropicSrv {
	t.Helper()
	s := &anthropicSrv{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		n := len(s.bodies)
		s.paths, s.heads, s.bodies = append(s.paths, r.Method+" "+r.URL.String()), append(s.heads, r.Header.Clone()), append(s.bodies, string(b))
		s.mu.Unlock()
		answer(n, w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *anthropicSrv) tries() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

// provider calls s without pauses between tries.
func (s *anthropicSrv) provider() *anthropicProvider {
	p := newAnthropic(providerConfig{Key: "sk-test", BaseURL: s.URL + "/"})
	p.wait = func(*http.Response, int) time.Duration { return 0 }
	return p
}

func event(name, data string) string { return "event: " + name + "\ndata: " + data + "\n\n" }

const (
	streamStart = "event: message_start\n" +
		`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":100,"cache_creation_input_tokens":7,"cache_read_input_tokens":50,"output_tokens":1}}}` + "\n\n" +
		"event: ping\ndata: {\"type\":\"ping\"}\n\n"
	streamThinking = "event: content_block_start\n" +
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2lnbmVk"}}` + "\n\n" +
		"event: content_block_stop\n" +
		`data: {"type":"content_block_stop","index":0}` + "\n\n"
	streamText = "event: content_block_start\n" +
		`data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":"","citations":null}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Let me "}}` + "\n\n" +
		"event: content_block_delta\n" +
		`data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"看看."}}` + "\n\n" +
		"event: content_block_stop\n" +
		`data: {"type":"content_block_stop","index":1}` + "\n\n"
)

func streamTool(parts ...string) string {
	s := event("content_block_start", `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"status","input":{},"caller":{"type":"direct"}}}`)
	for _, p := range parts {
		b, _ := json.Marshal(p)
		s += event("content_block_delta", `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":`+string(b)+`}}`)
	}
	return s + event("content_block_stop", `{"type":"content_block_stop","index":2}`)
}

func streamEnd(stop string) string {
	return event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"`+stop+`","stop_sequence":null},"usage":{"output_tokens":20}}`) +
		event("message_stop", `{"type":"message_stop"}`)
}

func sendStream(s string) func(int, http.ResponseWriter, *http.Request) {
	return func(_ int, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, s)
	}
}

var askHi = request{Model: "claude-sonnet-5-5", MaxTokens: 100, Messages: []histMsg{{Role: "user", Text: "hi"}}}

func sameJSON(t *testing.T, what, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%s: %v in %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	if string(gb) != string(wb) {
		t.Errorf("%s:\n got %s\nwant %s", what, gb, wb)
	}
}

func TestAnthropicRequest(t *testing.T) {
	s := newAnthropicSrv(t, sendStream(streamStart+streamEnd("end_turn")))
	req := request{Model: "claude-sonnet-5-5", Effort: "medium", System: "Be brief.", MaxTokens: 16000,
		Tools: []toolDef{
			{Name: "find_tools", Description: "Find.", Schema: map[string]any{"type": "object"}},
			{Name: "status", Description: "Status.", Schema: map[string]any{"type": "object", "properties": map[string]any{"brief": map[string]any{"type": "boolean"}}, "required": []string{"brief"}}},
		},
		Messages: []histMsg{
			{Role: "user", Text: "hi"},
			{Role: "assistant", Provider: ProviderAnthropic, Text: "not used", Raw: json.RawMessage(`{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"c2ln"},{"type":"text","text":"yes?"}]}`)},
			{Role: "user", Text: "go"},
			{Role: "assistant", Provider: ProviderOpenAI, Text: "ok", Calls: []toolCall{{ID: "c1", Name: "status", Input: json.RawMessage(`{"brief":true}`)}, {ID: "c2", Name: "status", Input: json.RawMessage(`{}`)}}},
			{Role: "user", Results: []toolResult{{ID: "c1", Content: "on"}, {ID: "c2", Content: "no", IsError: true}}, Text: "and?"},
		}}
	if _, err := s.provider().call(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	sameJSON(t, "body", s.bodies[0], `{
		"model": "claude-sonnet-5-5", "max_tokens": 16000, "stream": true,
		"output_config": {"effort": "medium"}, "fallbacks": "default",
		"system": [{"type": "text", "text": "Be brief.", "cache_control": {"type": "ephemeral"}}],
		"tools": [
			{"name": "find_tools", "description": "Find.", "eager_input_streaming": true, "input_schema": {"type": "object", "properties": {}}},
			{"name": "status", "description": "Status.", "eager_input_streaming": true, "cache_control": {"type": "ephemeral"},
			 "input_schema": {"type": "object", "properties": {"brief": {"type": "boolean"}}, "required": ["brief"]}}
		],
		"messages": [
			{"role": "user", "content": [{"type": "text", "text": "hi"}]},
			{"role": "assistant", "content": [{"type": "thinking", "thinking": "", "signature": "c2ln"}, {"type": "text", "text": "yes?"}]},
			{"role": "user", "content": [{"type": "text", "text": "go"}]},
			{"role": "assistant", "content": [{"type": "text", "text": "ok"},
				{"type": "tool_use", "id": "c1", "name": "status", "input": {"brief": true}},
				{"type": "tool_use", "id": "c2", "name": "status", "input": {}}]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "c1", "content": [{"type": "text", "text": "on"}]},
				{"type": "tool_result", "tool_use_id": "c2", "content": [{"type": "text", "text": "no"}], "is_error": true},
				{"type": "text", "text": "and?"}]}
		]}`)
	if s.paths[0] != "POST /v1/messages" {
		t.Errorf("path = %s", s.paths[0])
	}
	for k, want := range map[string]string{
		"Authorization": "Bearer sk-test", "Anthropic-Version": "2026-10-21", "Content-Type": "application/json",
		"Anthropic-Beta": "server-side-fallback-2026-07-01",
	} {
		if got := s.heads[0].Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}

	// A model without fallbacks gets neither the field nor the beta.
	req.Model = "claude-haiku-5-5"
	if _, err := s.provider().call(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.bodies[1], "fallbacks") || s.heads[1].Get("Anthropic-Beta") != "" {
		t.Errorf("fallbacks sent for %s", req.Model)
	}
}

func TestAnthropicStream(t *testing.T) {
	all := streamStart + streamThinking + streamText + streamTool("", `{"z":1,`, `"a":"<b>"}`) + streamEnd("tool_use")
	for name, stream := range map[string]string{"lf": all, "crlf": strings.ReplaceAll(all, "\n", "\r\n")} {
		t.Run(name, func(t *testing.T) {
			s := newAnthropicSrv(t, sendStream(stream))
			var seen []string
			r, err := s.provider().call(context.Background(), askHi, func(x string) { seen = append(seen, x) })
			if err != nil {
				t.Fatal(err)
			}
			if r.Text != "Let me 看看." || !slices.Equal(seen, []string{"Let me ", "Let me 看看."}) {
				t.Errorf("text %q, streamed %q", r.Text, seen)
			}
			if r.Stop != "tool_use" || len(r.Calls) != 1 || r.Calls[0].ID != "toolu_1" || r.Calls[0].Name != "status" || string(r.Calls[0].Input) != `{"z":1,"a":"<b>"}` {
				t.Errorf("stop %q, calls %+v", r.Stop, r.Calls)
			}
			if u := r.Usage; u.Input != 100 || u.Output != 20 || u.CacheRead != 50 || u.CacheWrite != 7 {
				t.Errorf("usage %+v", u)
			}
			// Thinking goes back as it came; "citations": null does not.
			sameJSON(t, "raw", string(r.Raw), `{"role":"assistant","content":[
				{"type":"thinking","thinking":"","signature":"c2lnbmVk"},
				{"type":"text","text":"Let me 看看."},
				{"type":"tool_use","id":"toolu_1","name":"status","input":{"z":1,"a":"<b>"},"caller":{"type":"direct"}}]}`)
		})
	}
}

// Blocks this client knows nothing about go back as they came.
func TestAnthropicKeepsUnknownBlocks(t *testing.T) {
	blocks := []string{
		`{"type":"fallback","from":{"model":"a"},"to":{"model":"b"},"trigger":{"type":"refusal"}}`,
		`{"type":"redacted_thinking","data":"abc"}`,
		`{"type":"later","deep":{"b":[1,2],"a":null}}`,
	}
	stream := streamStart
	for i, b := range blocks {
		n := string(rune('0' + i))
		stream += event("content_block_start", `{"type":"content_block_start","index":`+n+`,"content_block":`+b+`}`) +
			event("content_block_stop", `{"type":"content_block_stop","index":`+n+`}`)
	}
	r, err := newAnthropicSrv(t, sendStream(stream+streamEnd("end_turn"))).provider().call(context.Background(), askHi, nil)
	if err != nil {
		t.Fatal(err)
	}
	sameJSON(t, "raw", string(r.Raw), `{"role":"assistant","content":[`+strings.Join(blocks, ",")+`]}`)
}

func TestAnthropicStops(t *testing.T) {
	for stop, want := range map[string]string{
		"end_turn": "end", "stop_sequence": "end", "pause_turn": "end", "tool_use": "tool_use",
		"max_tokens": "max_tokens", "model_context_window_exceeded": "max_tokens", "refusal": "refusal",
	} {
		r, err := newAnthropicSrv(t, sendStream(streamStart+streamEnd(stop))).provider().call(context.Background(), askHi, nil)
		if err != nil || r.Stop != want {
			t.Errorf("%s: %q, %v; want %q", stop, r.Stop, err, want)
		}
	}
}

// Arguments cut off by max_tokens are emptied, so the history stays
// valid. When the stream just ends inside a call they stay broken: the
// call must not run with no arguments.
func TestAnthropicCutOffArguments(t *testing.T) {
	head := streamStart + streamThinking + streamText
	r, err := newAnthropicSrv(t, sendStream(head+streamTool(`{"a":`)+streamEnd("max_tokens"))).provider().call(context.Background(), askHi, nil)
	if err != nil || r.Stop != "max_tokens" || string(r.Calls[0].Input) != "{}" {
		t.Errorf("max_tokens: %+v, %v", r, err)
	}
	cut, _, _ := strings.Cut(streamTool(`{"a":`), "event: content_block_stop")
	r, err = newAnthropicSrv(t, sendStream(head+cut)).provider().call(context.Background(), askHi, nil)
	if err != nil || len(r.Calls) != 1 || json.Valid(r.Calls[0].Input) || !json.Valid(r.Raw) {
		t.Errorf("ended early: %+v, %v", r, err)
	}
}

func wantProviderError(t *testing.T, err error, code string, status int) {
	t.Helper()
	var pe *providerError
	if !errors.As(err, &pe) || pe.code != code || pe.status != status {
		t.Errorf("error = %#v, want %s with status %d", err, code, status)
	}
}

func TestAnthropicHTTPErrors(t *testing.T) {
	for _, c := range []struct {
		status int
		code   string
		tries  int
	}{
		{400, api.ReasonAssistantProvider, 1},
		{401, api.ReasonAssistantKeyInvalid, 1},
		{403, api.ReasonAssistantKeyInvalid, 1},
		{404, api.ReasonAssistantProvider, 1},
		{408, api.ReasonAssistantProvider, 3},
		{409, api.ReasonAssistantProvider, 3},
		{429, api.ReasonAssistantProvider, 3},
		{500, api.ReasonAssistantProvider, 3},
		{529, api.ReasonAssistantProvider, 3},
	} {
		s := newAnthropicSrv(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"x","message":"about sk-test"}}`)
		})
		_, err := s.provider().call(context.Background(), askHi, nil)
		wantProviderError(t, err, c.code, c.status)
		if err != nil && strings.Contains(err.Error(), "sk-test") {
			t.Errorf("%d: the service's words are in %q", c.status, err)
		}
		if s.tries() != c.tries {
			t.Errorf("%d: %d tries, want %d", c.status, s.tries(), c.tries)
		}
	}
}

func TestAnthropicRetryThenAnswer(t *testing.T) {
	s := newAnthropicSrv(t, func(n int, w http.ResponseWriter, r *http.Request) {
		switch n {
		case 0:
			w.WriteHeader(529)
		case 1:
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				c.Close()
			}
		default:
			sendStream(streamStart+streamThinking+streamText+streamEnd("end_turn"))(n, w, r)
		}
	})
	r, err := s.provider().call(context.Background(), askHi, nil)
	if err != nil || r.Text != "Let me 看看." || s.tries() != 3 {
		t.Fatalf("%+v, %v after %d tries", r, err, s.tries())
	}
	if s.bodies[2] != s.bodies[0] || s.bodies[0] == "" {
		t.Error("the retry sent another body")
	}
}

func TestAnthropicShouldRetryHeader(t *testing.T) {
	for _, c := range []struct {
		header        string
		status, tries int
	}{{"true", 400, 3}, {"false", 529, 1}} {
		s := newAnthropicSrv(t, func(_ int, w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("x-should-retry", c.header)
			w.WriteHeader(c.status)
		})
		_, err := s.provider().call(context.Background(), askHi, nil)
		wantProviderError(t, err, api.ReasonAssistantProvider, c.status)
		if s.tries() != c.tries {
			t.Errorf("x-should-retry %s: %d tries, want %d", c.header, s.tries(), c.tries)
		}
	}
}

func TestAnthropicWait(t *testing.T) {
	resp := func(k, v string) *http.Response { return &http.Response{Header: http.Header{k: {v}}} }
	for _, c := range []struct {
		resp     *http.Response
		n        int
		min, max time.Duration
	}{
		{nil, 0, 375 * time.Millisecond, 500 * time.Millisecond},
		{nil, 1, 750 * time.Millisecond, time.Second},
		{resp("X", "y"), 9, 6 * time.Second, 8 * time.Second},
		{resp("Retry-After-Ms", "20"), 0, 20 * time.Millisecond, 20 * time.Millisecond},
		{resp("Retry-After", "1.5"), 0, 1500 * time.Millisecond, 1500 * time.Millisecond},
		{resp("Retry-After", "-3"), 0, 0, 0},
		{resp("Retry-After", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)), 0, 50 * time.Second, time.Minute},
	} {
		if d := anthropicWait(c.resp, c.n); d < c.min || d > c.max {
			t.Errorf("wait(%v, %d) = %v, want %v to %v", c.resp, c.n, d, c.min, c.max)
		}
	}
}

// Once the stream started nothing is sent again: its text was shown.
func TestAnthropicMidStreamErrors(t *testing.T) {
	head := streamStart + streamThinking + streamText
	for name, c := range map[string]struct {
		answer func(int, http.ResponseWriter, *http.Request)
		code   string
		status int
	}{
		"overloaded": {sendStream(head + event("error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)), api.ReasonAssistantProvider, 200},
		"dropped": {func(n int, w http.ResponseWriter, r *http.Request) {
			sendStream(head)(n, w, r)
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, api.ReasonAssistantNetwork, 0},
		"not JSON":    {sendStream(head + event("content_block_start", `{nope`)), api.ReasonAssistantNetwork, 0},
		"wrong index": {sendStream(streamStart + streamText), api.ReasonAssistantProvider, 0},
	} {
		s := newAnthropicSrv(t, c.answer)
		_, err := s.provider().call(context.Background(), askHi, nil)
		wantProviderError(t, err, c.code, c.status)
		if s.tries() != 1 {
			t.Errorf("%s: %d tries", name, s.tries())
		}
	}
}

func TestAnthropicSilentStreamAndCancel(t *testing.T) {
	s := newAnthropicSrv(t, func(_ int, w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, streamStart)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	p := s.provider()
	p.idle = 50 * time.Millisecond
	_, err := p.call(context.Background(), askHi, nil)
	wantProviderError(t, err, api.ReasonAssistantNetwork, 0)

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := s.provider().call(ctx, askHi, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if s.tries() != 2 {
		t.Errorf("%d tries", s.tries())
	}

	// Cancelled while waiting to try again.
	busy := newAnthropicSrv(t, func(_ int, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(529) })
	p = busy.provider()
	p.wait = func(*http.Response, int) time.Duration { return time.Hour }
	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := p.call(ctx, askHi, nil); !errors.Is(err, context.Canceled) || busy.tries() != 1 {
		t.Errorf("cancelled between tries: %v after %d", err, busy.tries())
	}
}

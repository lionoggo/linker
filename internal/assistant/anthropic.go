package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// The Messages API as this client speaks it.
const (
	anthropicVersion      = "2026-10-21"
	anthropicFallbackBeta = "server-side-fallback-2026-07-01"
)

const (
	// anthropicRetries is how often a call is sent again after a
	// connection error, 408, 409, 429 or 5xx (529 is "overloaded"). A
	// stream that has started is never sent again: its text was shown.
	anthropicRetries = 2
	// anthropicMaxEvent bounds one line of the stream.
	anthropicMaxEvent = 32 << 20
)

// anthropicProvider calls the Messages API over plain HTTP: streaming,
// tool use, prompt caching on the tools and system prompt, and
// server-side refusal fallbacks where the model takes them.
type anthropicProvider struct {
	c providerConfig
	// idle is how long the stream may stay silent (the API pings).
	idle time.Duration
	// wait is the pause before retry n (from 0) after resp, nil for a
	// connection error.
	wait func(resp *http.Response, n int) time.Duration
}

func newAnthropic(c providerConfig) *anthropicProvider {
	if c.HTTP == nil {
		c.HTTP = anthropicHTTP()
	}
	if c.BaseURL == "" {
		c.BaseURL = "https://api.anthropic.com"
	}
	return &anthropicProvider{c: c, idle: 5 * time.Minute, wait: anthropicWait}
}

// anthropicHTTP is the client used when none is given: a service that
// takes the request and never answers does not hang the turn for ever.
var anthropicHTTP = sync.OnceValue(func() *http.Client {
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultClient
	}
	t = t.Clone()
	t.ResponseHeaderTimeout = 10 * time.Minute
	return &http.Client{Transport: t}
})

type anCache struct {
	Type string `json:"type"`
}

type anTool struct {
	Name                string         `json:"name"`
	Description         string         `json:"description"`
	InputSchema         map[string]any `json:"input_schema"`
	EagerInputStreaming bool           `json:"eager_input_streaming"`
	CacheControl        *anCache       `json:"cache_control,omitempty"`
}

type anText struct {
	Type         string   `json:"type"`
	Text         string   `json:"text"`
	CacheControl *anCache `json:"cache_control,omitempty"`
}

type anToolUse struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input,omitempty"`
}

type anToolResult struct {
	Type      string   `json:"type"`
	ToolUseID string   `json:"tool_use_id"`
	Content   []anText `json:"content"`
	IsError   bool     `json:"is_error,omitempty"`
}

type anMessage struct {
	Role    string `json:"role"`
	Content []any  `json:"content,omitempty"`
}

type anEffort struct {
	Effort string `json:"effort"`
}

type anRequest struct {
	Model     string    `json:"model"`
	MaxTokens int64     `json:"max_tokens"`
	Stream    bool      `json:"stream"`
	System    []anText  `json:"system,omitempty"`
	Tools     []anTool  `json:"tools,omitempty"`
	Messages  []any     `json:"messages"` // anMessage, or a reply's Raw
	Output    *anEffort `json:"output_config,omitempty"`
	Fallbacks string    `json:"fallbacks,omitempty"`
}

func anthropicBody(req request) anRequest {
	out := anRequest{Model: req.Model, MaxTokens: req.MaxTokens, Stream: true, Messages: anthropicMessages(req.Messages)}
	if req.System != "" {
		out.System = []anText{{Type: "text", Text: req.System, CacheControl: &anCache{"ephemeral"}}}
	}
	for i, t := range req.Tools {
		at := anTool{Name: t.Name, Description: t.Description, InputSchema: anthropicSchema(t.Schema), EagerInputStreaming: true}
		if i == len(req.Tools)-1 {
			// The tool list is byte-stable: cache it (with the system prompt after it).
			at.CacheControl = &anCache{"ephemeral"}
		}
		out.Tools = append(out.Tools, at)
	}
	if req.Effort != "" {
		out.Output = &anEffort{req.Effort}
	}
	if fallbackOK(req.Model) {
		out.Fallbacks = "default"
	}
	return out
}

func anthropicSchema(s map[string]any) map[string]any {
	out := map[string]any{"type": "object", "properties": map[string]any{}}
	if p := s["properties"]; p != nil {
		out["properties"] = p
	}
	if req, ok := s["required"].([]string); ok && len(req) > 0 {
		out["required"] = req
	}
	return out
}

func anthropicMessages(h []histMsg) []any {
	out := []any{}
	for _, m := range h {
		blocks := []any{}
		if m.Role == "assistant" {
			if len(m.Raw) > 0 && m.Provider == ProviderAnthropic {
				out = append(out, m.Raw)
				continue
			}
			if m.Text != "" {
				blocks = append(blocks, anText{Type: "text", Text: m.Text})
			}
			for _, c := range m.Calls {
				in := c.Input
				if !json.Valid(in) {
					in = nil
				}
				blocks = append(blocks, anToolUse{Type: "tool_use", ID: c.ID, Name: c.Name, Input: in})
			}
			out = append(out, anMessage{Role: "assistant", Content: blocks})
			continue
		}
		for _, r := range m.Results {
			blocks = append(blocks, anToolResult{Type: "tool_result", ToolUseID: r.ID, Content: []anText{{Type: "text", Text: r.Content}}, IsError: r.IsError})
		}
		if m.Text != "" {
			blocks = append(blocks, anText{Type: "text", Text: m.Text})
		}
		out = append(out, anMessage{Role: "user", Content: blocks})
	}
	return out
}

func (p *anthropicProvider) call(ctx context.Context, req request, onText func(string)) (reply, error) {
	body, err := json.Marshal(anthropicBody(req))
	if err != nil {
		return reply{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	resp, err := p.send(ctx, body, fallbackOK(req.Model))
	if err != nil {
		return reply{}, anthropicError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return reply{}, anthropicStatus(resp.StatusCode)
	}
	return readAnthropic(&idleReader{r: resp.Body, idle: p.idle, stop: cancel}, resp.StatusCode, onText)
}

// send sends the request until it is answered with something not worth
// another try, or the tries are used up.
func (p *anthropicProvider) send(ctx context.Context, body []byte, fallback bool) (*http.Response, error) {
	for n := 0; ; n++ {
		hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.c.BaseURL, "/")+"/v1/messages", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		hreq.Header.Set("Content-Type", "application/json")
		hreq.Header.Set("Accept", "application/json")
		hreq.Header.Set("anthropic-version", anthropicVersion)
		hreq.Header.Set("Authorization", "Bearer "+p.c.Key)
		if fallback {
			hreq.Header.Set("anthropic-beta", anthropicFallbackBeta)
		}
		resp, err := p.c.HTTP.Do(hreq)
		if ctx.Err() != nil {
			if err == nil {
				resp.Body.Close()
			}
			return nil, ctx.Err()
		}
		if n >= anthropicRetries || (err == nil && !anthropicRetry(resp)) {
			return resp, err
		}
		if err != nil {
			resp = nil
		} else {
			resp.Body.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(p.wait(resp, n)):
		}
	}
}

// anthropicRetry reports whether resp is worth another try. The service
// can say so itself.
func anthropicRetry(resp *http.Response) bool {
	switch resp.Header.Get("x-should-retry") {
	case "true":
		return true
	case "false":
		return false
	}
	switch resp.StatusCode {
	case http.StatusRequestTimeout, http.StatusConflict, http.StatusTooManyRequests:
		return true
	}
	return resp.StatusCode >= 500
}

// anthropicWait is what the service asked for, else 0.5 s doubling up to
// 8 s, less up to a quarter so clients do not come back together.
func anthropicWait(resp *http.Response, n int) time.Duration {
	if resp != nil {
		if ms, err := strconv.ParseFloat(resp.Header.Get("Retry-After-Ms"), 64); err == nil {
			return max(0, time.Duration(ms*float64(time.Millisecond)))
		}
		after := resp.Header.Get("Retry-After")
		if s, err := strconv.ParseFloat(after, 64); err == nil {
			return max(0, time.Duration(s*float64(time.Second)))
		}
		if t, err := http.ParseTime(after); err == nil {
			return max(0, time.Until(t))
		}
	}
	d := min(500*time.Millisecond<<n, 8*time.Second)
	return d - rand.N(d/4)
}

// idleReader stops the request when one read takes longer than idle.
type idleReader struct {
	r    io.Reader
	idle time.Duration
	stop func()
}

func (r *idleReader) Read(b []byte) (int, error) {
	t := time.AfterFunc(r.idle, r.stop)
	n, err := r.r.Read(b)
	if !t.Stop() && err != nil && err != io.EOF {
		// Not context.Canceled, which would read as the person's own stop.
		err = context.DeadlineExceeded
	}
	return n, err
}

type anUsage struct {
	Input      *int64 `json:"input_tokens"`
	Output     *int64 `json:"output_tokens"`
	CacheRead  *int64 `json:"cache_read_input_tokens"`
	CacheWrite *int64 `json:"cache_creation_input_tokens"`
}

// addTo overwrites u with the counts given: they are totals so far.
func (n anUsage) addTo(u *api.AssistantUsage) {
	for _, f := range []struct {
		from *int64
		to   *int64
	}{{n.Input, &u.Input}, {n.Output, &u.Output}, {n.CacheRead, &u.CacheRead}, {n.CacheWrite, &u.CacheWrite}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
}

type anEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage anUsage `json:"usage"`
	} `json:"message"`
	Block json.RawMessage `json:"content_block"`
	Delta struct {
		Type       string          `json:"type"`
		Text       string          `json:"text"`
		Partial    string          `json:"partial_json"`
		Thinking   string          `json:"thinking"`
		Signature  string          `json:"signature"`
		Citation   json.RawMessage `json:"citation"`
		StopReason string          `json:"stop_reason"`
	} `json:"delta"`
	Usage anUsage `json:"usage"`
}

// anBlock is a content block being streamed: its fields as they came,
// with the deltas put in at the end. Fields and block types this client
// does not know go back to the service untouched.
type anBlock struct {
	fields                                     map[string]json.RawMessage
	kind, id, name                             string
	text, thinking, signature, input, citation strings.Builder
	// ended: the block came whole, as far as the service is concerned.
	ended bool
}

func newAnBlock(raw json.RawMessage) (*anBlock, error) {
	b := &anBlock{}
	if err := json.Unmarshal(raw, &b.fields); err != nil {
		return nil, err
	}
	var known struct {
		Type, ID, Name, Text, Thinking, Signature string
	}
	if err := json.Unmarshal(raw, &known); err != nil {
		return nil, err
	}
	b.kind, b.id, b.name = known.Type, known.ID, known.Name
	b.text.WriteString(known.Text)
	b.thinking.WriteString(known.Thinking)
	b.signature.WriteString(known.Signature)
	return b, nil
}

// finish is the block to send back.
func (b *anBlock) finish() map[string]json.RawMessage {
	for k, v := range map[string]string{"text": b.text.String(), "thinking": b.thinking.String(), "signature": b.signature.String()} {
		if v != "" {
			b.fields[k], _ = json.Marshal(v)
		}
	}
	if b.citation.Len() > 0 {
		b.fields["citations"] = json.RawMessage("[" + b.citation.String() + "]")
	} else if string(b.fields["citations"]) == "null" {
		delete(b.fields, "citations") // null in answers, refused in requests
	}
	if in := b.input.String(); in != "" {
		if !json.Valid([]byte(in)) {
			in = "{}" // cut off by max_tokens
		}
		b.fields["input"] = json.RawMessage(in)
	}
	return b.fields
}

// readAnthropic reads one streamed answer. status is the response's,
// for an error that comes in the stream.
func readAnthropic(body io.Reader, status int, onText func(string)) (reply, error) {
	unreadable := &providerError{code: api.ReasonAssistantProvider, message: "the model's answer could not be read"}
	r := reply{Stop: "end"}
	text := ""
	var blocks []*anBlock
	err := anthropicEvents(body, func(name string, data []byte) error {
		if name == "error" {
			return anthropicStatus(status)
		}
		var ev anEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			return err
		}
		switch ev.Type {
		case "message_start":
			ev.Message.Usage.addTo(&r.Usage)
		case "content_block_start":
			b, err := newAnBlock(ev.Block)
			if err != nil || ev.Index != len(blocks) {
				return unreadable
			}
			blocks = append(blocks, b)
		case "content_block_delta":
			if ev.Index < 0 || ev.Index >= len(blocks) {
				return unreadable
			}
			b := blocks[ev.Index]
			switch ev.Delta.Type {
			case "text_delta":
				b.text.WriteString(ev.Delta.Text)
				text += ev.Delta.Text
				if onText != nil {
					onText(text)
				}
			case "input_json_delta":
				b.input.WriteString(ev.Delta.Partial)
			case "thinking_delta":
				b.thinking.WriteString(ev.Delta.Thinking)
			case "signature_delta":
				b.signature.WriteString(ev.Delta.Signature)
			case "citations_delta":
				if b.citation.Len() > 0 {
					b.citation.WriteByte(',')
				}
				b.citation.Write(ev.Delta.Citation)
			}
		case "content_block_stop":
			if ev.Index < 0 || ev.Index >= len(blocks) {
				return unreadable
			}
			blocks[ev.Index].ended = true
		case "message_stop":
			for _, b := range blocks {
				b.ended = true
			}
		case "message_delta":
			ev.Usage.addTo(&r.Usage)
			switch ev.Delta.StopReason {
			case "tool_use":
				r.Stop = "tool_use"
			case "max_tokens", "model_context_window_exceeded":
				r.Stop = "max_tokens"
			case "refusal":
				r.Stop = "refusal"
			default:
				r.Stop = "end"
			}
		}
		return nil
	})
	if err != nil {
		return reply{}, anthropicError(err)
	}
	content := []map[string]json.RawMessage{}
	for _, b := range blocks {
		f := b.finish()
		content = append(content, f)
		switch b.kind {
		case "text":
			r.Text += b.text.String()
		case "tool_use":
			in := f["input"]
			if len(in) == 0 {
				in = json.RawMessage("{}")
			}
			if s := b.input.String(); s != "" && !b.ended {
				// The stream ended inside the call: it must fail to
				// parse, not run with no arguments.
				in = json.RawMessage(s)
			}
			r.Calls = append(r.Calls, toolCall{ID: b.id, Name: b.name, Input: in})
		}
	}
	r.Raw, err = json.Marshal(map[string]any{"role": "assistant", "content": content})
	if err != nil {
		return reply{}, &providerError{code: api.ReasonAssistantProvider, message: "the model's answer could not be kept"}
	}
	return r, nil
}

// anthropicEvents gives each server-sent event with data to f, until f
// fails or the stream ends.
func anthropicEvents(body io.Reader, f func(name string, data []byte) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(nil, anthropicMaxEvent)
	name := ""
	var data []byte
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			if name != "" && name != "ping" && (len(data) > 0 || name == "error") {
				if err := f(name, data); err != nil {
					return err
				}
			}
			name, data = "", nil
			continue
		}
		field, value, _ := bytes.Cut(line, []byte(":"))
		value = bytes.TrimPrefix(value, []byte(" "))
		switch string(field) {
		case "event":
			name = string(value)
		case "data":
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, value...)
		}
	}
	return sc.Err()
}

// anthropicStatus is a refused call: the status only, never the body.
func anthropicStatus(status int) error {
	code := api.ReasonAssistantProvider
	if status == 401 || status == 403 {
		code = api.ReasonAssistantKeyInvalid
	}
	return &providerError{code: code, status: status, message: fmt.Sprintf("the model service answered HTTP %d", status)}
}

// anthropicError turns a failed call into a providerError without the
// cause, which can name the address and more.
func anthropicError(err error) error {
	var pe *providerError
	if errors.As(err, &pe) || errors.Is(err, context.Canceled) {
		return err
	}
	return &providerError{code: api.ReasonAssistantNetwork, message: "the model service could not be reached"}
}

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/chenhg5/linker/internal/api"
)

// histMsg is one message of a conversation's history, in a form every
// provider can rebuild its own request from.
type histMsg struct {
	Role string `json:"role"` // user or assistant
	// Text is what the person wrote (user) or the model's reply (assistant).
	Text string `json:"text,omitempty"`
	// Results answer the previous assistant message's tool calls (user).
	Results []toolResult `json:"results,omitempty"`
	// Calls are the tool calls an assistant message made.
	Calls []toolCall `json:"calls,omitempty"`
	// Raw is the provider's own form of an assistant message, sent back
	// unchanged (Anthropic: thinking blocks must be returned as they came).
	Raw      json.RawMessage `json:"raw,omitempty"`
	Provider string          `json:"provider,omitempty"`
	// Reasoning is an assistant message's reasoning_content (DeepSeek's
	// and Kimi's thinking), sent back unchanged to the service it came
	// from, From: DeepSeek refuses a request with tools that leaves it
	// out of any earlier assistant message. Never shown or logged.
	Reasoning string `json:"reasoning,omitempty"`
	From      string `json:"from,omitempty"`
}

type toolCall struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
	// Extra is what the service attached to the call (extra_content in
	// OpenAI's format), sent back unchanged to the same service, From:
	// Gemini 3 and later refuse the next round without the thought
	// signature in it.
	Extra json.RawMessage `json:"extra,omitempty"`
	From  string          `json:"from,omitempty"`
}

type toolResult struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// toolDef is a tool as offered to the model.
type toolDef struct {
	Name        string
	Description string
	Schema      map[string]any
}

// request is one model call.
type request struct {
	Model     string
	Effort    string
	System    string
	Tools     []toolDef
	Messages  []histMsg
	MaxTokens int64
}

// reply is what one model call produced.
type reply struct {
	Text  string
	Calls []toolCall
	Raw   json.RawMessage
	// Reasoning is the reasoning_content the service streamed, kept apart
	// from Text; From is the service's base URL.
	Reasoning, From string
	// Stop: end, tool_use, max_tokens, refusal.
	Stop  string
	Usage api.AssistantUsage
}

// provider runs model calls. onText gets the reply's text so far while it
// streams.
type provider interface {
	call(ctx context.Context, req request, onText func(string)) (reply, error)
}

// providerConfig is what a provider needs.
type providerConfig struct {
	Kind    string
	Key     string
	BaseURL string
	HTTP    *http.Client
}

func newProvider(c providerConfig) provider {
	if c.Kind == ProviderOpenAI {
		return &openAI{c}
	}
	return newAnthropic(c)
}

// providerError is a failed model call, with a reason code
// (assistant.key_invalid, assistant.provider, assistant.network) and a
// masked message.
type providerError struct {
	code    string
	status  int
	message string
	// model is the model the call asked for. detail is the service's
	// own error code and message, cut short and without the key. missing:
	// the service says it has no model by that name.
	model, detail string
	missing       bool
}

func (e *providerError) Error() string { return e.message }

// httpError is a call an OpenAI-compatible service answered with status
// (not 200) and body. The body's error code and message are kept, cut
// short and without the key, except for a refused key: that text can
// quote part of the key. (Anthropic's errors keep only the status.)
func httpError(status int, body []byte, model, key string) *providerError {
	pe := &providerError{code: api.ReasonAssistantProvider, status: status, model: model, message: fmt.Sprintf("the model service answered HTTP %d", status)}
	if status == 401 || status == 403 {
		pe.code = api.ReasonAssistantKeyInvalid
		return pe
	}
	pe.detail = errorDetail(body, key)
	if pe.detail != "" {
		pe.message += ": " + pe.detail
	}
	pe.missing = modelMissing(status, pe.detail)
	return pe
}

// errorDetail is "code: message" from an error body in the forms services
// use: OpenAI's {"error": {"code", "type", "message"}}, Ollama's {"error": "..."} and DashScope's {"code", "message"}. It is ""
// for anything else (an HTML page, say).
func errorDetail(body []byte, key string) string {
	var v struct {
		Error   json.RawMessage `json:"error"`
		Code    any             `json:"code"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	code, msg := word(v.Code), v.Message
	var inner struct {
		Code    any    `json:"code"`
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	var s string
	if json.Unmarshal(v.Error, &s) == nil {
		msg = s
	} else if json.Unmarshal(v.Error, &inner) == nil {
		if code = word(inner.Code); code == "" {
			code = inner.Type
		}
		msg = inner.Message
	}
	d := msg
	if code != "" && msg != "" {
		d = code + ": " + msg
	} else if code != "" {
		d = code
	}
	if len(key) >= 8 {
		d = strings.ReplaceAll(d, key, "***")
	}
	d = strings.Join(strings.FieldsFunc(d, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(d); len(r) > 200 {
		d = string(r[:200]) + "…"
	}
	return d
}

// word is a JSON code (a string or a number) as text.
func word(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case float64:
		return strconv.FormatFloat(c, 'f', -1, 64)
	}
	return ""
}

// modelMissing says whether an answer means "no model by that name":
// OpenAI and DashScope say model_not_found (DashScope also 400
// InvalidParameter "Model not exist"), DeepSeek "Model Not Exist", Ollama
// "model ... not found".
func modelMissing(status int, detail string) bool {
	if status != 400 && status != 404 {
		return false
	}
	d := strings.ToLower(detail)
	if !strings.Contains(d, "model") {
		return false
	}
	for _, w := range []string{"not_found", "not found", "not exist", "no such", "unknown model", "invalid model", "unsupported model"} {
		if strings.Contains(d, w) {
			return true
		}
	}
	return false
}

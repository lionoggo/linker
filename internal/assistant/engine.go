// Package assistant is Linker's built-in AI assistant: a chat that reads
// Linker's state with the MCP tools (internal/mcp) and proposes changes
// the person applies. It never applies a change itself, and nothing
// secret is sent to the model. See docs/design-ai-and-plugins.md and
// docs/assistant.md.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/mcp"
)

// Limits (docs/assistant.md).
const (
	MaxModelCalls     = 20       // model calls per turn
	MaxToolCalls      = 40       // tool calls per turn
	MaxTokens         = 16000    // per model call
	MaxResultBytes    = 24 << 10 // a tool result sent to the model
	MaxRunning        = 2        // turns running at once, in all conversations
	MaxConversations  = 50
	KeepConversations = 30 * 24 * time.Hour
	ProposalLifetime  = 30 * time.Minute
	MaxMessageBytes   = 32 << 10
	MaxEvents         = 3000 // events in one conversation
	MaxHistory        = 600  // messages kept for the model in one conversation
	findToolsName     = "find_tools"
)

// ClientHeader names the client making an API request. Requests the
// assistant makes carry "assistant/<conversation>"; the daemon refuses
// to apply proposals for them.
const ClientHeader = "X-Linker-Client"

// ClientPrefix starts ClientHeader's value on the assistant's own requests.
const ClientPrefix = "assistant/"

// Secrets keeps keys (internal/secretstore.Store).
type Secrets interface {
	Get(name string) (string, bool, error)
	Set(name, value string) error
	Delete(name string) error
}

// Deps is what the engine needs from the daemon.
type Deps struct {
	Home string
	// Call makes one daemon API request in-process; client goes in ClientHeader.
	Call func(ctx context.Context, client, method, path string, in, out any) error
	// Redact masks secrets in text the model will see (the same masking
	// as diagnostics: known secrets, URLs, server addresses).
	Redact func(string) string
	// Secrets keeps API keys and the key for handle files.
	Secrets Secrets
	// Remember masks a value in the log from now on.
	Remember func(string)
	// HTTP returns the client for calls to a model service at baseURL
	// (through Linker's own proxy when it runs).
	HTTP func(baseURL string) *http.Client
	// Revision is the profile's current revision.
	Revision func() string
	// ProfileWarnings are the warnings the profile has now (its build's),
	// so a card shows only the ones its change brings.
	ProfileWarnings func() []string
	// Event logs a coded event (optional).
	Event func(code string, args map[string]string, text string)
	Now   func() time.Time
	// Tools defaults to mcp.Tools().
	Tools []mcp.Tool
	// AnthropicBase overrides the Anthropic API address (tests).
	AnthropicBase string
	// ClaudePath finds the claude command (Claude Code); CLIPath the
	// linker command Claude Code starts as its MCP server. Empty: none.
	ClaudePath func() string
	CLIPath    func() string
}

// Engine runs conversations.
type Engine struct {
	d       Deps
	tools   map[string]mcp.Tool
	order   []string
	mu      sync.Mutex
	st      settings
	convs   map[string]*conv
	loaded  bool
	running int
}

type settings struct {
	Disabled bool               `json:"disabled,omitempty"`
	Provider string             `json:"provider,omitempty"`
	Model    string             `json:"model,omitempty"`
	BaseURL  string             `json:"base_url,omitempty"`
	Effort   string             `json:"effort,omitempty"`
	Budget   float64            `json:"budget_usd_month,omitempty"`
	LANWeb   bool               `json:"lan_web,omitempty"`
	Usage    api.AssistantUsage `json:"usage"`
}

type conv struct {
	ID        string                   `json:"id"`
	Title     string                   `json:"title"`
	Provider  string                   `json:"provider"`
	Model     string                   `json:"model"`
	BaseURL   string                   `json:"base_url,omitempty"`
	CreatedAt time.Time                `json:"created_at"`
	UpdatedAt time.Time                `json:"updated_at"`
	Seq       int                      `json:"seq"`
	Events    []api.AssistantEvent     `json:"events"`
	History   []histMsg                `json:"history"`
	Loaded    []string                 `json:"loaded,omitempty"`
	Notes     []string                 `json:"notes,omitempty"`
	Proposals []*api.AssistantProposal `json:"proposals,omitempty"`
	// RawArgs are proposals' arguments as the model gave them (with
	// handles, before masking), to call the tool with when applied.
	RawArgs map[string]json.RawMessage `json:"raw_args,omitempty"`
	Usage   api.AssistantUsage         `json:"usage"`
	// Delegate is Claude Code's session, for a delegated conversation.
	Delegate delegateState `json:"delegate,omitzero"`

	handles Handles
	turn    *turn
	running bool
	cancel  context.CancelFunc
	changed chan struct{}
	// modelAt is the place in Model's list of the model that answered
	// (several ids: the next is tried when the service has no such model).
	// Only the running turn uses it.
	modelAt int
}

// New makes an engine. Settings and conversations are read from
// <home>/assistant on first use.
func New(d Deps) *Engine {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Redact == nil {
		d.Redact = func(s string) string { return s }
	}
	if d.Tools == nil {
		d.Tools = mcp.Tools()
	}
	e := &Engine{d: d, tools: map[string]mcp.Tool{}, convs: map[string]*conv{}}
	for _, t := range d.Tools {
		e.tools[t.Name()] = t
		e.order = append(e.order, t.Name())
	}
	return e
}

func (e *Engine) dir() string { return filepath.Join(e.d.Home, "assistant") }

func apiErr(code, reasonCode, suggestion, format string, a ...any) *api.Error {
	return &api.Error{Code: code, ReasonCode: reasonCode, Suggestion: suggestion, Message: fmt.Sprintf(format, a...)}
}

func withArgs(e *api.Error, kv ...string) *api.Error {
	for i := 0; i+1 < len(kv); i += 2 {
		if e.ReasonArgs == nil {
			e.ReasonArgs = map[string]string{}
		}
		e.ReasonArgs[kv[i]] = kv[i+1]
	}
	return e
}

// load reads settings and conversations once. Callers hold e.mu.
func (e *Engine) loadLocked() {
	if e.loaded {
		return
	}
	e.loaded = true
	if b, err := os.ReadFile(filepath.Join(e.dir(), "state.json")); err == nil {
		_ = json.Unmarshal(b, &e.st)
	}
	entries, _ := os.ReadDir(filepath.Join(e.dir(), "conversations"))
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(e.dir(), "conversations", name))
		if err != nil {
			continue
		}
		c := &conv{}
		if json.Unmarshal(b, c) != nil || c.ID+".json" != name {
			continue
		}
		c.changed = make(chan struct{})
		// Linker stopped while a proposal was applied: whether it was is
		// unknown, so it is not offered again.
		for _, p := range c.Proposals {
			if p.Status == api.ProposalApplying {
				p.Status = api.ProposalFailed
				p.Error = &api.Error{Code: api.CodeInternal, Message: "Linker stopped while this was applied; check whether it took effect, then ask again"}
				for i := range c.Events {
					if ev := c.Events[i].Proposal; ev != nil && ev.ID == p.ID {
						cp := *p
						c.Events[i].Proposal = &cp
					}
				}
			}
		}
		if c.RawArgs == nil {
			c.RawArgs = map[string]json.RawMessage{}
		}
		e.convs[c.ID] = c
	}
	e.pruneLocked()
}

// pruneLocked removes conversations past the limits.
func (e *Engine) pruneLocked() {
	var list []*conv
	for _, c := range e.convs {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].UpdatedAt.After(list[j].UpdatedAt) })
	now := e.d.Now()
	for i, c := range list {
		if c.running {
			continue
		}
		if i >= MaxConversations || now.Sub(c.UpdatedAt) > KeepConversations {
			e.removeLocked(c.ID)
		}
	}
}

func (e *Engine) removeLocked(id string) {
	delete(e.convs, id)
	base := filepath.Join(e.dir(), "conversations", id)
	_ = os.Remove(base + ".json")
	_ = os.Remove(base + ".secrets")
	// A delegate's folder and MCP settings (delegate.go).
	run := filepath.Join(e.dir(), "run", id)
	_ = os.RemoveAll(run)
	_ = os.Remove(run + ".mcp.json")
	_ = os.Remove(run + ".prompt.txt")
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (e *Engine) saveSettingsLocked() error {
	b, err := json.MarshalIndent(e.st, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(e.dir(), "state.json"), b)
}

// saveConvLocked writes the conversation and, when it has handles, its
// sealed .secrets file.
func (e *Engine) saveConvLocked(c *conv) {
	// A conversation removed while a turn still ran stays removed.
	if e.convs[c.ID] != c {
		return
	}
	b, err := json.Marshal(c)
	if err != nil {
		log.Printf("linkerd: assistant: conversation %s not saved: %v", c.ID, err)
	} else if err := writeFile(filepath.Join(e.dir(), "conversations", c.ID+".json"), b); err != nil {
		log.Printf("linkerd: assistant: conversation %s not saved: %v", c.ID, err)
	}
	if len(c.handles) > 0 {
		if key, err := e.handleKey(); err == nil {
			if sealed, err := c.handles.seal(key); err == nil {
				_ = writeFile(filepath.Join(e.dir(), "conversations", c.ID+".secrets"), sealed)
			}
		}
	}
}

const handleKeyName = "assistant-handles"

func (e *Engine) handleKey() (string, error) {
	if e.d.Secrets == nil {
		return "", errors.New("no secret store")
	}
	k, ok, err := e.d.Secrets.Get(handleKeyName)
	if err != nil {
		return "", err
	}
	if !ok {
		k = newKey()
		if err := e.d.Secrets.Set(handleKeyName, k); err != nil {
			return "", err
		}
	}
	return k, nil
}

// handlesLocked returns the conversation's handles, reading them from
// its .secrets file the first time.
func (e *Engine) handlesLocked(c *conv) Handles {
	if c.handles != nil {
		return c.handles
	}
	c.handles = Handles{}
	b, err := os.ReadFile(filepath.Join(e.dir(), "conversations", c.ID+".secrets"))
	if err != nil {
		return c.handles
	}
	if key, err := e.handleKey(); err == nil {
		if h, err := openHandles(key, b); err == nil {
			c.handles = h
		}
	}
	return c.handles
}

func (e *Engine) provider() string {
	if e.st.Provider == "" {
		return ProviderAnthropic
	}
	return e.st.Provider
}

func (e *Engine) model() string {
	if e.st.Model != "" {
		return e.st.Model
	}
	switch e.provider() {
	case ProviderAnthropic:
		return DefaultModel
	case ProviderClaudeCode:
		return "default" // Claude Code's own choice
	}
	return ""
}

func (e *Engine) effort() string {
	if e.provider() != ProviderAnthropic {
		return ""
	}
	if e.st.Effort == "" {
		return DefaultEffort
	}
	return e.st.Effort
}

func keyName(provider string) string { return "assistant-" + provider }

func (e *Engine) keySet(provider string) bool {
	if e.d.Secrets == nil {
		return false
	}
	_, ok, err := e.d.Secrets.Get(keyName(provider))
	return err == nil && ok
}

func (e *Engine) monthLocked() {
	m := e.d.Now().UTC().Format("2006-01")
	if e.st.Usage.Month != m {
		e.st.Usage = api.AssistantUsage{Month: m}
	}
}

// Status is GET /v1/assistant.
func (e *Engine) Status() api.Assistant {
	e.mu.Lock()
	e.loadLocked()
	e.monthLocked()
	st := e.st
	prov, model, effort := e.provider(), e.model(), e.effort()
	e.mu.Unlock()
	out := api.Assistant{
		Enabled: !st.Disabled, Provider: prov, Model: model, Effort: effort,
		BudgetUSDMonth: st.Budget, LANWeb: st.LANWeb, Usage: st.Usage, Models: Models(),
		KeySets: map[string]bool{ProviderAnthropic: e.keySet(ProviderAnthropic), ProviderOpenAI: e.keySet(ProviderOpenAI)},
	}
	if prov == ProviderOpenAI {
		out.BaseURL = st.BaseURL
		if out.BaseURL == "" {
			out.BaseURL = DefaultOpenAIBase
		}
	}
	out.KeySet = out.KeySets[prov]
	out.Ready = out.Enabled && model != "" && (out.KeySet || prov == ProviderOpenAI && st.BaseURL != "" && st.BaseURL != DefaultOpenAIBase)
	if e.d.ClaudePath != nil && e.d.CLIPath != nil {
		if p := e.d.ClaudePath(); p != "" && e.d.CLIPath() != "" {
			out.Delegates = append(out.Delegates, api.AssistantDelegate{Kind: ProviderClaudeCode, Path: p})
		}
	}
	if isDelegate(prov) {
		out.Ready = out.Enabled && len(out.Delegates) > 0
	}
	return out
}

// LANWeb says browsers signed in to the LAN web UI may use the assistant.
func (e *Engine) LANWeb() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	return e.st.LANWeb
}

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// Set is PATCH /v1/assistant. It returns whether anything changed.
func (e *Engine) Set(p api.AssistantSettings) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	st := e.st
	if p.Provider != nil {
		if !knownProvider(*p.Provider) {
			return false, apiErr(api.CodeBadRequest, "", "use anthropic, openai or claude-code", "unknown provider %q", *p.Provider)
		}
		if *p.Provider != e.provider() && p.Model == nil {
			st.Model = "" // the other provider's model would not work
		}
		st.Provider = *p.Provider
	}
	if p.Model != nil {
		// Several ids, separated by commas: the first is used, the next
		// when the service says it has no model by the earlier name.
		ms := modelList(*p.Model)
		for _, m := range ms {
			if !modelIDOK(m) {
				shown := []rune(strings.Map(func(r rune) rune {
					if unicode.IsPrint(r) {
						return r
					}
					return '?'
				}, m))
				if len(shown) > 60 {
					shown = append(shown[:60], '…')
				}
				return false, withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantModelBad, "copy the ids from the service's model list; separate several with commas",
					"Linker refused the model id %q: it is too long or has a character model ids don't have", string(shown)), "model", string(shown))
			}
		}
		if len(ms) > MaxModels {
			return false, apiErr(api.CodeBadRequest, "", fmt.Sprintf("give at most %d model ids", MaxModels), "too many models")
		}
		if len(ms) > 1 && st.Provider == ProviderClaudeCode {
			return false, apiErr(api.CodeBadRequest, "", "choose one: default, sonnet, opus or haiku", "Claude Code takes one model")
		}
		st.Model = strings.Join(ms, ", ")
	}
	if p.BaseURL != nil {
		u := strings.TrimSpace(*p.BaseURL)
		if u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return false, apiErr(api.CodeBadRequest, "", "start it with https:// (or http:// for a server on this computer or network)", "not a web address")
		}
		st.BaseURL = strings.TrimRight(u, "/")
	}
	if p.Effort != nil {
		if *p.Effort != "" && !slices.Contains(efforts, *p.Effort) {
			return false, apiErr(api.CodeBadRequest, "", "use low, medium, high, xhigh or max", "unknown effort %q", *p.Effort)
		}
		st.Effort = *p.Effort
	}
	if p.BudgetUSDMonth != nil {
		if *p.BudgetUSDMonth < 0 {
			return false, apiErr(api.CodeBadRequest, "", "use 0 for no budget", "the budget can't be negative")
		}
		st.Budget = *p.BudgetUSDMonth
	}
	if p.Enabled != nil {
		st.Disabled = !*p.Enabled
	}
	if p.LANWeb != nil {
		st.LANWeb = *p.LANWeb
	}
	a, _ := json.Marshal(e.st)
	b, _ := json.Marshal(st)
	changed := string(a) != string(b)
	if p.DryRun || !changed {
		return changed, nil
	}
	// The OpenAI-compatible key goes with its address: a new address must
	// not receive the key given for the old one.
	if st.BaseURL != e.st.BaseURL && e.d.Secrets != nil {
		if err := e.d.Secrets.Delete(keyName(ProviderOpenAI)); err != nil {
			return false, apiErr(api.CodeInternal, "", "try again", "the old key could not be removed")
		}
	}
	e.st = st
	return true, e.saveSettingsLocked()
}

// SetKey saves (or, with dryRun, checks) a key.
func (e *Engine) SetKey(ctx context.Context, k api.AssistantKey) error {
	if k.Provider != ProviderAnthropic && k.Provider != ProviderOpenAI {
		return apiErr(api.CodeBadRequest, "", "use anthropic or openai", "unknown provider %q", k.Provider)
	}
	key := strings.TrimSpace(k.Key)
	if key == "" {
		return apiErr(api.CodeBadRequest, "", "paste the key from the provider's console", "the key is empty")
	}
	if len(key) > 1024 || strings.ContainsAny(key, " \t\n") {
		return apiErr(api.CodeBadRequest, "", "paste the key alone", "that doesn't look like an API key")
	}
	if e.d.Remember != nil {
		e.d.Remember(key)
	}
	if k.DryRun {
		return e.checkKey(ctx, k.Provider, key)
	}
	if e.d.Secrets == nil {
		return apiErr(api.CodeInternal, "", "try again", "no secret store")
	}
	if err := e.d.Secrets.Set(keyName(k.Provider), key); err != nil {
		return apiErr(api.CodeInternal, "", "try again", "the key could not be saved")
	}
	return nil
}

// RemoveKey deletes the saved key; it reports whether there was one.
func (e *Engine) RemoveKey(provider string, dryRun bool) (bool, error) {
	if provider != ProviderAnthropic && provider != ProviderOpenAI {
		return false, apiErr(api.CodeBadRequest, "", "use anthropic or openai", "unknown provider %q", provider)
	}
	had := e.keySet(provider)
	if dryRun || !had {
		return had, nil
	}
	if err := e.d.Secrets.Delete(keyName(provider)); err != nil {
		return false, apiErr(api.CodeInternal, "", "try again", "the key could not be removed")
	}
	return true, nil
}

func (e *Engine) checkKey(ctx context.Context, prov, key string) error {
	e.mu.Lock()
	e.loadLocked()
	model, base := e.model(), e.st.BaseURL
	if prov != e.provider() {
		model = ""
	}
	e.mu.Unlock()
	if model == "" {
		if prov != ProviderAnthropic {
			return apiErr(api.CodeBadRequest, api.ReasonAssistantNotSetup, "choose a model first: linker assistant set --model …", "no model chosen")
		}
		model = DefaultModel
	}
	p := e.newProvider(prov, key, base)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// Each model of the list is checked, at once.
	models := modelList(model)
	if len(models) == 0 {
		models = []string{model}
	}
	errs := make([]error, len(models))
	var wg sync.WaitGroup
	for i, m := range models {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = p.call(ctx, request{Model: m, Effort: "low", MaxTokens: 64, Messages: []histMsg{{Role: "user", Text: "Reply with OK."}}}, nil)
		}()
	}
	wg.Wait()
	var missing []string
	var first *providerError
	for _, err := range errs {
		var pe *providerError
		if errors.As(err, &pe) && pe.missing {
			missing = append(missing, pe.model)
			if first == nil {
				first = pe
			}
		} else if err != nil {
			return e.providerErr(err) // a refused key or no connection: the same for every model
		}
	}
	if first != nil {
		pe := *first
		pe.model = strings.Join(missing, ", ")
		return e.providerErr(&pe)
	}
	return nil
}

// call makes one model call with the chat's model, or, when its setting
// lists several and the service says it has no model by one name, with
// the next. It returns the model that answered.
func (e *Engine) call(ctx context.Context, t *turn, req request, onText func(string)) (reply, string, error) {
	models := modelList(req.Model)
	if len(models) == 0 {
		models = []string{req.Model}
	}
	for {
		req.Model = models[min(t.c.modelAt, len(models)-1)]
		r, err := t.p.call(ctx, req, onText)
		var pe *providerError
		if errors.As(err, &pe) && pe.missing && t.c.modelAt < len(models)-1 {
			t.c.modelAt++
			continue
		}
		return r, req.Model, err
	}
}

func (e *Engine) newProvider(prov, key, base string) provider {
	var hc *http.Client
	b := base
	if prov == ProviderAnthropic {
		b = e.d.AnthropicBase
		if b == "" {
			b = "https://api.anthropic.com"
		}
	} else if b == "" {
		b = DefaultOpenAIBase
	}
	if e.d.HTTP != nil {
		hc = e.d.HTTP(b)
	}
	// The base URL is always given, so ANTHROPIC_BASE_URL in Linker's
	// environment (set for some other tool) never redirects the key.
	return newProvider(providerConfig{Kind: prov, Key: key, BaseURL: b, HTTP: hc})
}

// providerErr turns a provider's error into an API error, masked.
func (e *Engine) providerErr(err error) error {
	if err == nil {
		return nil
	}
	var pe *providerError
	if errors.As(err, &pe) {
		switch pe.code {
		case api.ReasonAssistantKeyInvalid:
			return withArgs(apiErr(api.CodeBadRequest, pe.code, "check the key in the assistant's settings", "the model service refused the key (HTTP %d)", pe.status), "status", fmt.Sprint(pe.status))
		case api.ReasonAssistantNetwork:
			return &api.Error{Code: api.CodeUnavailable, ReasonCode: pe.code, Retryable: true, Suggestion: "check your connection, or the route for the model service in Linker", Message: e.d.Redact(pe.message)}
		}
		if pe.missing {
			detail := e.d.Redact(pe.detail)
			return withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantModelMissing, "check the service's model list and copy the id exactly",
				"the model service says it has no model named %s (HTTP %d: %s)", pe.model, pe.status, detail), "model", pe.model, "status", fmt.Sprint(pe.status), "detail", detail)
		}
		return withArgs(&api.Error{Code: api.CodeUnavailable, ReasonCode: api.ReasonAssistantProvider, Retryable: pe.status == 429 || pe.status >= 500,
			Suggestion: "try again later, or check the model name", Message: e.d.Redact(pe.message)}, "status", fmt.Sprint(pe.status))
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return &api.Error{Code: api.CodeUnavailable, ReasonCode: api.ReasonAssistantNetwork, Retryable: true, Message: "the model service took too long"}
	}
	return &api.Error{Code: api.CodeInternal, ReasonCode: api.ReasonAssistantProvider, Message: e.d.Redact(err.Error())}
}

// List is GET /v1/assistant/conversations, newest first.
func (e *Engine) List() []api.AssistantConversationInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	out := []api.AssistantConversationInfo{}
	for _, c := range e.convs {
		out = append(out, e.infoLocked(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (e *Engine) infoLocked(c *conv) api.AssistantConversationInfo {
	e.expireLocked(c)
	n := 0
	for _, p := range c.Proposals {
		if p.Status == api.ProposalPending {
			n++
		}
	}
	return api.AssistantConversationInfo{ID: c.ID, Title: c.Title, Provider: c.Provider, Model: c.Model, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Running: c.running, Pending: n}
}

func notFound(id string) *api.Error {
	return apiErr(api.CodeNotFound, "", "list them with linker assistant conversation list", "no conversation %q", id)
}

// Get is GET /v1/assistant/conversations/{id}: events changed after
// after; with wait, it waits up to that long for a change while a turn runs.
func (e *Engine) Get(ctx context.Context, id string, after int, wait time.Duration) (api.AssistantConversation, error) {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		e.mu.Lock()
		e.loadLocked()
		c := e.convs[id]
		if c == nil {
			e.mu.Unlock()
			return api.AssistantConversation{}, notFound(id)
		}
		if wait <= 0 || c.Seq > after || !c.running {
			out := api.AssistantConversation{AssistantConversationInfo: e.infoLocked(c), Seq: c.Seq, Events: []api.AssistantEvent{}}
			for _, ev := range c.Events {
				if ev.Seq > after {
					out.Events = append(out.Events, ev)
				}
			}
			e.mu.Unlock()
			return out, nil
		}
		ch := c.changed
		e.mu.Unlock()
		select {
		case <-ch:
		case <-deadline.C:
			wait = 0
		case <-ctx.Done():
			return api.AssistantConversation{}, ctx.Err()
		}
	}
}

// Remove deletes a conversation ("all": every one that isn't running).
func (e *Engine) Remove(id string) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	if id == "all" {
		n := 0
		for cid, c := range e.convs {
			if !c.running {
				e.removeLocked(cid)
				n++
			}
		}
		return n, nil
	}
	c := e.convs[id]
	if c == nil {
		return 0, notFound(id)
	}
	if c.running && c.cancel != nil {
		c.cancel()
	}
	e.removeLocked(id)
	return 1, nil
}

// Cancel stops a running turn.
func (e *Engine) Cancel(id string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	c := e.convs[id]
	if c == nil {
		return false, notFound(id)
	}
	if !c.running || c.cancel == nil {
		return false, nil
	}
	c.cancel()
	return true, nil
}

// bumpLocked marks a change to c: the next Seq, and wakes waiters.
func (c *conv) bumpLocked(now time.Time) int {
	c.Seq++
	c.UpdatedAt = now
	close(c.changed)
	c.changed = make(chan struct{})
	return c.Seq
}

// addEventLocked appends an event and returns its index.
func (e *Engine) addEventLocked(c *conv, ev api.AssistantEvent) int {
	ev.Time = e.d.Now().UTC()
	ev.ID = len(c.Events) + 1
	ev.Seq = c.bumpLocked(e.d.Now())
	c.Events = append(c.Events, ev)
	return len(c.Events) - 1
}

// updateEventLocked changes event i and marks it changed.
// Events handed out (Get) share nothing with the stored one: what an
// event points to is copied before it changes.
func (e *Engine) updateEventLocked(c *conv, i int, f func(*api.AssistantEvent)) {
	ev := c.Events[i]
	if ev.Tool != nil {
		t := *ev.Tool
		ev.Tool = &t
	}
	if ev.Proposal != nil {
		p := *ev.Proposal
		ev.Proposal = &p
	}
	f(&ev)
	ev.Seq = c.bumpLocked(e.d.Now())
	c.Events[i] = ev
}

func newID(prefix string) string { return prefix + newKey()[:12] }

// Send is POST /v1/assistant/conversations: it starts a turn and
// returns at once.
func (e *Engine) Send(m api.AssistantMessage) (api.AssistantTurn, error) {
	text := strings.TrimSpace(m.Text)
	if text == "" {
		return api.AssistantTurn{}, apiErr(api.CodeBadRequest, "", "write a question or what you want changed", "the message is empty")
	}
	if len(text) > MaxMessageBytes {
		return api.AssistantTurn{}, apiErr(api.CodeBadRequest, "", "shorten it", "the message is longer than %d KB", MaxMessageBytes>>10)
	}
	st := e.Status()
	if !st.Enabled {
		return api.AssistantTurn{}, apiErr(api.CodeBadRequest, api.ReasonAssistantDisabled, "turn it on: linker assistant set --enabled", "the assistant is off")
	}
	if !st.Ready {
		return api.AssistantTurn{}, apiErr(api.CodeBadRequest, api.ReasonAssistantNotSetup, "linker assistant key set --provider "+st.Provider+" --key -", "the assistant has no key or model yet")
	}
	var key string
	if st.KeySet && !isDelegate(st.Provider) {
		k, ok, err := e.d.Secrets.Get(keyName(st.Provider))
		if err != nil || !ok {
			return api.AssistantTurn{}, apiErr(api.CodeInternal, api.ReasonAssistantNotSetup, "save the key again", "the key can't be read")
		}
		key = k
		if e.d.Remember != nil {
			e.d.Remember(key)
		}
	}
	if st.BudgetUSDMonth > 0 && st.Usage.CostEstimate >= st.BudgetUSDMonth {
		return api.AssistantTurn{}, withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantBudget, "raise the budget in the assistant's settings, or wait for next month", "this month's budget of $%.2f is used up", st.BudgetUSDMonth), "budget", fmt.Sprintf("%.2f", st.BudgetUSDMonth))
	}

	var remember []string
	defer func() { // after e.mu is released: Remember takes the daemon's lock
		for _, v := range remember {
			if e.d.Remember != nil {
				e.d.Remember(v)
			}
		}
	}()
	e.mu.Lock()
	defer e.mu.Unlock()
	var c *conv
	if m.Conversation != "" {
		c = e.convs[m.Conversation]
		if c == nil {
			return api.AssistantTurn{}, notFound(m.Conversation)
		}
		if c.Provider != st.Provider || c.Model != st.Model || c.Provider == ProviderOpenAI && c.BaseURL != st.BaseURL {
			return api.AssistantTurn{}, apiErr(api.CodeConflict, api.ReasonAssistantModelChanged, "start a new chat", "this chat used %s; the assistant now uses %s", c.Model, st.Model)
		}
	} else {
		now := e.d.Now()
		c = &conv{ID: newID("c-"), Provider: st.Provider, Model: st.Model, BaseURL: st.BaseURL, CreatedAt: now, UpdatedAt: now,
			changed: make(chan struct{}), handles: Handles{}, RawArgs: map[string]json.RawMessage{}}
		e.convs[c.ID] = c
	}
	if len(c.Events) >= MaxEvents || len(c.History) >= MaxHistory {
		return api.AssistantTurn{}, apiErr(api.CodeBadRequest, api.ReasonAssistantLimit, "start a new chat", "this chat is too long; start a new one")
	}
	if c.running {
		return api.AssistantTurn{}, apiErr(api.CodeConflict, api.ReasonAssistantBusy, "wait for the answer, or stop it", "the assistant is still answering in this chat")
	}
	if e.running >= MaxRunning {
		return api.AssistantTurn{}, apiErr(api.CodeConflict, api.ReasonAssistantBusy, "wait for another chat's answer", "the assistant is answering in other chats")
	}
	h := e.handlesLocked(c)
	masked, n := h.Mask(text)
	for _, v := range h {
		for _, x := range append([]string{v}, secretParts(v)...) {
			if len(x) >= MinRemembered {
				remember = append(remember, x)
			}
		}
	}
	if c.Title == "" {
		c.Title = title(masked)
	}
	e.expireLocked(c)
	lang := m.Lang
	if lang == "" {
		lang = "en"
	}
	modelText := "[lang: " + lang + "] "
	if len(c.Notes) > 0 {
		modelText += strings.Join(c.Notes, "\n") + "\n\n"
		c.Notes = nil
	}
	modelText += masked
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventUser, Text: masked})
	c.History = append(c.History, histMsg{Role: "user", Text: modelText})
	c.running = true
	c.turn = &turn{c: c}
	e.running++
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	seq := c.Seq
	e.saveConvLocked(c)
	e.pruneLocked()
	go e.runTurn(ctx, c, key)
	return api.AssistantTurn{Conversation: c.ID, Seq: seq - 1, Handles: n}, nil
}

func title(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

// expireLocked marks pending proposals older than ProposalLifetime expired.
func (e *Engine) expireLocked(c *conv) {
	now := e.d.Now()
	for i, ev := range c.Events {
		if ev.Proposal != nil && ev.Proposal.Status == api.ProposalPending && now.Sub(ev.Proposal.CreatedAt) > ProposalLifetime {
			e.updateEventLocked(c, i, func(ev *api.AssistantEvent) { ev.Proposal.Status = api.ProposalExpired })
		}
	}
	for _, p := range c.Proposals {
		if p.Status == api.ProposalPending && now.Sub(p.CreatedAt) > ProposalLifetime {
			p.Status = api.ProposalExpired
		}
	}
}

// turn is one turn's running state.
type turn struct {
	c        *conv
	p        provider
	toolUses int
	// readData: the turn ran a tool, so later proposals may follow
	// text others wrote.
	readData bool
}

func (e *Engine) runTurn(ctx context.Context, c *conv, key string) {
	e.mu.Lock()
	t := c.turn
	if !isDelegate(c.Provider) {
		t.p = e.newProvider(c.Provider, key, c.BaseURL)
	}
	e.mu.Unlock()
	var stop string
	if isDelegate(c.Provider) {
		stop = e.runDelegate(ctx, c)
	} else {
		stop = e.loop(ctx, t)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	c.turn = nil
	if ctx.Err() != nil && stop != "error" {
		stop = "cancelled"
	}
	c.cancel = nil
	c.running = false
	e.running--
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventDone, Stop: stop})
	if _, ok := e.convs[c.ID]; ok {
		e.saveConvLocked(c)
	}
	_ = e.saveSettingsLocked()
}

func (e *Engine) errorEvent(c *conv, err error) {
	ae := &api.Error{}
	if !errors.As(err, &ae) {
		ae = &api.Error{Code: api.CodeInternal, Message: e.d.Redact(err.Error())}
	}
	e.mu.Lock()
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventError, Code: ae.ReasonCode, Args: ae.ReasonArgs, Message: ae.Message})
	e.mu.Unlock()
}

// loop runs model calls and tools until the model stops; it returns why.
func (e *Engine) loop(ctx context.Context, t *turn) string {
	c := t.c
	for calls := 0; ; calls++ {
		if calls >= MaxModelCalls {
			e.errorEvent(c, withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantLimit, "ask again, more narrowly", "the assistant stopped after %d steps", MaxModelCalls), "limit", fmt.Sprint(MaxModelCalls)))
			return "limit"
		}
		e.mu.Lock()
		e.monthLocked()
		if e.st.Budget > 0 && e.st.Usage.CostEstimate >= e.st.Budget {
			budget := e.st.Budget
			e.mu.Unlock()
			e.errorEvent(c, withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantBudget, "raise the budget in the assistant's settings, or wait for next month", "this month's budget of $%.2f is used up", budget), "budget", fmt.Sprintf("%.2f", budget)))
			return "limit"
		}
		req := request{Model: c.Model, Effort: e.effort(), System: systemPrompt(), Tools: e.toolDefsLocked(c), Messages: slices.Clone(c.History), MaxTokens: MaxTokens}
		textEv := -1
		e.mu.Unlock()
		onText := func(s string) {
			e.mu.Lock()
			defer e.mu.Unlock()
			if textEv < 0 {
				textEv = e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventText, Text: s})
				return
			}
			e.updateEventLocked(c, textEv, func(ev *api.AssistantEvent) { ev.Text = s })
		}
		r, model, err := e.call(ctx, t, req, onText)
		if err != nil {
			if ctx.Err() != nil {
				return "cancelled"
			}
			e.errorEvent(c, e.providerErr(err))
			return "error"
		}
		e.mu.Lock()
		if r.Text != "" {
			if textEv < 0 {
				e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventText, Text: r.Text})
			} else if c.Events[textEv].Text != r.Text {
				e.updateEventLocked(c, textEv, func(ev *api.AssistantEvent) { ev.Text = r.Text })
			}
		}
		e.monthLocked()
		u := r.Usage
		u.CostEstimate = cost(c.Provider, model, u)
		addUsage(&e.st.Usage, u)
		addUsage(&c.Usage, u)
		cu := c.Usage
		cu.Month = ""
		e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventUsage, Usage: &cu})
		c.History = append(c.History, histMsg{Role: "assistant", Text: r.Text, Calls: r.Calls, Raw: r.Raw, Provider: c.Provider, Reasoning: r.Reasoning, From: r.From})
		e.saveConvLocked(c)
		e.mu.Unlock()

		switch {
		case r.Stop == "refusal":
			e.errorEvent(c, apiErr(api.CodeBadRequest, api.ReasonAssistantRefused, "ask differently", "the model declined to answer"))
			e.answerCalls(c, r.Calls, "not run: the answer was declined")
			return "error"
		case r.Stop == "max_tokens":
			e.errorEvent(c, apiErr(api.CodeBadRequest, api.ReasonAssistantLimit, "ask again, more narrowly", "the answer was cut off at its length limit"))
			e.answerCalls(c, r.Calls, "not run: the answer was cut off")
			return "limit"
		case len(r.Calls) == 0:
			return "end"
		}
		var results []toolResult
		for _, call := range r.Calls {
			if ctx.Err() != nil {
				results = append(results, toolResult{ID: call.ID, Content: "not run: the person stopped the turn", IsError: true})
				continue
			}
			t.toolUses++
			if t.toolUses > MaxToolCalls {
				results = append(results, toolResult{ID: call.ID, Content: "not run: too many tool calls in one turn", IsError: true})
				continue
			}
			results = append(results, e.runTool(ctx, t, call))
		}
		e.mu.Lock()
		c.History = append(c.History, histMsg{Role: "user", Results: results})
		e.saveConvLocked(c)
		e.mu.Unlock()
		if ctx.Err() != nil {
			return "cancelled"
		}
		if t.toolUses > MaxToolCalls {
			e.errorEvent(c, withArgs(apiErr(api.CodeBadRequest, api.ReasonAssistantLimit, "ask again, more narrowly", "the assistant stopped after %d tool calls", MaxToolCalls), "limit", fmt.Sprint(MaxToolCalls)))
			return "limit"
		}
	}
}

// answerCalls answers tool calls that will not run, so the history stays
// valid for the next turn.
func (e *Engine) answerCalls(c *conv, calls []toolCall, why string) {
	if len(calls) == 0 {
		return
	}
	var rs []toolResult
	for _, call := range calls {
		rs = append(rs, toolResult{ID: call.ID, Content: why, IsError: true})
	}
	e.mu.Lock()
	c.History = append(c.History, histMsg{Role: "user", Results: rs})
	e.mu.Unlock()
}

func addUsage(a *api.AssistantUsage, b api.AssistantUsage) {
	a.Input += b.Input
	a.Output += b.Output
	a.CacheRead += b.CacheRead
	a.CacheWrite += b.CacheWrite
	a.CostEstimate += b.CostEstimate
}

// toolDefsLocked lists the tools offered: find_tools, the core set and
// the tools find_tools loaded, in a stable order (the list is cached).
func (e *Engine) toolDefsLocked(c *conv) []toolDef {
	defs := []toolDef{{Name: findToolsName, Description: "Find more Linker tools by what they do (for example \"dns\", \"listener\", \"backup\", \"network policy\"). The tools found can be called from then on.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string", "description": "what you want to do"}}, "required": []string{"query"}}}}
	seen := map[string]bool{}
	add := func(name string) {
		t, ok := e.tools[name]
		if !ok || seen[name] || Class(t) == ClassNever {
			return
		}
		seen[name] = true
		defs = append(defs, toolDef{Name: name, Description: t.Description(), Schema: toolSchema(t)})
	}
	for _, name := range e.order {
		if slices.Contains(core, name) {
			add(name)
		}
	}
	for _, name := range c.Loaded {
		add(name)
	}
	return defs
}

// findTools answers find_tools: the best matches by words in their names
// and descriptions, which are loaded for the rest of the conversation.
func (e *Engine) findTools(c *conv, query string) string {
	words := strings.Fields(strings.ToLower(strings.NewReplacer("_", " ", "-", " ").Replace(query)))
	type hit struct {
		name  string
		score int
	}
	var hits []hit
	for _, name := range e.order {
		t := e.tools[name]
		if Class(t) == ClassNever {
			continue
		}
		hay := strings.ToLower(strings.ReplaceAll(name, "_", " ") + " " + t.Description())
		n := 0
		for _, w := range words {
			if strings.Contains(strings.ReplaceAll(name, "_", " "), w) {
				n += 3
			}
			if strings.Contains(hay, w) {
				n++
			}
		}
		if n > 0 {
			hits = append(hits, hit{name, n})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) > 8 {
		hits = hits[:8]
	}
	type found struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	out := []found{}
	e.mu.Lock()
	for _, h := range hits {
		if !slices.Contains(core, h.name) && !slices.Contains(c.Loaded, h.name) {
			c.Loaded = append(c.Loaded, h.name)
		}
		out = append(out, found{h.name, e.tools[h.name].Description()})
	}
	e.mu.Unlock()
	b, _ := json.Marshal(map[string]any{"tools": out, "note": "these tools can be called from now on"})
	return string(b)
}

// caller runs API requests as client.
func (e *Engine) caller(client string) mcp.Caller {
	return func(ctx context.Context, method, path string, in, out any) error {
		return e.d.Call(ctx, client, method, path, in, out)
	}
}

// resultText is a tool result as the model sees it: JSON, masked like a
// diagnostics report and, with rep, with the conversation's handle values
// turned back into handles (a result that echoes a value it was given);
// cut to MaxResultBytes.
func (e *Engine) resultText(rep *strings.Replacer, v any, err error) (string, bool) {
	mask := func(s string) string {
		return maskJSON(s, func(x string) string {
			x = e.d.Redact(x)
			if rep != nil {
				x = rep.Replace(x)
			}
			return x
		})
	}
	if err != nil {
		body := map[string]any{"error": "internal", "message": err.Error()}
		var ae *api.Error
		if errors.As(err, &ae) {
			body = map[string]any{"error": ae.Code, "message": ae.Message, "suggestion": ae.Suggestion}
			if ae.ReasonCode != "" {
				body["reason_code"] = ae.ReasonCode
			}
			if len(ae.Details) > 0 {
				body["details"] = ae.Details
			}
		}
		b, _ := json.Marshal(body)
		return clip(mask(string(b))), true
	}
	b, merr := json.Marshal(v)
	if merr != nil {
		return `{"error":"internal","message":"the result could not be encoded"}`, true
	}
	return clip(mask(string(b))), false
}

// maskJSON applies f to the strings of a JSON document (values and keys),
// so masking never touches numbers, true, false or null and the result
// stays valid JSON. Text that is not JSON is masked as a whole.
func maskJSON(s string, f func(string) string) string {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || dec.More() {
		return f(s)
	}
	var walk func(any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return f(x)
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
			return x
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, val := range x {
				out[f(k)] = walk(val)
			}
			return out
		}
		return v
	}
	b, err := json.Marshal(walk(v))
	if err != nil {
		q, _ := json.Marshal(f(s))
		return string(q)
	}
	return string(b)
}

func clip(s string) string {
	if len(s) <= MaxResultBytes {
		return s
	}
	cut := s[:MaxResultBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	b, _ := json.Marshal(map[string]any{"truncated": true, "hint": "the result was cut: narrow the call (limit, q, a name)", "partial": cut})
	return string(b)
}

// maskedArgs is a call's arguments as shown to the person and stored:
// with handles, masked.
func (e *Engine) maskedArgs(raw json.RawMessage) json.RawMessage {
	s := maskJSON(string(raw), e.d.Redact)
	if !json.Valid([]byte(s)) {
		return json.RawMessage("{}")
	}
	return json.RawMessage(s)
}

// forced are arguments the assistant always sends, whatever the model
// asked: the masked form of answers that can be unmasked.
var forced = map[string]map[string]any{
	"audit_network": {"redact": true},
}

// runTool runs one tool call: read tools and actions now, changes as
// proposals. Handles stay handles here: their values are put in only when
// the person applies a proposal (Apply), so no tool the model runs by
// itself ever gets a secret the person pasted.
func (e *Engine) runTool(ctx context.Context, t *turn, call toolCall) toolResult {
	c := t.c
	res := func(s string, isErr bool) toolResult { return toolResult{ID: call.ID, Content: s, IsError: isErr} }
	if call.Name == findToolsName {
		var a struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(call.Input, &a)
		return res(e.findTools(c, a.Query), false)
	}
	tool, ok := e.tools[call.Name]
	if !ok || Class(tool) == ClassNever {
		return res(fmt.Sprintf(`{"error":"not_found","message":"no tool %q; use find_tools"}`, call.Name), true)
	}
	var args map[string]any
	if err := json.Unmarshal(call.Input, &args); err != nil || args == nil {
		if len(strings.TrimSpace(string(call.Input))) == 0 || string(call.Input) == "null" {
			args = map[string]any{}
		} else {
			return res(`{"error":"bad_request","message":"the arguments are not a JSON object"}`, true)
		}
	}
	stripArgs(args)
	delete(args, "dry_run")
	for k, v := range forced[call.Name] {
		args[k] = v
	}
	shown, _ := json.Marshal(args)
	e.mu.Lock()
	rep := e.handlesLocked(c).replacer()
	e.mu.Unlock()
	class := Class(tool)
	if class == ClassRead || class == ClassAction {
		e.mu.Lock()
		i := e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventTool, Tool: &api.AssistantToolStep{ID: call.ID, Name: call.Name, Args: e.maskedArgs(shown), Status: "running"}})
		e.mu.Unlock()
		out, err := tool.Call(ctx, e.caller(ClientPrefix+c.ID), args)
		text, isErr := e.resultText(rep, out, err)
		e.mu.Lock()
		t.readData = true
		e.updateEventLocked(c, i, func(ev *api.AssistantEvent) {
			ev.Tool.Status = "done"
			if isErr {
				ev.Tool.Status = "error"
				ev.Tool.Error = errText(err, e.d.Redact)
				if rep != nil {
					ev.Tool.Error = rep.Replace(ev.Tool.Error)
				}
			}
		})
		e.mu.Unlock()
		return res(text, isErr)
	}
	return e.propose(ctx, t, call, tool, class, args, shown, rep)
}

func errText(err error, redact func(string) string) string {
	if err == nil {
		return ""
	}
	return redact(err.Error())
}

// changeInfo is what a proposal's card takes from a dry-run result.
type changeInfo struct {
	Summary     string            `json:"summary"`
	SummaryCode string            `json:"summary_code"`
	SummaryArgs map[string]string `json:"summary_args"`
	Revision    string            `json:"revision"`
	BackupID    string            `json:"backup_id"`
}

// propose checks a change with a dry run and files a proposal. A change
// that uses a handle gets no dry run (the dry run would need the secret
// before the person said yes): its card shows the arguments, with the
// handle, and the value is put in only when it is applied.
func (e *Engine) propose(ctx context.Context, t *turn, call toolCall, tool mcp.Tool, class string, args map[string]any, shown []byte, rep *strings.Replacer) toolResult {
	c := t.c
	if HasHandle(args) {
		check := cloneArgs(args)
		e.mu.Lock()
		err := e.handlesLocked(c).Fill(check)
		e.mu.Unlock()
		if err != nil {
			return toolResult{ID: call.ID, Content: fmt.Sprintf(`{"error":"bad_request","message":%q}`, err.Error()), IsError: true}
		}
	}
	p := &api.AssistantProposal{ID: newID("p-"), Conversation: c.ID, Tool: call.Name, Args: e.maskedArgs(shown), Class: class, Status: api.ProposalPending, CreatedAt: e.d.Now().UTC(), DryRun: tool.DryRun() && !HasHandle(args)}
	e.mu.Lock()
	if class == ClassDestructive && t.readData {
		p.Untrusted = true
	}
	e.mu.Unlock()
	if p.DryRun {
		dry := cloneArgs(args)
		dry["dry_run"] = true
		out, err := tool.Call(ctx, e.caller(ClientPrefix+c.ID), dry)
		base := e.profileWarnings()
		if err != nil {
			text, _ := e.resultText(rep, nil, err)
			return toolResult{ID: call.ID, Content: text, IsError: true}
		}
		preview, _ := e.resultText(rep, out, nil)
		p.Preview = json.RawMessage(e.newWarningsOnly(preview, base))
		var ci changeInfo
		if json.Unmarshal([]byte(preview), &ci) == nil {
			p.Title, p.TitleCode, p.TitleArgs, p.Revision = ci.Summary, ci.SummaryCode, ci.SummaryArgs, ci.Revision
		}
	}
	if p.Title == "" {
		p.Title = strings.ReplaceAll(call.Name, "_", " ")
	}
	e.mu.Lock()
	if e.convs[c.ID] != c {
		e.mu.Unlock()
		return toolResult{ID: call.ID, Content: `{"error":"not_found","message":"the conversation was deleted"}`, IsError: true}
	}
	// A call that comes in after the answer ended (a delegate's late
	// call) files nothing: the person is no longer asked about this turn.
	if c.turn != t {
		e.mu.Unlock()
		return toolResult{ID: call.ID, Content: `{"error":"conflict","message":"the answer already ended; nothing was proposed"}`, IsError: true}
	}
	c.Proposals = append(c.Proposals, p)
	c.RawArgs[p.ID] = shown
	cp := *p
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventProposal, Proposal: &cp})
	e.saveConvLocked(c)
	e.mu.Unlock()
	body := map[string]any{"proposal": p.ID, "status": "pending: the person sees a card with this preview and applies it or not"}
	if len(p.Preview) > 0 {
		body["preview"] = p.Preview
	} else {
		body["note"] = "no dry run (the tool has none, or it uses a link kept on this computer): the card shows its arguments"
	}
	b, _ := json.Marshal(body)
	return toolResult{ID: call.ID, Content: clip(string(b))}
}

func cloneArgs(a map[string]any) map[string]any {
	b, _ := json.Marshal(a)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// findProposalLocked returns the proposal and its conversation.
func (e *Engine) findProposalLocked(id string) (*conv, *api.AssistantProposal) {
	for _, c := range e.convs {
		for _, p := range c.Proposals {
			if p.ID == id {
				return c, p
			}
		}
	}
	return nil, nil
}

// setProposalLocked copies p's state into its event.
func (e *Engine) setProposalLocked(c *conv, p *api.AssistantProposal) {
	for i, ev := range c.Events {
		if ev.Proposal != nil && ev.Proposal.ID == p.ID {
			cp := *p
			e.updateEventLocked(c, i, func(ev *api.AssistantEvent) { ev.Proposal = &cp })
		}
	}
}

// Apply is POST /v1/assistant/proposals/{id}/apply: the person applies a
// proposal. client is the requester's ClientHeader; the assistant itself
// is refused. While it is applied the proposal is "applying", so a second
// click (or the CLI at the same time) is refused instead of applying twice.
func (e *Engine) Apply(ctx context.Context, id, client string, dryRun bool) (api.AssistantApplied, error) {
	if strings.HasPrefix(client, ClientPrefix) {
		return api.AssistantApplied{}, apiErr(api.CodeBadRequest, api.ReasonAssistantSelfApply, "the person applies proposals in Linker", "the assistant can't apply its own proposals")
	}
	e.mu.Lock()
	e.loadLocked()
	c, p := e.findProposalLocked(id)
	if p == nil {
		e.mu.Unlock()
		return api.AssistantApplied{}, apiErr(api.CodeNotFound, api.ReasonAssistantProposalGone, "ask the assistant again", "no proposal %q", id)
	}
	e.expireLocked(c)
	if p.Status != api.ProposalPending {
		st := p.Status
		e.mu.Unlock()
		return api.AssistantApplied{}, withArgs(apiErr(api.CodeConflict, api.ReasonAssistantProposalGone, "ask the assistant again", "the proposal is %s", st), "status", st)
	}
	tool, ok := e.tools[p.Tool]
	if !ok || Class(tool) == ClassNever {
		e.mu.Unlock()
		return api.AssistantApplied{}, apiErr(api.CodeNotFound, api.ReasonAssistantProposalGone, "ask the assistant again", "the tool %q is gone", p.Tool)
	}
	var args map[string]any
	if err := json.Unmarshal(c.RawArgs[p.ID], &args); err != nil || args == nil {
		args = map[string]any{}
	}
	h := e.handlesLocked(c)
	rep := h.replacer()
	if err := h.Fill(args); err != nil {
		e.mu.Unlock()
		return api.AssistantApplied{}, apiErr(api.CodeBadRequest, api.ReasonAssistantProposalGone, "ask the assistant again", "a link the proposal needs is no longer kept")
	}
	p.Status = api.ProposalApplying
	e.setProposalLocked(c, p)
	e.mu.Unlock()
	stripArgs(args)
	for k, v := range forced[p.Tool] {
		args[k] = v
	}
	call := e.caller("app")
	// back puts the proposal back to pending (a check, not an apply).
	back := func() {
		e.mu.Lock()
		if p.Status == api.ProposalApplying {
			p.Status = api.ProposalPending
			e.setProposalLocked(c, p)
		}
		e.mu.Unlock()
	}
	// The profile changed since the dry run: check again and show the new
	// preview instead of applying something the person did not see.
	if p.Revision != "" && e.d.Revision != nil && e.d.Revision() != p.Revision && tool.DryRun() {
		dry := cloneArgs(args)
		dry["dry_run"] = true
		out, err := tool.Call(ctx, call, dry)
		base := e.profileWarnings() // before e.mu: it takes the daemon's lock
		e.mu.Lock()
		defer e.mu.Unlock()
		if err != nil {
			text, _ := e.resultText(rep, nil, err)
			p.Status, p.DoneAt = api.ProposalFailed, e.d.Now().UTC()
			p.Result = json.RawMessage(text)
			p.Error = asAPIError(err, e.d.Redact)
			e.setProposalLocked(c, p)
			e.saveConvLocked(c)
			return api.AssistantApplied{Proposal: *p}, p.Error
		}
		preview, _ := e.resultText(rep, out, nil)
		p.Preview = json.RawMessage(e.newWarningsOnly(preview, base))
		var ci changeInfo
		if json.Unmarshal([]byte(preview), &ci) == nil {
			p.Title, p.TitleCode, p.TitleArgs, p.Revision = ci.Summary, ci.SummaryCode, ci.SummaryArgs, ci.Revision
		}
		p.Status = api.ProposalPending
		e.setProposalLocked(c, p)
		e.saveConvLocked(c)
		return api.AssistantApplied{Proposal: *p}, apiErr(api.CodeConflict, api.ReasonAssistantPreviewStale, "look at the new preview and apply again", "Linker's settings changed since this was checked; the preview is updated")
	}
	if dryRun {
		defer back()
		if !tool.DryRun() {
			return api.AssistantApplied{Proposal: *p}, nil
		}
		dry := cloneArgs(args)
		dry["dry_run"] = true
		out, err := tool.Call(ctx, call, dry)
		text, _ := e.resultText(rep, out, err)
		if err != nil {
			return api.AssistantApplied{Proposal: *p}, asAPIError(err, e.d.Redact)
		}
		return api.AssistantApplied{Proposal: *p, Result: json.RawMessage(text)}, nil
	}
	// A change to the profile gets a recovery point first, so Undo works
	// for every applied proposal (most single edits save none themselves).
	checkpoint := ""
	var pv struct {
		Changes []json.RawMessage `json:"changes"`
	}
	if json.Unmarshal(p.Preview, &pv) == nil && len(pv.Changes) > 0 || !p.DryRun {
		var info struct {
			ID string `json:"id"`
		}
		if err := e.d.Call(ctx, "app", http.MethodPost, "/v1/profile/checkpoint", api.Checkpoint{Reason: "before the assistant's change: " + p.Title, ChangeCode: p.TitleCode, ChangeArgs: p.TitleArgs}, &info); err == nil {
			checkpoint = info.ID
		}
	}
	out, err := tool.Call(ctx, call, args)
	e.mu.Lock()
	defer e.mu.Unlock()
	p.DoneAt = e.d.Now().UTC()
	if err != nil {
		text, _ := e.resultText(rep, nil, err)
		p.Status = api.ProposalFailed
		p.Result = json.RawMessage(text)
		p.Error = asAPIError(err, e.d.Redact)
		if rep != nil {
			p.Error.Message = rep.Replace(p.Error.Message)
		}
		c.Notes = append(c.Notes, fmt.Sprintf("[Linker: applying proposal %s (%s) failed: %s]", p.ID, p.Tool, p.Error.Message))
		e.setProposalLocked(c, p)
		e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventNote, Code: "assistant.failed", Args: map[string]string{"proposal": p.ID}, Message: p.Error.Message})
		e.saveConvLocked(c)
		return api.AssistantApplied{Proposal: *p}, p.Error
	}
	text, _ := e.resultText(rep, out, nil)
	p.Status = api.ProposalApplied
	p.Result = json.RawMessage(text)
	var ci changeInfo
	if json.Unmarshal([]byte(text), &ci) == nil {
		p.BackupID = ci.BackupID
	}
	if p.BackupID == "" {
		p.BackupID = checkpoint
	}
	summary := p.Title
	if ci.Summary != "" {
		summary = ci.Summary
	}
	c.Notes = append(c.Notes, fmt.Sprintf("[Linker: the person applied proposal %s (%s): %s]", p.ID, p.Tool, summary))
	e.setProposalLocked(c, p)
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventNote, Code: "assistant.applied", Args: map[string]string{"proposal": p.ID}, Message: summary})
	e.saveConvLocked(c)
	if e.d.Event != nil {
		e.d.Event("assistant.applied", map[string]string{"tool": p.Tool, "conversation": c.ID}, "assistant: applied "+p.Tool+": "+summary)
	}
	return api.AssistantApplied{Proposal: *p, Result: p.Result}, nil
}

// Reject is POST /v1/assistant/proposals/{id}/reject.
func (e *Engine) Reject(id string) (api.AssistantProposal, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.loadLocked()
	c, p := e.findProposalLocked(id)
	if p == nil {
		return api.AssistantProposal{}, apiErr(api.CodeNotFound, api.ReasonAssistantProposalGone, "ask the assistant again", "no proposal %q", id)
	}
	if p.Status != api.ProposalPending {
		return *p, nil
	}
	p.Status, p.DoneAt = api.ProposalRejected, e.d.Now().UTC()
	c.Notes = append(c.Notes, fmt.Sprintf("[Linker: the person declined proposal %s (%s)]", p.ID, p.Tool))
	e.setProposalLocked(c, p)
	e.addEventLocked(c, api.AssistantEvent{Type: api.AssistantEventNote, Code: "assistant.rejected", Args: map[string]string{"proposal": p.ID}})
	e.saveConvLocked(c)
	return *p, nil
}

func asAPIError(err error, redact func(string) string) *api.Error {
	var ae *api.Error
	if errors.As(err, &ae) {
		cp := *ae
		cp.Message = redact(cp.Message)
		return &cp
	}
	return &api.Error{Code: api.CodeInternal, Message: redact(err.Error())}
}

// newWarningsOnly keeps, in a dry run's answer, only the warnings the
// change brings: those the profile has already (a group type that is a
// Linker extension, say) are not the card's to show.
func (e *Engine) newWarningsOnly(preview string, base []string) string {
	if len(base) == 0 {
		return preview
	}
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(preview), &m) != nil {
		return preview
	}
	var ws []string
	if raw, ok := m["warnings"]; !ok || json.Unmarshal(raw, &ws) != nil || len(ws) == 0 {
		return preview
	}
	have := map[string]bool{}
	for _, w := range base {
		have[w] = true
		if e.d.Redact != nil {
			have[e.d.Redact(w)] = true
		}
	}
	var kept []string
	for _, w := range ws {
		if !have[w] {
			kept = append(kept, w)
		}
	}
	if len(kept) == len(ws) {
		return preview
	}
	if len(kept) == 0 {
		delete(m, "warnings")
	} else {
		m["warnings"], _ = json.Marshal(kept)
	}
	out, err := json.Marshal(m)
	if err != nil {
		return preview
	}
	return string(out)
}

// profileWarnings are the profile's warnings now (none without the hook).
func (e *Engine) profileWarnings() []string {
	if e.d.ProfileWarnings == nil {
		return nil
	}
	return e.d.ProfileWarnings()
}

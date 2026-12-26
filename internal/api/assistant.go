package api

import (
	"encoding/json"
	"time"
)

// Assistant is GET /v1/assistant: the built-in AI assistant's settings,
// whether a key is saved (never the key), this month's use and the
// models it knows. See docs/assistant.md.
type Assistant struct {
	Enabled  bool   `json:"enabled"`
	Provider string `json:"provider"` // anthropic, openai or claude-code
	Model    string `json:"model"`
	BaseURL  string `json:"base_url,omitempty"` // openai only
	Effort   string `json:"effort,omitempty"`   // anthropic only: low, medium, high
	// KeySet says whether a key is saved for Provider; KeySets for each.
	KeySet  bool            `json:"key_set"`
	KeySets map[string]bool `json:"key_sets"`
	// Ready: a message can be sent now (enabled, and a key or an
	// openai base URL that needs none).
	Ready bool `json:"ready"`
	// BudgetUSDMonth refuses new turns once this month's estimate reaches it.
	BudgetUSDMonth float64 `json:"budget_usd_month,omitempty"`
	// LANWeb allows browsers signed in to the LAN web UI to use the
	// assistant (off by default).
	LANWeb bool             `json:"lan_web"`
	Usage  AssistantUsage   `json:"usage"`
	Models []AssistantModel `json:"models"`
	// Store is where keys are kept (keychain, dpapi or file).
	Store string `json:"store,omitempty"`
	// Delegates are local agents the assistant can hand a chat to
	// (provider claude-code), found on this computer.
	Delegates []AssistantDelegate `json:"delegates,omitempty"`
}

// AssistantDelegate is a local agent found on this computer.
type AssistantDelegate struct {
	Kind string `json:"kind"` // claude-code
	Path string `json:"path"`
}

// AssistantTool is POST /v1/assistant/conversations/{id}/tool: one tool
// call from a delegate's `linker mcp --propose`.
type AssistantTool struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args,omitempty"`
}

// AssistantToolResult answers it: the text the agent gets.
type AssistantToolResult struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

// AssistantModel is a model the app offers, with its price per million
// tokens (USD) where Linker knows it.
type AssistantModel struct {
	Provider string  `json:"provider"`
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Input    float64 `json:"input_usd_mtok,omitempty"`
	Output   float64 `json:"output_usd_mtok,omitempty"`
	Default  bool    `json:"default,omitempty"`
}

// AssistantUsage counts tokens and the estimated cost (USD; 0 when the
// model's price is unknown). Month is YYYY-MM in GET /v1/assistant.
type AssistantUsage struct {
	Month        string  `json:"month,omitempty"`
	Input        int64   `json:"input"`
	Output       int64   `json:"output"`
	CacheRead    int64   `json:"cache_read,omitempty"`
	CacheWrite   int64   `json:"cache_write,omitempty"`
	CostEstimate float64 `json:"cost_estimate,omitempty"`
}

// AssistantSettings is PATCH /v1/assistant: fields left out keep their value.
type AssistantSettings struct {
	Enabled        *bool    `json:"enabled,omitempty"`
	Provider       *string  `json:"provider,omitempty"`
	Model          *string  `json:"model,omitempty"`
	BaseURL        *string  `json:"base_url,omitempty"`
	Effort         *string  `json:"effort,omitempty"`
	BudgetUSDMonth *float64 `json:"budget_usd_month,omitempty"`
	LANWeb         *bool    `json:"lan_web,omitempty"`
	DryRun         bool     `json:"dry_run,omitempty"`
}

// AssistantKey is POST /v1/assistant/key. With DryRun the key is checked
// with one small model call and not saved.
type AssistantKey struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

// AssistantMessage is POST /v1/assistant/conversations: a message from
// the person, starting a conversation or continuing one.
type AssistantMessage struct {
	Text         string `json:"text"`
	Conversation string `json:"conversation,omitempty"`
	// Lang is the app's language (en, zh, zh-TW); the assistant answers in it.
	Lang string `json:"lang,omitempty"`
}

// AssistantTurn answers AssistantMessage at once: the turn runs in the
// daemon; follow it with GET /v1/assistant/conversations/{id}?after=Seq&wait=25.
type AssistantTurn struct {
	Conversation string `json:"conversation"`
	Seq          int    `json:"seq"`
	// Handles counts links and tokens in the message kept on this computer.
	Handles int `json:"handles,omitempty"`
}

// AssistantConversationInfo is one row of GET /v1/assistant/conversations.
type AssistantConversationInfo struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Running   bool      `json:"running"`
	Pending   int       `json:"pending"` // proposals waiting for the person
}

// AssistantConversation is GET /v1/assistant/conversations/{id}: its
// events changed after ?after=<seq> (all without it). With ?wait=<seconds>
// (at most 30) the answer waits until there is something newer or the
// turn ends.
type AssistantConversation struct {
	AssistantConversationInfo
	Events []AssistantEvent `json:"events"`
	// Seq is the last event's number: pass it as ?after= to get only newer ones.
	Seq int `json:"seq"`
}

// Assistant event types.
const (
	AssistantEventUser     = "user"
	AssistantEventText     = "text"
	AssistantEventTool     = "tool"
	AssistantEventProposal = "proposal"
	AssistantEventUsage    = "usage"
	AssistantEventError    = "error"
	AssistantEventDone     = "done"
	AssistantEventNote     = "note" // the person applied or rejected a proposal
)

// AssistantEvent is one step of a conversation. ID is its place in the
// conversation; Seq is the conversation's change counter when the event
// last changed (a reply growing while the model writes, a proposal
// applied), so ?after=<seq> returns new and changed events: merge them
// by ID.
type AssistantEvent struct {
	ID       int                `json:"id"`
	Seq      int                `json:"seq"`
	Time     time.Time          `json:"time"`
	Type     string             `json:"type"`
	Text     string             `json:"text,omitempty"`
	Tool     *AssistantToolStep `json:"tool,omitempty"`
	Proposal *AssistantProposal `json:"proposal,omitempty"`
	Usage    *AssistantUsage    `json:"usage,omitempty"`
	// Error events: a reason code (assistant.*) with values, and English text.
	Code    string            `json:"code,omitempty"`
	Args    map[string]string `json:"args,omitempty"`
	Message string            `json:"message,omitempty"`
	// Done events: why the turn ended: end, proposal, limit, cancelled, error.
	Stop string `json:"stop,omitempty"`
}

// AssistantToolStep is a tool the assistant ran (read tools only; changes
// are proposals).
type AssistantToolStep struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Args   json.RawMessage `json:"args,omitempty"` // masked
	Status string          `json:"status"`         // running, done, error
	Error  string          `json:"error,omitempty"`
}

// Proposal states.
const (
	ProposalPending  = "pending"
	ProposalApplying = "applying" // being applied now: a second apply is refused
	ProposalApplied  = "applied"
	ProposalRejected = "rejected"
	ProposalExpired  = "expired"
	ProposalFailed   = "failed"
)

// AssistantProposal is a change the assistant asked for: it is applied
// only when the person applies it (POST /v1/assistant/proposals/{id}/apply).
// Preview is the tool's dry-run result (a Change, or a module or override
// preview); Title comes from it, never from the model.
type AssistantProposal struct {
	ID           string            `json:"id"`
	Conversation string            `json:"conversation"`
	Tool         string            `json:"tool"`
	Args         json.RawMessage   `json:"args"`  // masked; links kept on this computer show as ⟨secret:N⟩
	Class        string            `json:"class"` // change or destructive
	Title        string            `json:"title"`
	TitleCode    string            `json:"title_code,omitempty"`
	TitleArgs    map[string]string `json:"title_args,omitempty"`
	Preview      json.RawMessage   `json:"preview,omitempty"`
	// DryRun is false for the few tools that have no dry run: Preview is empty.
	DryRun bool `json:"dry_run"`
	// Untrusted: proposed after the assistant read data others wrote
	// (subscriptions, history, logs); shown on destructive proposals.
	Untrusted bool            `json:"untrusted,omitempty"`
	Revision  string          `json:"revision,omitempty"`
	Status    string          `json:"status"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
	// BackupID is the recovery point the applied change saved: what Undo restores.
	BackupID  string    `json:"backup_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	DoneAt    time.Time `json:"done_at,omitzero"`
}

// AssistantApply is POST /v1/assistant/proposals/{id}/apply.
type AssistantApply struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// AssistantApplied answers it: the tool's own result (a Change or
// another answer) and the proposal with its new status.
type AssistantApplied struct {
	Proposal AssistantProposal `json:"proposal"`
	Result   json.RawMessage   `json:"result,omitempty"`
}

// AssistantRemoved answers DELETE /v1/assistant/conversations/{id}.
type AssistantRemoved struct {
	Removed int `json:"removed"`
}

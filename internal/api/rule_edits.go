package api

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

// UnmarshalJSON preserves explicit positions from old clients, while an
// omitted position appends a new condition before MATCH. Unknown fields are
// ignored like on every other endpoint, but named in Ignored so the reply
// can warn about them (a misspelt "for" would otherwise add a lasting rule
// silently).
func (r *RuleAdd) UnmarshalJSON(data []byte) error {
	type plain RuleAdd
	v := plain{Position: -1}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	v.Ignored = nil
	for k := range fields {
		if !ruleAddFields[k] {
			v.Ignored = append(v.Ignored, k)
		}
	}
	slices.Sort(v.Ignored)
	*r = RuleAdd(v)
	return nil
}

// ruleAddFields are the JSON fields RuleAdd reads.
var ruleAddFields = map[string]bool{"rule": true, "position": true, "dry_run": true, "for": true, "until": true}

// RuleEdit is one draft operation; indexes always refer to profile.rules.
type RuleEdit struct {
	Kind       string         `json:"kind"` // add, update, move, remove or category
	Rule       string         `json:"rule,omitempty"`
	Index      *int           `json:"index,omitempty"`
	Position   *int           `json:"position,omitempty"`
	BeforeRule string         `json:"before_rule,omitempty"` // a stable condition anchor for new rules
	From       *int           `json:"from,omitempty"`
	To         *int           `json:"to,omitempty"`
	Category   string         `json:"category,omitempty"`
	Policy     string         `json:"policy,omitempty"`
	Sample     *route.Request `json:"sample,omitempty"`
}

type RuleShadow struct {
	Kind     string `json:"kind"` // covered or removed
	Rule     string `json:"rule"`
	Index    *int   `json:"index,omitempty"`
	Ordinal  int    `json:"ordinal,omitempty"`
	Layer    string `json:"layer,omitempty"`
	Position *int   `json:"position,omitempty"` // an available explicit insertion point
}

type RuleImpact struct {
	Host    string             `json:"host"`
	Process string             `json:"process,omitempty"`
	Before  *route.Explanation `json:"before"`
	After   *route.Explanation `json:"after"`
	Certain bool               `json:"certain"`
}

type RuleEditPreview struct {
	PreviewID string        `json:"preview_id"`
	ExpiresAt time.Time     `json:"expires_at"`
	Revision  string        `json:"revision"`
	Kind      string        `json:"kind"`
	Rule      *profile.Rule `json:"rule,omitempty"`
	Index     int           `json:"index"`
	Ordinal   int           `json:"ordinal,omitempty"` // one-based position in the effective display list
	Changed   bool          `json:"changed"`
	CanApply  bool          `json:"can_apply"`
	Shadow    *RuleShadow   `json:"shadow,omitempty"`
	Impacts   []RuleImpact  `json:"impacts"`
	Changes   []ChangeItem  `json:"changes"`
	Warnings  []string      `json:"warnings,omitempty"`
}

type RuleEditApply struct {
	PreviewID string `json:"preview_id"`
	DryRun    bool   `json:"dry_run,omitempty"`
}

// Saved and Live describe the result, including a saved configuration whose
// reload failed. Such a result is returned with Error instead of losing Change.
type RuleEditResult struct {
	Change
	Saved    bool        `json:"saved"`
	Live     bool        `json:"live"`
	Mode     string      `json:"mode"`
	Shadow   *RuleShadow `json:"shadow,omitempty"`
	UndoBase string      `json:"undo_base,omitempty"`
	Error    *Error      `json:"apply_error,omitempty"`
}

type RuleCategory struct {
	ID      string   `json:"id"`
	Matches []string `json:"matches"`
}

// EffectiveRule is a configured condition after applying existing layers.
// Index refers to profile.rules only; layered rules are edited at their source.
type EffectiveRule struct {
	profile.Rule
	Index         *int   `json:"index,omitempty"`
	Layer         string `json:"layer,omitempty"`
	DisplayPolicy string `json:"display_policy,omitempty"`
}

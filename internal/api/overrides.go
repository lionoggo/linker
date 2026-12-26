package api

import "github.com/chenhg5/linker/internal/profile"

// OverrideList is GET /v1/overrides: the profile's overrides in order,
// each with whether it applies now and its warnings, and the node fields
// a patch may set. Without secrets=true, the secrets of nodes an override
// adds and transport.headers values are "***".
type OverrideList struct {
	Overrides   []OverrideInfo `json:"overrides"`
	PatchFields []string       `json:"patch_fields"`
}

// OverrideInfo is one override as written, and how it applies.
type OverrideInfo struct {
	profile.Override
	// Active: switched on, and its subscription (for a subscription
	// scope) exists.
	Active   bool                      `json:"active"`
	Warnings []profile.OverrideWarning `json:"warnings,omitempty"`
}

// OverrideSet is POST /v1/overrides/set: add an override, or replace the
// one with the same name (in place). YAML, when given, is the override as
// written in the profile (YAML or JSON), read instead of Override: the
// app's YAML editor sends it, so the server reads and checks it.
type OverrideSet struct {
	Override profile.Override `json:"override"`
	YAML     string           `json:"yaml,omitempty"`
	DryRun   bool             `json:"dry_run,omitempty"`
	// ExpectRevision, when set, refuses the change (conflict) unless the
	// profile is still at this revision: the one its dry run reported,
	// so what is applied is what was previewed.
	ExpectRevision string `json:"expect_revision,omitempty"`
}

// OverrideSetResult is the result of POST /v1/overrides/set: the change
// and its diff, and, when the request gave YAML, the override as read
// (secrets masked), so an editor can show it field by field.
type OverrideSetResult struct {
	OverrideChange
	Override *profile.Override `json:"override,omitempty"`
}

// OverrideName names an override: POST /v1/overrides/remove.
type OverrideName struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
	// ExpectRevision, when set, refuses the change (conflict) unless the
	// profile is still at this revision: the one its dry run reported,
	// so what is applied is what was previewed.
	ExpectRevision string `json:"expect_revision,omitempty"`
}

// OverrideEnable is POST /v1/overrides/enable.
type OverrideEnable struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	DryRun  bool   `json:"dry_run,omitempty"`
	// ExpectRevision, when set, refuses the change (conflict) unless the
	// profile is still at this revision: the one its dry run reported,
	// so what is applied is what was previewed.
	ExpectRevision string `json:"expect_revision,omitempty"`
}

// OverrideMove is POST /v1/overrides/move: put an override at position To
// (0 is first, applied first).
type OverrideMove struct {
	Name   string `json:"name"`
	To     int    `json:"to"`
	DryRun bool   `json:"dry_run,omitempty"`
	// ExpectRevision, when set, refuses the change (conflict) unless the
	// profile is still at this revision: the one its dry run reported,
	// so what is applied is what was previewed.
	ExpectRevision string `json:"expect_revision,omitempty"`
}

// OverrideChange is the result of an override change: the change, and
// what it does to the nodes, groups and rules (also for a dry run).
type OverrideChange struct {
	Change
	Diff OverrideDiff `json:"diff"`
}

// OverrideDiff compares the resolved profile before and after a change.
// Secrets never appear in it: node secrets and transport.headers values
// are "***".
type OverrideDiff struct {
	Nodes  NodeDiff  `json:"nodes"`
	Groups GroupDiff `json:"groups"`
	Rules  RuleDiff  `json:"rules"`
	// Insecure lists nodes whose certificate checks the change turns off
	// (tls.insecure): a security change, shown as such.
	Insecure []string                  `json:"insecure,omitempty"`
	Warnings []profile.OverrideWarning `json:"warnings,omitempty"`
}

// NodeDiff: nodes added, removed and changed (field by field).
type NodeDiff struct {
	Added   []string     `json:"added,omitempty"`
	Removed []string     `json:"removed,omitempty"`
	Changed []NodeChange `json:"changed,omitempty"`
}

// NodeChange is one field of one node.
type NodeChange struct {
	Name  string `json:"name"`
	Field string `json:"field"`
	From  string `json:"from,omitempty"`
	To    string `json:"to,omitempty"`
}

// GroupDiff: groups added and removed, and member changes.
type GroupDiff struct {
	Added   []string       `json:"added,omitempty"`
	Removed []string       `json:"removed,omitempty"`
	Members []GroupMembers `json:"members,omitempty"`
}

// GroupMembers is a group's members added and removed (every member,
// for a group the change adds). When the members it keeps change order
// (a select group starts on its first member), OrderFrom and OrderTo are
// the whole member list before and after.
type GroupMembers struct {
	Group     string   `json:"group"`
	Added     []string `json:"added,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	OrderFrom []string `json:"order_from,omitempty"`
	OrderTo   []string `json:"order_to,omitempty"`
}

// RuleDiff: rules added (with their position in the resulting list),
// removed, and moved: rules kept whose order relative to the others
// changed (the fewest such rules), with their positions before and after.
type RuleDiff struct {
	Added   []RuleAt    `json:"added,omitempty"`
	Removed []string    `json:"removed,omitempty"`
	Moved   []RuleMoved `json:"moved,omitempty"`
}

// RuleMoved is a rule that moved from one index to another.
type RuleMoved struct {
	Line string `json:"line"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// RuleAt is a rule and its index.
type RuleAt struct {
	Line string `json:"line"`
	At   int    `json:"at"`
}

// OverrideImportCVR is POST /v1/overrides/import-cvr: turn a Clash Verge
// Rev override file (a rules, proxies or proxy-groups sequence file, or a
// Merge file) into one override, saved with OverrideSet's rules (an
// override with the same name is replaced). Kind is rules, proxies,
// groups or merge; empty tells it from the file. Name defaults to "cvr".
type OverrideImportCVR struct {
	YAML   string `json:"yaml"`
	Kind   string `json:"kind,omitempty"`
	Name   string `json:"name,omitempty"`
	Scope  string `json:"scope,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// ExpectRevision, when set, refuses the change (conflict) unless the
	// profile is still at this revision: the one its dry run reported,
	// so what is applied is what was previewed.
	ExpectRevision string `json:"expect_revision,omitempty"`
}

// OverrideCVRResult is the result of a CVR import: the change and its
// diff, the override made (secrets masked), the rule sets added for the
// rules it adds, and every part of the file not imported, with the
// reason. Diff.Insecure lists nodes that skip certificate checks
// (skip-cert-verify).
type OverrideCVRResult struct {
	OverrideChange
	Override profile.Override        `json:"override"`
	RuleSets []profile.RuleSet       `json:"rule_sets,omitempty"`
	Skipped  []profile.ImportWarning `json:"skipped,omitempty"`
	// UserAgentSet names the subscriptions a Merge file's global-ua became
	// the User-Agent of (those in its scope without their own).
	UserAgentSet []string `json:"user_agent_set,omitempty"`
}

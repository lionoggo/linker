package assistant

import (
	"slices"

	"github.com/chenhg5/linker/internal/mcp"
)

// Tool classes: what the assistant may do with a tool (docs/design-ai-and-plugins.md §1.4.2).
const (
	ClassRead        = "read"        // runs freely
	ClassAction      = "action"      // runs freely: refreshes or saves, changes no setting
	ClassChange      = "change"      // only as a proposal the person applies
	ClassDestructive = "destructive" // a proposal with a red button
	ClassNever       = "never"       // not offered to the model
)

// never are tools that carry or hand back secrets by design.
var never = []string{
	"export_profile_backup", // can include credentials
	"set_webdav",            // carries the WebDAV password
}

// actions change no setting: they fetch again, save a recovery point or
// stop a check, so asking the person first would only be in the way.
var actions = []string{
	"update_subscriptions",
	"update_rule_lists",
	"save_recovery_point",
	"cancel_unlock",
	"check_routes", // visits a few sites; changes no setting
}

// unmasking are arguments that make an answer include secrets. They are
// removed from every call the assistant makes.
var unmasking = []string{"secrets", "include_secrets"}

// Class says what the assistant may do with t.
func Class(t mcp.Tool) string {
	switch {
	case slices.Contains(never, t.Name()):
		return ClassNever
	case slices.Contains(actions, t.Name()):
		return ClassAction
	case t.ReadOnly():
		return ClassRead
	case t.Destructive():
		return ClassDestructive
	}
	return ClassChange
}

// core are the tools always offered; the rest are found with find_tools.
// Kept to what most questions need, so the prompt stays small.
var core = []string{
	"status", "explain_route", "list_requests", "list_connections", "get_delays", "test_latency",
	"list_groups", "list_nodes", "list_rules", "list_sites", "list_apps", "get_network",
	"add_rule", "route_site", "route_app", "select_node", "set_group", "set_mode", "pick_fastest",
	"list_subscriptions", "preview_subscription", "set_subscription", "update_subscriptions",
	"list_overrides", "preview_override", "set_override", "list_modules",
	"get_logs", "list_profile_backups", "preview_profile_restore", "restore_profile",
}

// stripArgs removes the arguments that unmask answers.
func stripArgs(args map[string]any) {
	for _, k := range unmasking {
		delete(args, k)
	}
}

// toolSchema is a tool's input schema without the unmasking arguments
// (and without dry_run: the assistant never sets it; changes are always
// previewed by Linker itself).
func toolSchema(t mcp.Tool) map[string]any {
	in := t.InputSchema()
	out := map[string]any{}
	for k, v := range in {
		out[k] = v
	}
	props, _ := in["properties"].(map[string]any)
	if props != nil {
		p := map[string]any{}
		for k, v := range props {
			if slices.Contains(unmasking, k) || k == "dry_run" {
				continue
			}
			p[k] = v
		}
		out["properties"] = p
	}
	if req, ok := in["required"].([]string); ok {
		out["required"] = slices.DeleteFunc(slices.Clone(req), func(s string) bool { return s == "dry_run" || slices.Contains(unmasking, s) })
	}
	return out
}

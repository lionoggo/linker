package daemon

import (
	"github.com/chenhg5/linker/internal/api"
	"strings"
)

// Keep legacy English strings for existing CLI/MCP clients. UI clients use
// stable codes/parameters and never need to parse or translate server prose.
// helperIssue starts a preview issue about the Linker Helper.
const helperIssue = "Linker Helper: "

func backupMessages(messages []string) []api.BackupMessage {
	out := []api.BackupMessage{}
	fixed := map[string]string{
		"The system proxy, enhanced-mode state and helper handoff state will remain unchanged.":      "preserve",
		"The backup's enhanced-mode switch is not restored.":                                         "preserve",
		"Missing credentials or URLs: re-export the source with Include credentials enabled.":        "missing_hint",
		"Required subscriptions could not be read. Check their availability and preview again.":      "subscription_hint",
		"Required subscriptions were read for validation; no cache files are saved until you apply.": "subscription_checked",
		"Subscription cache could not be saved; refresh subscriptions before restarting.":            "cache_failed",
		"The enabled system proxy could not be updated to the restored listener.":                    "proxy_failed",
		"Configuration was saved, but the core could not reload. The recovery point is available.":   "reload_failed",
		"Module files could not be saved; check the data folder's permissions.":                      "module_files_failed",
	}
	for _, message := range messages {
		code, ok := fixed[message]
		m := api.BackupMessage{Code: code}
		if !ok {
			m.Code = "validation"
			for _, pair := range [][2]string{{"node: ", "node"}, {"subscription: ", "subscription"}, {"rule set: ", "rule_set"}, {"setting: ", "setting"}, {"subscription unavailable: ", "subscription_unavailable"}, {"subscription has no usable nodes: ", "subscription_empty"}, {moduleNoAddress, "module_no_address"}, {nodeNoCredentials, "missing_credentials"}, {helperIssue, "helper"}} {
				if name, found := strings.CutPrefix(message, pair[0]); found {
					m.Code = pair[1]
					m.Params = map[string]string{"name": name}
					break
				}
			}
		}
		out = append(out, m)
	}
	return out
}

// moduleNoAddress starts the warning that a remote module's address is not
// in the backup (exported without secrets) and not known here: it is
// restored without one, so it is no longer updated.
const moduleNoAddress = "module restored without its address: "

// nodeNoCredentials starts the warning that a node is restored without
// its credentials (not in the backup, none here for the same name and
// destination): it is marked and connects nowhere until they are given.
const nodeNoCredentials = "node restored without credentials: "

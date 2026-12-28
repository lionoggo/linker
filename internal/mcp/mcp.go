// Package mcp serves Linker to MCP clients (Claude Code, Codex, ...) over
// stdio: newline-delimited JSON-RPC 2.0. Each tool is one daemon API call.
//
//	claude mcp add linker -- linker mcp
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/version"
)

// ProtocolVersion is the MCP revision this server speaks.
const ProtocolVersion = "2025-06-18"

// Caller performs one daemon API call (client.Client.Do).
type Caller func(ctx context.Context, method, path string, in, out any) error

// Uploader streams a local file to the daemon (client.Client.Upload).
type Uploader func(ctx context.Context, path string, query url.Values, file string, out any) error

// Option configures Serve.
type Option func(*serveOptions)

type serveOptions struct{ uploader Uploader }

// WithUploader lets the tools that send a local file work (send_taildrop).
// Without it they answer with an error that points at the CLI.
func WithUploader(up Uploader) Option {
	return func(o *serveOptions) { o.uploader = up }
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
	call        func(ctx context.Context, c Caller, args map[string]any) (any, error)
	// upload is a tool that sends a local file; it takes the uploader
	// Serve was given instead of the JSON caller.
	upload func(ctx context.Context, up Uploader, args map[string]any) (any, error)
}

func schema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}
func strs(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

var readOnly = map[string]any{"readOnlyHint": true}
var changes = map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": true}
var destructive = map[string]any{"readOnlyHint": false, "destructiveHint": true}

func get(path string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, _ map[string]any) (any, error) {
		var out json.RawMessage
		err := c(ctx, http.MethodGet, path, nil, &out)
		return out, err
	}
}

// query sends the tool arguments as GET query parameters.
// query forwards the arguments as the query string: only keys, when it
// is given some (so an argument the tool does not declare, such as
// follow on /v1/logs, cannot change what the call does).
func query(path string, keys ...string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		q := url.Values{}
		for k, v := range args {
			if len(keys) > 0 && !slices.Contains(keys, k) {
				continue
			}
			switch v := v.(type) {
			case string:
				if v != "" {
					q.Set(k, v)
				}
			case float64:
				q.Set(k, fmt.Sprint(int(v)))
			case bool:
				if v {
					q.Set(k, "true")
				}
			}
		}
		p := path
		if len(q) > 0 {
			p += "?" + q.Encode()
		}
		var out json.RawMessage
		err := c(ctx, http.MethodGet, p, nil, &out)
		return out, err
	}
}

// netPolicy turns flat tool arguments into POST /v1/network/policies.
func netPolicy(remove bool) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		strList := func(k string) []string {
			var out []string
			if v, ok := args[k].([]any); ok {
				for _, x := range v {
					if s, ok := x.(string); ok {
						out = append(out, s)
					}
				}
			}
			return out
		}
		name, _ := args["name"].(string)
		dry, _ := args["dry_run"].(bool)
		body := map[string]any{"dry_run": dry}
		if remove {
			body["remove"] = name
		} else {
			mode, _ := args["mode"].(string)
			here, _ := args["here"].(bool)
			body["here"] = here
			body["policy"] = map[string]any{
				"name": name, "mode": mode, "select": args["select"],
				"match": map[string]any{"router": strList("router"), "gateway": strList("gateway"), "cidr": strList("cidr"), "ssid": strList("ssid"), "type": strList("type")},
			}
		}
		var out json.RawMessage
		err := c(ctx, http.MethodPost, "/v1/network/policies", body, &out)
		return out, err
	}
}

func subEditSchema() map[string]any {
	return schema(map[string]any{
		"name": str("subscription name"), "new_name": str("rename the subscription (set_subscription); groups, the current subscription and overrides that use it follow"), "interval": str("e.g. 12h; \"0\" for manual"),
		"filter": str("keep nodes whose name matches this regex"), "exclude": str("drop nodes whose name matches this regex"),
		"rename": map[string]any{"type": "array", "description": "regex renames in order; replace may use $1",
			"items": map[string]any{"type": "object", "properties": map[string]any{"pattern": str("regex"), "replace": str("replacement")}, "required": []string{"pattern"}}},
		"flag": boolean("put the country flag before names"), "dry_run": boolean("validate only (set_subscription)"),
		"user_agent": str("User-Agent sent when downloading it (set_subscription), for providers that answer only some clients; \"\" for Linker's own"),
	}, "name")
}

// wrapped sends the tool arguments, except dry_run, as the object under
// key: {"<key>": {...args}, "dry_run": ...}.
func wrapped(path, key string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		inner := map[string]any{}
		body := map[string]any{key: inner}
		for k, v := range args {
			if k == "dry_run" || k == "old_name" {
				body[k] = v
				continue
			}
			inner[k] = v
		}
		var out json.RawMessage
		err := c(ctx, http.MethodPost, path, body, &out)
		return out, err
	}
}

// patch sends the tool arguments with PATCH (only the fields given change).
func patch(path string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		var out json.RawMessage
		err := c(ctx, http.MethodPatch, path, args, &out)
		return out, err
	}
}

// patchKeys is patch forwarding only keys: an argument the tool does not
// declare (a password, say) never reaches the API.
func patchKeys(path string, keys ...string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		in := map[string]any{}
		for _, k := range keys {
			if v, ok := args[k]; ok {
				in[k] = v
			}
		}
		var out json.RawMessage
		err := c(ctx, http.MethodPatch, path, in, &out)
		return out, err
	}
}

// postKeys is post forwarding only keys (no passphrase from an agent).
func postKeys(path string, keys ...string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		in := map[string]any{}
		for _, k := range keys {
			if v, ok := args[k]; ok {
				in[k] = v
			}
		}
		var out json.RawMessage
		err := c(ctx, http.MethodPost, path, in, &out)
		return out, err
	}
}

// putKeys is put forwarding only keys.
func putKeys(path string, keys ...string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		in := map[string]any{}
		for _, k := range keys {
			if v, ok := args[k]; ok {
				in[k] = v
			}
		}
		var out json.RawMessage
		err := c(ctx, http.MethodPut, path, in, &out)
		return out, err
	}
}

// setTailscale changes the profile's tailscale block: it reads the block
// and the profile revision, applies the fields the tool declares (never the
// policy name, never a key) and writes the whole block back.
func setTailscale(ctx context.Context, c Caller, args map[string]any) (any, error) {
	var st struct {
		Config          json.RawMessage `json:"config"`
		ProfileRevision string          `json:"profile_revision"`
	}
	if err := c(ctx, http.MethodGet, "/v1/tailscale", nil, &st); err != nil {
		return nil, err
	}
	dry, _ := args["dry_run"].(bool)
	body := map[string]any{"profile_revision": st.ProfileRevision, "dry_run": dry}
	if off, _ := args["off"].(bool); off {
		body["off"] = true
	} else {
		cfg := map[string]any{}
		if len(st.Config) > 0 {
			if err := json.Unmarshal(st.Config, &cfg); err != nil {
				return nil, err
			}
		}
		for _, k := range []string{"control_url", "hostname", "ephemeral", "accept_routes", "accept_search_domain", "exit_node",
			"exit_node_allow_lan_access", "advertise_routes", "advertise_exit_node", "advertise_tags", "allow_local_ports", "taildrop_dir"} {
			if v, ok := args[k]; ok {
				cfg[k] = v
			}
		}
		body["config"] = cfg
	}
	var out json.RawMessage
	err := c(ctx, http.MethodPut, "/v1/tailscale", body, &out)
	return out, err
}

// sendTaildrop streams a local file to a tailnet device. The file leaves
// this computer, so it needs confirm=true unless it is a dry run.
func sendTaildrop(ctx context.Context, up Uploader, args map[string]any) (any, error) {
	peer, _ := args["peer"].(string)
	path, _ := args["path"].(string)
	name, _ := args["name"].(string)
	dry, _ := args["dry_run"].(bool)
	if peer == "" || path == "" {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "peer and path are required"}
	}
	if !dry {
		if confirm, _ := args["confirm"].(bool); !confirm {
			return nil, &api.Error{Code: api.CodeBadRequest,
				Message:    "send_taildrop sends the file to another device; call it with confirm=true when the user asked for it",
				Suggestion: "use dry_run=true to check first, or `linker taildrop send --peer <device> --file <path>` on the command line"}
		}
	}
	if up == nil {
		return nil, &api.Error{Code: api.CodeUnsupported, Message: "this MCP server cannot send local files",
			Suggestion: "use `linker taildrop send --peer <device> --file <path>` on the command line"}
	}
	q := url.Values{"peer": {peer}}
	if name != "" {
		q.Set("name", name)
	}
	if dry {
		q.Set("dry_run", "true")
	}
	var out json.RawMessage
	if err := up(ctx, "/v1/taildrop/send", q, path, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// installUpdate replaces the running app, so it needs confirm=true: agents
// call it only when the person asked for the update.
func installUpdate(ctx context.Context, c Caller, args map[string]any) (any, error) {
	if ok, _ := args["confirm"].(bool); !ok {
		return nil, &api.Error{Code: api.CodeBadRequest, Message: "install_update restarts Linker into the new version",
			Suggestion: "call it only when the user asked to update, with confirm=true; check_update tells what is available"}
	}
	var out json.RawMessage
	err := c(ctx, http.MethodPost, "/v1/update/install", nil, &out)
	return out, err
}

// ifExists lets a remove tool succeed with changed false when there is
// nothing to remove, if the call says if_exists.
func ifExists(call func(context.Context, Caller, map[string]any) (any, error)) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		ok, _ := args["if_exists"].(bool)
		delete(args, "if_exists")
		out, err := call(ctx, c, args)
		var ae *api.Error
		if err != nil && ok && errors.As(err, &ae) && ae.Code == api.CodeNotFound {
			dry, _ := args["dry_run"].(bool)
			return api.Change{DryRun: dry, Summary: "nothing to remove: " + ae.Message}, nil
		}
		return out, err
	}
}

// post sends the tool arguments (renamed via keys) as the request body.
func post(path string) func(context.Context, Caller, map[string]any) (any, error) {
	return func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		var out json.RawMessage
		err := c(ctx, http.MethodPost, path, args, &out)
		return out, err
	}
}

var tools = []tool{
	{Name: "export_profile_backup", Description: "Export a versioned configuration document. Credentials and all URLs are omitted by default. include_secrets explicitly includes credentials and URLs; handle the result as a private file, or set use_saved_passphrase to encrypt it with the saved backup passphrase (encrypted: true; the user restores it with that passphrase). backup_id optionally exports a local recovery point.", InputSchema: schema(map[string]any{"include_secrets": boolean("explicitly include credentials and URLs"), "backup_id": str("optional recovery point ID"), "use_saved_passphrase": boolean("encrypt the file with the saved backup passphrase (set in Linker's WebDAV settings)")}), Annotations: readOnly, call: postKeys("/v1/profile/backup", "include_secrets", "backup_id", "use_saved_passphrase")},
	{Name: "list_profile_backups", Description: "List metadata for the ten retained local full recovery points, without their credentials.", InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/profile/backups")},
	{Name: "preview_profile_restore", Description: "Preview a configuration backup without applying it. Supply data, backup_id (a recovery point or scheduled backup) or webdav_file (from list_webdav_backups). An encrypted backup (data or webdav_file) opens with the saved passphrase only. expect_revision binds the profile; expect_base (undo_base from apply_rule_edit) also binds group choices and modules. Returns redacted changes, missing dependencies and an expiring preview_id.", InputSchema: schema(map[string]any{"data": str("backup document JSON as text"), "backup_id": str("local recovery point ID"), "webdav_file": str("a backup's name in the WebDAV folder"), "expect_revision": str("require this profile revision"), "expect_base": str("require this configuration and group-choice digest")}), Annotations: readOnly, call: postKeys("/v1/profile/restore/preview", "data", "backup_id", "webdav_file", "expect_revision", "expect_base")},
	{Name: "restore_profile", Description: "Apply a previously reviewed preview_id if configuration and personal group choices have not changed. Writes a full local 0600 recovery point first. Preserves system-proxy/enhanced-mode activation and helper handoff state. dry_run validates without applying.", InputSchema: schema(map[string]any{"preview_id": str("ID from preview_profile_restore"), "dry_run": boolean("validate only")}, "preview_id"), Annotations: destructive, call: post("/v1/profile/restore")},
	{Name: "status", Description: "Linker status: running or not, mode, local proxy address, system proxy, policy groups and what each currently uses. With many lines pass brief=true: groups then leave out their member lists (member_count says how many; list_groups or list_nodes has them).",
		InputSchema: schema(map[string]any{"brief": boolean("leave out each group's member list")}), Annotations: readOnly, call: query("/v1/status")},
	{Name: "traffic", Description: "Current upload/download speed (bytes/s), totals and number of open connections.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/traffic")},
	{Name: "get_performance", Description: "Memory and CPU Linker's own processes use: the app (or daemon) and, while enhanced mode runs, the Linker Helper. memory is the total; each process has the OS's memory figure, the Go heap, goroutines, CPU percent of one processor since the previous call (absent on the first) and when it started. alert (absent when fine): kind high (above 1 GB) or growing (kept rising for half an hour). core_starts: the latest core starts with took_ms (how long connections were cut on a reload), reload, enhanced, failed.",
		InputSchema: schema(map[string]any{"history": boolean("include the memory sampled every 10 seconds over the last hour")}), Annotations: readOnly, call: query("/v1/performance")},
	{Name: "list_connections", Description: "Open connections now with host, app (process path), matched rule and route chain (group → node), newest first. For connections that already ended use list_requests.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/connections")},
	{Name: "list_devices", Description: "LAN proxy clients and peers of the built-in tailnet (source: lan or tailnet). LAN devices are grouped by known MAC, otherwise IP: saved names, retained 90-day traffic, active connections, up to five recent requests and device rules; legacy IP history stays separate. A tailnet peer is listed whether or not it ever used this computer; tailnet.uses_this_machine says whether it did. Not a LAN scan; recent activity shares the 1000-closed-request window.", InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/devices")},
	{Name: "get_lan_setup", Description: "Proxy sharing state, candidate LAN interface addresses, HTTP/SOCKS5 port and the username devices give when a LAN password is set (password masked). Clients need allow_lan enabled and must configure their proxy manually; does not enable gateway mode.", InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/lan")},
	{Name: "route_device", Description: "Route by known MAC, otherwise exact source IP, before other rules. Unknown MAC never reuses its last IP. Existing IP rules stay unchanged unless bind explicitly converts one; follow removes only the selected identity's rules. For a tailnet peer one rule is written for each of its addresses, and via also accepts the tailnet's policy name. New connections only.", InputSchema: schema(map[string]any{"ip": str("device IPv4 or IPv6 address, or supply mac"), "mac": str("six-byte device MAC; can target an offline device"), "via": str("follow, proxy, auto, direct, reject, country, node:<name>, group:<name> or the tailnet's policy name"), "bind": boolean("explicitly convert the current exact IP rule to its known MAC; supply ip and optionally mac as a stale-page guard"), "dry_run": boolean("validate without changing profile")}, "via"), Annotations: changes, call: post("/v1/devices/route")},
	{Name: "name_device", Description: "Save a device name by known MAC, otherwise IP, without restarting the core. Empty name clears it; private Wi-Fi MAC rotation creates a different device.", InputSchema: schema(map[string]any{"ip": str("device IP, or supply mac"), "mac": str("device MAC"), "name": str("up to 80 characters, empty clears"), "dry_run": boolean("validate without saving")}, "name"), Annotations: changes, call: post("/v1/devices/name")},
	{Name: "tailscale_status", Description: "The built-in tailnet (profile tailscale): state, login page, this node, peers (online, exit-node capable, can receive files), the exit node in use and the one wanted, the Taildrop folder, and the profile's block with its revision. Without a tailscale block: configured false.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/tailscale")},
	{Name: "set_tailscale", Description: "Change the profile's tailscale block: only the fields given change, a list field replaces its list, and off: true removes the block (this computer's node identity stays until tailscale_logout). The policy name cannot be changed here. Call it with dry_run=true first when the person should see the change.",
		InputSchema: schema(map[string]any{
			"control_url":                str("coordination server (http:// or https://); empty uses Tailscale's own"),
			"hostname":                   str("this node's name in the tailnet; empty uses the machine name"),
			"ephemeral":                  boolean("leave the tailnet when this computer goes offline"),
			"accept_routes":              boolean("use the subnets other nodes advertise"),
			"accept_search_domain":       boolean("resolve short MagicDNS names"),
			"exit_node":                  str("default exit node: a device name or tailnet address; empty for none"),
			"exit_node_allow_lan_access": boolean("keep the local network reachable while an exit node is in use"),
			"advertise_routes":           strs("subnets this computer offers the tailnet"),
			"advertise_exit_node":        boolean("offer this computer as an exit node"),
			"advertise_tags":             strs("ACL tags this node asks for, tag:name"),
			"allow_local_ports":          map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "local ports tailnet peers may reach"},
			"taildrop_dir":               str("folder for received files (absolute, or starting with ~/)"),
			"off":                        boolean("remove the tailscale block from the profile"),
			"dry_run":                    boolean("validate only"),
		}), Annotations: changes, call: setTailscale},
	{Name: "tailscale_login", Description: "Start logging in to the built-in tailnet: the login page URL, or the state when a key is already saved. No login key is accepted here; ask the person to run `linker tailscale login --auth-key-stdin < key.txt` for that.",
		InputSchema: schema(map[string]any{"dry_run": boolean("validate only")}), Annotations: changes, call: postKeys("/v1/tailscale/login", "dry_run")},
	{Name: "tailscale_logout", Description: "Leave the built-in tailnet: deletes this computer's node identity and the saved login key; the next login is a new device.",
		InputSchema: schema(map[string]any{"dry_run": boolean("validate only")}), Annotations: destructive, call: postKeys("/v1/tailscale/logout", "dry_run")},
	{Name: "set_tailscale_exit_node", Description: "Use a tailnet device as exit node, live (no restart), or none with an empty peer. tailscale_status lists the devices and says which offer to be one.",
		InputSchema: schema(map[string]any{"peer": str("device name, MagicDNS name or tailnet address; empty uses none"), "dry_run": boolean("validate only")}, "peer"), Annotations: changes, call: putKeys("/v1/tailscale/exit-node", "peer", "dry_run")},
	{Name: "list_taildrop", Description: "Files received over the built-in tailnet (Taildrop) and transfers in progress, with the folder they are in.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/taildrop")},
	{Name: "send_taildrop", Description: "Send a local file to a tailnet device of the same Tailscale user. The file leaves this computer: call it only when the user asked for it, with confirm=true; dry_run checks without sending. A device the control server reports offline is tried anyway, with a warning in the result.",
		InputSchema: schema(map[string]any{"peer": str("device name, MagicDNS name or tailnet address"), "path": str("path of a local regular file"), "name": str("name the device receives it under (default: the file's name)"), "dry_run": boolean("validate only"), "confirm": boolean("the user asked to send this file")}, "peer", "path"),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": true}, upload: sendTaildrop},
	{Name: "delete_taildrop", Description: "Delete a file received over the built-in tailnet.",
		InputSchema: schema(map[string]any{"name": str("the received file's name"), "dry_run": boolean("validate only")}, "name"), Annotations: destructive, call: postKeys("/v1/taildrop/delete", "name", "dry_run")},
	{Name: "list_requests", Description: "Request history: open and recently closed connections (the last 1000), newest first, with app, host, matched rule, route chain (group → node), via (direct/proxy/reject), bytes and start/end time. Use to see what an app connected to and which line it took.",
		InputSchema: schema(map[string]any{
			"app": str("only this app (name or path, substring)"), "host": str("only hosts containing this"),
			"via": str("direct, proxy or reject"), "state": str("active, closed or failed"),
			"q":        str("search host, address, app, rule and route: every word must match, -word excludes (e.g. \"github -chrome\"), \"a phrase\" is one word"),
			"collapse": boolean("fold repeats next to each other (same target, app, line and outcome) into one row; count says how many"),
			"limit":    map[string]any{"type": "integer", "description": "at most this many (default 200, up to 1000)"},
		}), Annotations: readOnly, call: query("/v1/requests")},
	{Name: "list_request_apps", Description: "Requests summed by app: open connections, live upload/download speed (bytes/s, smoothed over a few seconds) and the bytes of the kept history. Fastest first, or sort total. Use to see which app is using the bandwidth right now; then list_requests with app= for its connections.",
		InputSchema: schema(map[string]any{
			"sort": str("speed (default) or total"), "app": str("only this app (name or path, substring)"), "host": str("only hosts containing this"),
			"via": str("direct, proxy or reject"), "state": str("active, closed or failed"), "q": str("search, as list_requests"),
		}), Annotations: readOnly, call: query("/v1/requests/apps")},
	{Name: "get_stats", Description: "Data used per day (last N days, default 30) and per month, each split by app and by line (node, DIRECT, REJECT), largest first. Use to answer how much an app or a line used.",
		InputSchema: schema(map[string]any{"days": map[string]any{"type": "integer", "description": "how many recent days, 1 to 90 (default 30)"}}),
		Annotations: readOnly, call: query("/v1/stats")},
	{Name: "get_usage_series", Description: "Data used over time by one dimension: app (program), line (node, DIRECT, REJECT) or device (other devices using Linker over the LAN, named as on the Devices page). Range today is hourly; 7d and 30d are daily. Items are largest first, each with its own curve; the rest are one item Other. Use to answer which app, line or device used the most, and when.",
		InputSchema: schema(map[string]any{
			"by":    map[string]any{"type": "string", "enum": []string{"app", "line", "device"}, "description": "dimension (default app)"},
			"range": map[string]any{"type": "string", "enum": []string{"today", "7d", "30d"}, "description": "time range (default 7d)"},
			"top":   map[string]any{"type": "integer", "description": "items before the rest are one Other, 1 to 50 (default 10)"},
		}),
		Annotations: readOnly, call: query("/v1/stats/series")},
	{Name: "get_network", Description: "The network this computer is on (interface, wifi/ethernet, gateway IP, router MAC, Wi-Fi name when the OS reveals it: macOS 14+ hides it without Location permission), the network policies, and what the matching one sets on top of the person's own mode and lines.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/network")},
	{Name: "set_network_policy", Description: "Add or replace (by name) a network policy: on matching networks Linker uses this mode and/or these group members, like Surge's SSID policies (e.g. home Wi-Fi direct, the office through one line). It overlays the person's settings without saving them; leaving the network restores theirs. Match by router MAC (here=true takes this network's; needs no permission), gateway IP, cidr (this computer's address range), ssid or type. First matching policy wins.",
		InputSchema: schema(map[string]any{
			"name": str("policy name, e.g. Home"), "here": boolean("match this network's router"),
			"router": strs("router MACs"), "gateway": strs("gateway IPs"), "cidr": strs("address ranges like 10.20.0.0/16"),
			"ssid": strs("Wi-Fi names, * and ? wildcards"), "type": strs("wifi, ethernet or other"),
			"mode":    str("rule, global or direct (optional)"),
			"select":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "group -> member, e.g. {\"Proxy\": \"hk-03\"} (optional)"},
			"dry_run": boolean("validate only"),
		}, "name"), Annotations: changes, call: netPolicy(false)},
	{Name: "remove_network_policy", Description: "Delete a network policy by name (get_network lists them). On its network, the user's own mode and lines apply again.",
		InputSchema: schema(map[string]any{"name": str("policy name"), "dry_run": boolean("validate only")}, "name"),
		Annotations: changes, call: netPolicy(true)},
	{Name: "list_subscriptions", Description: "Subscriptions: node count, data used and left and expiry as the provider reports them (usage.alert: expired, exhausted, expiring within 7 days, low at 90% used), update interval, last successful update, and the last error with failures in a row (cached nodes stay in use). URLs are masked.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/subscriptions")},
	{Name: "update_subscriptions", Description: "Fetch subscriptions now (names; empty = all). A failure keeps the cached nodes.",
		InputSchema: schema(map[string]any{"names": strs("subscription names; empty = all")}), Annotations: changes, call: post("/v1/subscriptions/update")},
	{Name: "preview_subscription", Description: "Show, without saving, how filter/exclude regexes, renames and flags would name and filter a subscription's cached nodes, which references (groups, rules, nicknames, network policies, selections) would follow renamed nodes, and which would lose dropped ones. Use before set_subscription.",
		InputSchema: subEditSchema(), Annotations: readOnly, call: post("/v1/subscriptions/preview")},
	{Name: "set_subscription", Description: "Change a subscription: new_name (rename it; groups, the current subscription and overrides using it follow; dry_run lists them), interval (e.g. 12h; \"0\" for manual), filter (keep matching names; \"\" for all), exclude (drop matching names), rename (ordered regex replacements, e.g. remove a provider prefix), flag (put the country flag before names). Omitted fields stay. Renamed nodes keep their place in groups, rules and selections.",
		InputSchema: subEditSchema(), Annotations: changes, call: post("/v1/subscriptions/set")},
	{Name: "set_group", Description: "Add a policy group, or replace the one with this name (everything not given is cleared). type: select (pick by hand or with select_node), url-test (follows the lowest latency), fallback (first member that works), load-balance (spreads connections; strategy round-robin or consistent-hashing, which keeps a site on one member) or smart (the member with the best recent connection success and speed; list_groups shows the scores). The main group (the first select group, where a person chooses a line) stays select when set to another type: an automatic group with that type is added inside it and chosen (group.main_auto). Members come from proxies (node, group, DIRECT, REJECT names), use (whole subscriptions, with filter), include_all or country. Saves a recovery point first; reloads the core. Use list_nodes and list_groups for names, and group_config for a group's saved settings before changing it; then route traffic to it with route_site, route_app, add_rule or set_node_via (chains). To rename a group give old_name: groups, rules, listeners, chains, the global policy, network policies and its saved choice follow (dry_run lists them).",
		InputSchema: schema(map[string]any{
			"name": str("group name"), "old_name": str("rename: the group's current name; what names it follows"), "type": str("select, url-test, fallback, load-balance or smart"),
			"proxies": strs("members: node or group names, DIRECT, REJECT"), "use": strs("subscriptions whose nodes are added"),
			"filter": str("with use: keep node names matching this regex"), "include_all": boolean("add every node"),
			"country": str("add nodes that exit in this country (ISO code, measured)"), "strategy": str("load-balance: round-robin or consistent-hashing"),
			"url": str("health check URL (url-test, fallback, load-balance, smart)"), "interval": str("health check interval, e.g. 5m"), "timeout": map[string]any{"type": "integer", "description": "fallback, smart: milliseconds one health check may take (default 5000)"},
			"dry_run": boolean("validate only"),
		}, "name", "type"), Annotations: changes, call: wrapped("/v1/groups/set", "group")},
	{Name: "group_config", Description: "The policy groups as the profile defines them (members, subscriptions used, filter, type, test URL and interval), and the subscriptions a group can use: what set_group takes, for editing one group without clearing its other settings. Groups added by overrides and per-app groups are not in it.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/groups/config")},
	{Name: "add_auto_group", Description: "Add an automatic group (url-test: Linker keeps it on the fastest line) to the main group, for a profile that has none: made of the main group's lines (the same subscriptions and filter, so lines added later join it), first in the main group, not chosen (select_node picks it). A profile without a main group (its main group was made automatic) gets it back as a select group, on the automatic group. Refused (conflict) when the main group has an automatic group already, or (invalid) with fewer than 2 lines. Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("the group's name (default Auto; a taken name gets a number)"), "dry_run": boolean("validate only")}),
		Annotations: changes, call: post("/v1/groups/add-auto")},
	{Name: "remove_group", Description: "Remove a policy group. Refused while other groups, chains (via), rules, the global policy or network policies use it; the error's details list them, so change those first. Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("group name"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "name"),
		Annotations: destructive, call: ifExists(post("/v1/groups/remove"))},
	{Name: "list_listeners", Description: "Listeners: extra local proxy ports (mixed, socks or http), each with its own routing: a sub-rule table (rules), one policy, or the main rules. Also the sub-rule tables there are, and warnings (a listener open to other devices without a password). Passwords are *** unless secrets=true; set secrets only when the user explicitly asks to see them.",
		InputSchema: schema(map[string]any{"secrets": boolean("include users' passwords; only when the user explicitly asks to see them")}), Annotations: readOnly, call: query("/v1/listeners")},
	{Name: "set_listener", Description: "Add a listener, or replace the one with this name (everything not given is cleared). listen is address:port: 127.0.0.1:7920 for this computer only, 0.0.0.0:7920 for other devices too (then give users, or the result warns that anyone on the network can use it; tell the person). rules names a sub-rule table (see list_listeners; a table without MATCH falls back to the main rules), policy a node, group, DIRECT or REJECT; give at most one. Applies in rule mode only. A user password of *** keeps the saved one. limit caps the port's speed (see its description). Saves a recovery point first; reloads the core (a change of limit alone keeps open connections). Check with explain_route listener=<name>.",
		InputSchema: schema(map[string]any{
			"name": str("listener name: letters, digits, - or _"), "type": str("mixed (default), socks or http"),
			"listen": str("address:port, e.g. 127.0.0.1:7920"), "rules": str("a sub-rule table"), "policy": str("a node, group, DIRECT or REJECT"),
			"users": map[string]any{"type": "array", "description": "usernames and passwords the port asks for", "items": map[string]any{"type": "object",
				"properties": map[string]any{"username": str("username"), "password": str("password")}, "required": []string{"username", "password"}}},
			"limit": map[string]any{"type": "object", "description": "speed cap in Mbit/s shared by all the port's connections (TCP and UDP): down toward its clients, up from them, each optional (0.1 to 100000; 0 or left out: none that way). A cap, not a priority; the main port and enhanced mode are never capped. Left out, the saved cap stays; {} removes it",
				"properties": map[string]any{"down": map[string]any{"type": "number", "description": "Mbit/s"}, "up": map[string]any{"type": "number", "description": "Mbit/s"}}},
			"dry_run": boolean("validate only"),
		}, "name", "listen"), Annotations: changes, call: wrapped("/v1/listeners/set", "listener")},
	{Name: "remove_listener", Description: "Remove a listener. Refused while IN-NAME rules name it; the error's details list them. Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("listener name"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "name"),
		Annotations: destructive, call: ifExists(post("/v1/listeners/remove"))},
	{Name: "list_sub_rules", Description: "Sub-rule tables: named rule tables (rule syntax) that listeners (rules) and SUB-RULE rules use, each with its rules and what uses it. A table without a final MATCH falls back to the main rules.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/sub-rules")},
	{Name: "set_sub_rules", Description: "Add a sub-rule table or replace its rules: lines like the main rules (TYPE,VALUE,POLICY; AND/OR/NOT; RULE-SET; SUB-RULE,(CONDITION),TABLE into another table, no loops). End with MATCH,POLICY to decide everything; without it, what the table does not match falls back to the main rules. Use dry_run first; saves a recovery point first. Check with explain_route listener=<name>.",
		InputSchema: schema(map[string]any{"name": str("table name: letters, digits, - or _"), "rules": strs("rule lines, in match order"), "dry_run": boolean("validate only")}, "name", "rules"),
		Annotations: changes, call: post("/v1/sub-rules/set")},
	{Name: "remove_sub_rules", Description: "Remove a sub-rule table. Refused while listeners or SUB-RULE rules use it; the error's details list them. Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("table name"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "name"),
		Annotations: destructive, call: ifExists(post("/v1/sub-rules/remove"))},
	{Name: "list_overrides", Description: "Overrides: the person's own changes to subscription nodes (remove, patch non-secret fields such as tls.sni, add), groups and rules, kept through subscription updates and Clash/Surge imports. Each with scope (all or subscription:<name>), on/off, active, and warnings (operations matching nothing, certificate checks turned off). Secrets of added nodes and header values are *** unless secrets=true; set secrets only when the user explicitly asks to see passwords, keys or header values.",
		InputSchema: schema(map[string]any{"secrets": boolean("include passwords, UUIDs, keys and header values; only when the user explicitly asks to see secrets")}), Annotations: readOnly, call: query("/v1/overrides")},
	{Name: "set_override", Description: "Add an override, or replace the one with this name. Call it with dry_run=true first and show the person the diff (nodes added/removed/changed, groups, rules), then again without. Before saving, tell the person plainly about two things the preview flags: insecure (nodes whose certificate checks it turns off: anyone on the path can pose as the server) and warnings with code override.via_plaintext (a node sent via another one whose username and password then travel unencrypted through it). override: {name, scope: all | subscription:<name>, enabled?, nodes?: {remove: [regex], patch: [{match: regex, set: {field: value}, via?}], add: [proxy entries], via?: {added node: node or group}}, groups?: {prepend, append, delete, members: {group: {prepend, append, delete}}}, rules?: {prepend, append, delete}}. Patch fields: list_overrides gives patch_fields; secrets and the server cannot be patched. Overrides cannot replace the main group or the final MATCH rule. Saves a recovery point first.",
		InputSchema: schema(map[string]any{
			"override": map[string]any{"type": "object", "description": "the override (see the description)"},
			"dry_run":  boolean("preview the diff without saving"),
		}, "override"), Annotations: changes, call: post("/v1/overrides/set")},
	{Name: "preview_override", Description: "What set_override would change (set_override with dry_run=true): the diff of nodes, groups and rules, and warnings. Nothing is saved. Tell the person about insecure nodes (certificate checks off) and override.via_plaintext warnings (credentials sent unencrypted through another node) before they save.",
		InputSchema: schema(map[string]any{"override": map[string]any{"type": "object", "description": "the override, as for set_override"}}, "override"), Annotations: readOnly,
		call: func(ctx context.Context, c Caller, args map[string]any) (any, error) {
			args["dry_run"] = true
			return post("/v1/overrides/set")(ctx, c, args)
		}},
	{Name: "enable_override", Description: "Switch an override on (enabled=true) or off (it is kept). Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("override name"), "enabled": boolean("on or off"), "dry_run": boolean("validate only")}, "name", "enabled"),
		Annotations: changes, call: post("/v1/overrides/enable")},
	{Name: "move_override", Description: "Move an override to position to (0 is first; overrides apply in order, so a later one sees what earlier ones did, and earlier rules come first). Call it with dry_run=true first: the diff lists rules that change position (moved, with from and to). Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("override name"), "to": map[string]any{"type": "integer", "description": "new position, 0 is first"}, "dry_run": boolean("validate only")}, "name", "to"),
		Annotations: changes, call: post("/v1/overrides/move")},
	{Name: "import_cvr_override", Description: "Turn a Clash Verge Rev override file into one override: a sequence file for rules, proxies or proxy-groups (prepend, append, delete) or a Merge file (prepend-rules, append-proxies, ... and the rule-providers the added rules use). Settings of this computer (dns, ports, mode, tun), whole-list replacements and Scripts are skipped, each with the reason. Call it with dry_run=true first and show the person the diff, skipped parts and insecure nodes (skip-cert-verify turns certificate checks off), then again without. An override with the same name is replaced. Saves a recovery point first.",
		InputSchema: schema(map[string]any{
			"yaml":    str("the CVR file's text"),
			"kind":    str("rules, proxies, groups or merge; empty tells it from the file"),
			"name":    str("override name (default cvr)"),
			"scope":   str("all (default) or subscription:<name>"),
			"dry_run": boolean("preview only"),
		}, "yaml"), Annotations: changes, call: post("/v1/overrides/import-cvr")},
	{Name: "remove_override", Description: "Remove an override. Saves a recovery point first.",
		InputSchema: schema(map[string]any{"name": str("override name"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "name"),
		Annotations: destructive, call: ifExists(post("/v1/overrides/remove"))},
	{Name: "get_delays", Description: "The last latency measured for each node or group (by test_latency, the window or the menu bar), without measuring again: ms, or error when it failed, and at (when). By default only the last ten minutes; max_age=0 gives every result kept (the last per node, across restarts). Use test_latency first if it is empty or old.",
		InputSchema: schema(map[string]any{"max_age": map[string]any{"type": "integer", "minimum": 0, "description": "seconds; default 600, 0 for all"}}), Annotations: readOnly, call: query("/v1/delays")},
	{Name: "list_regions", Description: "Where each node's traffic exits (country, city), as measured earlier through the node; does not measure. Use locate_nodes to measure nodes missing here.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/regions")},
	{Name: "set_system_proxy", Description: "Point the operating system's proxy at Linker (enabled=true) or restore it (false). Apps that follow the system proxy (browsers) then go through Linker; enhanced mode covers the rest.",
		InputSchema: schema(map[string]any{"enabled": boolean("on or off"), "dry_run": boolean("validate only")}, "enabled"), Annotations: changes, call: post("/v1/system-proxy")},
	{Name: "add_subscription", Description: "Add a provider's subscription (its URL is a secret: never repeat it back). update=true fetches it now (recommended); group adds its nodes to that group (created as select if missing). Interval defaults to the provider's suggestion or 24h. Then use list_subscriptions for the plan and set_subscription to filter or rename nodes.",
		InputSchema: schema(map[string]any{
			"name": str("a short name"), "url": str("subscription URL"), "update": boolean("fetch now"), "group": str("add its nodes to this group"),
			"interval": str("e.g. 12h; \"0\" for manual"), "filter": str("keep node names matching this regex"), "exclude": str("drop node names matching this regex"),
			"user_agent": str("User-Agent sent when downloading it, only for providers that answer only some clients (default: Linker's own)"),
			"dry_run":    boolean("validate only"),
		}, "name", "url"), Annotations: changes, call: post("/v1/subscriptions/add")},
	{Name: "remove_subscription", Description: "Remove subscriptions and their nodes (names). Groups stop using them; rules or chains that name their nodes make the change fail with the reason.",
		InputSchema: schema(map[string]any{"names": strs("subscription names"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "names"), Annotations: destructive, call: ifExists(post("/v1/subscriptions/remove"))},
	{Name: "list_rule_sets", Description: "Rule sets Linker downloads (rule lists, IP-ASN data, GeoIP / GeoSite data): name, kind, source (tokens masked), what the core loads (local / core / waiting), last update, size, rules, last error. helper_outdated: the core runs in a Linker Helper too old to load a changed set in place.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/rulesets")},
	{Name: "update_rule_sets", Description: "Download rule sets now (names from list_rule_sets; empty = all). A failed download keeps the copy from before. Changed copies reload in place without cutting connections; a first copy of a set the core still downloads itself makes the core start over (reload: reloaded, which ends open connections): dry_run says so first (would_reload). In enhanced mode on macOS and Linux the core also starts over, which a dry run cannot foresee, for changed contents it could not load in place (reload_reason says why) and with a Linker Helper too old to do that (helper_outdated in list_rule_sets).",
		InputSchema: schema(map[string]any{"names": strs("names from list_rule_sets; empty = all"), "dry_run": boolean("say what would happen, download nothing")}), Annotations: changes, call: post("/v1/rulesets/update")},
	{Name: "update_rule_lists", Description: "Download rule lists again now (names; empty = all) and reload if they changed.",
		InputSchema: schema(map[string]any{"names": strs("rule list names; empty = all")}), Annotations: changes, call: post("/v1/rulelists/update")},
	{Name: "remove_rule_list", Description: "Remove rule lists (names) and the rules that use them.",
		InputSchema: schema(map[string]any{"names": strs("rule list names from list_sites"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "names"), Annotations: destructive, call: ifExists(post("/v1/rulelists/remove"))},
	{Name: "remove_nodes", Description: "Remove nodes the profile defines (names; subscription nodes come and go with their subscription). Fails, with the reason, while groups, rules or chains still name them.",
		InputSchema: schema(map[string]any{"names": strs("node names from list_nodes"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "names"), Annotations: destructive, call: ifExists(post("/v1/nodes/remove"))},
	{Name: "list_duplicate_nodes", Description: "Profile lines that a subscription also serves (every field but the name, and the chain, the same): name, subscription, twin (the subscription's line). Such copies come from importing a provider's whole config or migrating from another app; they are listed twice and never follow the provider.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/nodes/duplicates")},
	{Name: "remove_duplicate_nodes", Description: "Remove profile lines a subscription also serves (names from list_duplicate_nodes; empty = all). Groups, rules, nicknames, chains and selections then name the subscription's line (twin). Saves a recovery point first (backup_id). Ask the user before removing.",
		InputSchema: schema(map[string]any{"names": strs("profile line names from list_duplicate_nodes; empty = all"), "dry_run": boolean("say what would change, change nothing")}), Annotations: destructive, call: post("/v1/nodes/duplicates/remove")},
	{Name: "get_settings", Description: "Everyday settings: local proxy address (listen), allow_lan, test_url, DNS resolvers (dns_remote, dns_direct, dns_servers), dns_hosts, dns_policy, tun_preserve_tailscale, and in the app launch_at_login, launch_silently, lightweight_window, hide_dock_icon (macOS), menu_bar_speed and quick_links_trusted (linker:// kinds that run without asking); browser_listen (the browser extension's address); accent (the app's and LAN web UI's accent colour, accent_chosen false while it is the default nobody picked); home_layout (the Overview page's cards, absent while it is the default). The built-in tailnet is not here: it has its own tools (tailscale_status, set_tailscale, tailscale_login, tailscale_logout, set_tailscale_exit_node, list_taildrop, send_taildrop, delete_taildrop).",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/settings")},
	{Name: "set_settings", Description: "Change settings: pass only the ones to change (others stay, even if something else changes settings at the same time). dns_hosts, dns_servers and dns_policy replace those collections whole. Changing listen or DNS reloads the core.",
		InputSchema: schema(map[string]any{
			"listen": str("local HTTP+SOCKS proxy address, e.g. 127.0.0.1:7890"), "allow_lan": boolean("let other devices use the proxy"),
			"test_url": str("latency test URL"), "dns_remote": strs("resolvers for proxied traffic"), "dns_remote_detour": str("how the remote resolvers are reached: proxy (default) or direct (from this computer: a local resolver such as mosdns, or a DoH server reached directly)"), "dns_direct": strs("resolvers for direct traffic; system = the OS"),
			"dns_hosts":              map[string]any{"type": "object", "description": "name -> list of IPs (or one domain)"},
			"dns_servers":            map[string]any{"type": "array", "description": "Named resolvers: [{name, url (IP literal), via (outbound policy)}]", "items": map[string]any{"type": "object"}},
			"dns_policy":             map[string]any{"type": "array", "description": "[{match, server or resolver}]", "items": map[string]any{"type": "object"}},
			"tun_preserve_tailscale": boolean("enhanced mode leaves Tailscale alone"), "launch_at_login": boolean("app only"), "menu_bar_speed": boolean("app only"),
			"launch_silently":     boolean("app only: opened at login, start in the tray without the window"),
			"lightweight_window":  boolean("app only: closing the window frees it (only the tray and the core stay)"),
			"hide_dock_icon":      boolean("app on macOS only: closing the window also hides the Dock icon; showing it brings it back"),
			"update_reminders":    boolean("look for new Linker releases by itself and announce them (default true); off, only a check asked for looks"),
			"browser_listen":      str("the browser extension's local address, e.g. 127.0.0.1:7891; empty for none"),
			"socks_listen":        str("an extra SOCKS5-only port, e.g. 127.0.0.1:7892; empty turns it off (with allow_lan, open to the LAN without a password)"),
			"http_listen":         str("an extra HTTP-only port, e.g. 127.0.0.1:7893; empty turns it off (with allow_lan, open to the LAN without a password)"),
			"ipv6":                boolean("IPv6; false: names resolve to IPv4 only and IPv6 connections are refused (never sent around the proxy)"),
			"ipv6_allow_ula":      boolean("with IPv6 off, allow non-public IPv6 (ULA fc00::/7) in DNS and rules while public IPv6 stays filtered and refused; no effect while IPv6 is on"),
			"tun_stack":           map[string]any{"type": "string", "enum": []string{"system", "gvisor", "mixed"}, "description": "enhanced mode's network stack"},
			"tun_mtu":             map[string]any{"type": "integer", "description": "enhanced mode's interface MTU, 1280 to 9000; 0: the core's default"},
			"fake_ip_filter":      strs("names that keep their real answer while Fake IP is on: example.com, +.example.com (with subdomains), .example.com (subdomains only), *.example.com, geosite:<category>, rule-set:<name> (at most 500; replaces the list; [] clears it)"),
			"tun_strict_route":    boolean("enhanced mode keeps traffic from going around the interface; false only to debug (DNS may leak)"),
			"quick_links_trusted": map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"mode", "select", "route"}}, "description": "app only: the kinds of linker:// link that keep running without asking; only a subset of those trusted now (taking trust back), never more"},
			"accent":              map[string]any{"type": "string", "enum": api.Accents, "description": "accent colour of the app and the LAN web UI on this computer (default mist)"},
			"home_layout": map[string]any{"type": "object", "description": "the Overview page's cards in order, replacing the layout: {cards: [{id, size}]} (size third, twoThirds or full; get_settings shows the current one, absent while it is the default)",
				"properties": map[string]any{"cards": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"id": str("card id"), "size": map[string]any{"type": "string", "enum": api.HomeCardSizes}}, "required": []string{"id"}}}}, "required": []string{"cards"}},
			"home_layout_reset": boolean("back to the default Overview page"),
			"dry_run":           boolean("validate only"),
		}), Annotations: changes, call: patch("/v1/settings")},
	{Name: "install_update", Description: "Download, verify and install the latest Linker, then restart into it. Only when the user explicitly asked to update; pass confirm=true. check_update first says whether there is one.",
		InputSchema: schema(map[string]any{"confirm": boolean("the user asked to update")}, "confirm"), Annotations: destructive, call: installUpdate},
	{Name: "cancel_update", Description: "Stop the Linker update download under way (install_update or the app's Download); its partial file is removed. Nothing happens when no download is running.",
		InputSchema: schema(map[string]any{}), Annotations: changes, call: post("/v1/update/cancel")},
	{Name: "set_gateway_mode", Description: "Gateway mode on this computer (macOS, Windows, Linux desktop) on or off: LAN devices (phones, TVs, game consoles) that set this computer's LAN address as their gateway and DNS go through Linker, all their TCP and UDP, with the same rules (per-device rules too). Needs enhanced mode. Any device on the network can use it without a password, so only when the user asked, on a network they trust; preview with dry_run. get_lan_setup's desktop_gateway says whether it is active, why not, and the address devices set.",
		InputSchema: schema(map[string]any{"enabled": boolean("on or off"), "dry_run": boolean("validate only")}, "enabled"),
		Annotations: changes, call: post("/v1/lan/gateway")},
	{Name: "set_router_mode", Description: "Router mode on or off: Linker captures the traffic of every device on the LAN interfaces (a Linux router such as OpenWrt, daemon running as root). status.gateway says whether it can run here and whether it is on. Changes how every device on the network gets out, so only when the user asked; preview with dry_run.",
		InputSchema: schema(map[string]any{"enabled": boolean("on or off"), "interfaces": strs("LAN interfaces to capture when turning on, e.g. br-lan (default: the profile's, else br-lan)"), "dry_run": boolean("validate only")}, "enabled"),
		Annotations: destructive, call: post("/v1/gateway")},
	{Name: "save_recovery_point", Description: "Save a recovery point of the configuration now. Do it before a change the user may want to undo; to undo, list_profile_backups, preview_profile_restore {backup_id}, then restore_profile {preview_id}. Linker keeps the latest ten (bulk rule edits, group changes and restores save one by themselves).",
		InputSchema: schema(map[string]any{"reason": str("why, shown in the list, e.g. before routing ChatGPT through US")}), Annotations: changes, call: post("/v1/profile/checkpoint")},
	{Name: "check_sites", Description: "Whether Google, YouTube, ChatGPT, GitHub, Netflix and a local site (Baidu, Yandex or Digikala, by the rules) open through Linker right now, with time and the node the rules predict. check_routes says which rule and line the real connection used.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: post("/v1/check")},
	{Name: "locate_nodes", Description: "Measure the country and city of each node's real exit IP (through the node, cached 24 h; no country means the check failed). Use when names do not say where a node is.",
		InputSchema: schema(map[string]any{"names": strs("node names; empty = every node"), "force": boolean("measure again")}),
		Annotations: readOnly, call: post("/v1/regions/locate")},
	{Name: "get_unlock", Description: "Which lines work with which services (Netflix, Disney+, YouTube Premium, ChatGPT, Claude, Gemini), as checked earlier: per line and service a status (available with the region, partial = Netflix's own titles only, blocked, unknown, error) and when it was checked; also the services and the list in use. Checks nothing; check_unlock asks the services.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/unlock")},
	{Name: "check_unlock", Description: "Check whether services work through lines, and in which region. This visits third-party services (Netflix, Disney+, YouTube, OpenAI, Anthropic, Google) through the chosen lines, so check only the lines and services the person asked about. Requests are spaced out; results younger than 6 h are reused unless force (never those of the last 10 minutes); a service that asks to slow down is listed in rate_limited. Needs Linker on; at most 100 lines and 10 minutes per call. Without nodes or group it checks every line. dry_run says what would be asked (pending) and what comes from the cache (skipped), asking nothing. If the call ends early the check goes on: get_unlock shows its results; cancel_unlock stops it.",
		InputSchema: schema(map[string]any{
			"nodes": strs("lines to check"), "group": str("check this group's lines instead"),
			"targets": strs("service ids from get_unlock, e.g. netflix, chatgpt; empty = every service"),
			"force":   boolean("ask again results younger than 6 h"),
			"dry_run": boolean("say what would be asked, asking nothing"),
		}), Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": true}, call: post("/v1/unlock/check")},
	{Name: "cancel_unlock", Description: "Stop the service check under way (check_unlock); what it has not checked yet is not kept. canceled says whether one was running.",
		InputSchema: schema(map[string]any{}), Annotations: changes, call: post("/v1/unlock/cancel")},
	{Name: "list_apps", Description: "Apps that used the network recently, the node they went through, and their per-app route (follow, auto, a country, proxy, direct). magpie is present when Magpie (a gateway for AI accounts, which connects to the providers itself) runs here or has a port of its own: to give it one, set_listener with name magpie, listen = magpie.free_listen and a policy, then tell the person to enter the address (magpie.proxy) in Magpie's proxy setting.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/apps")},
	{Name: "set_nickname", Description: "Give a node a display name shown in the app (empty nickname removes it). Rules and groups keep using the node name.",
		InputSchema: schema(map[string]any{"name": str("node name"), "nickname": str("display name, at most 40 characters"), "dry_run": boolean("validate only")}, "name"),
		Annotations: changes, call: post("/v1/nodes/nickname")},
	{Name: "set_node_via", Description: "Chain proxies: make a node connect through another node or group (Surge underlying-proxy, Clash dialer-proxy). Empty via removes the chain. Loops are refused.",
		InputSchema: schema(map[string]any{"name": str("node name"), "via": str("node or group to connect through; empty to connect directly"), "dry_run": boolean("validate only")}, "name"),
		Annotations: changes, call: post("/v1/nodes/via")},
	{Name: "check_network", Description: "When things feel slow: measures this computer's own connection (direct, so Wi-Fi/mobile, cable, router and broadband together) and the node in use, and says which is unstable. verdict: ok, local (check the Wi-Fi, cable or broadband; switching nodes will not help), line (switch node), offline, off.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: post("/v1/diagnose")},
	{Name: "audit_network", Description: "Read-only macOS tunnel/route/DNS observations and Linker's recovery journal. No changes or probes. Redacted by default. Findings and ownership guesses are not proof of a conflict or connectivity.", InputSchema: schema(map[string]any{"targets": strs("IP literals to inspect (max 16); no DNS lookup"), "redact": boolean("default true; false includes local network addresses")}), Annotations: readOnly, call: func(ctx context.Context, c Caller, args map[string]any) (any, error) {
		q := url.Values{}
		redact := true
		if v, ok := args["redact"]; ok {
			var valid bool
			redact, valid = v.(bool)
			if !valid {
				return nil, &api.Error{Code: api.CodeBadRequest, Message: "redact must be boolean"}
			}
		}
		q.Set("redact", strconv.FormatBool(redact))
		if v, ok := args["targets"]; ok {
			xs, ok := v.([]any)
			if !ok {
				return nil, &api.Error{Code: api.CodeBadRequest, Message: "targets must be an array"}
			}
			for _, v := range xs {
				ip, ok := v.(string)
				if !ok {
					return nil, &api.Error{Code: api.CodeBadRequest, Message: "targets must contain IP strings"}
				}
				q.Add("target", ip)
			}
		}
		var out json.RawMessage
		err := c(ctx, http.MethodGet, "/v1/net/audit?"+q.Encode(), nil, &out)
		return out, err
	}},
	{Name: "list_modules", Description: "Modules: sets of rules, hosts and per-domain DNS servers switched on and off as a whole (Surge .sgmodule or Linker YAML), applied before the user's own rules in list order. Shows each module's rules as used, what was skipped and why, and a waiting newer version (update.preview_id). Addresses are masked.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/modules")},
	{Name: "preview_module", Description: "Read a module to add, from an https url or as text, and say what it would do: rules, hosts, DNS servers, the sites it routes, which of the user's routes it would decide instead, and the parts skipped (MITM, scripts and rewrites are never taken). Changes nothing; show the user the result and call apply_module with preview_id only once they agree.",
		InputSchema: schema(map[string]any{"url": str("https address of the module"), "text": str("the module's text"), "name": str("name it (default: its own)"),
			"via": str("where rules with a policy Linker lacks go: proxy (default), auto, a country code, node:<name>, direct"), "interval": str("how often a url is checked (default 24h)")}),
		Annotations: readOnly, call: post("/v1/modules/preview")},
	{Name: "apply_module", Description: "Add a module, or use a module's newer version, as previewed (preview_module, or check_module_update / list_modules for updates). Only after the user agreed to the preview.",
		InputSchema: schema(map[string]any{"preview_id": str("from preview_module or check_module_update"), "dry_run": boolean("validate only")}, "preview_id"),
		Annotations: changes, call: post("/v1/modules/apply")},
	{Name: "check_module_update", Description: "Read a remote module's address now and say what a newer version would change (rules added and removed, hosts, DNS servers). Nothing is used until apply_module with its preview_id.",
		InputSchema: schema(map[string]any{"name": str("from list_modules")}, "name"), Annotations: readOnly, call: post("/v1/modules/update")},
	{Name: "set_module_enabled", Description: "Turn a module on or off.",
		InputSchema: schema(map[string]any{"name": str("from list_modules"), "enabled": boolean("on or off"), "dry_run": boolean("validate only")}, "name", "enabled"),
		Annotations: changes, call: func(ctx context.Context, c Caller, args map[string]any) (any, error) {
			path := "/v1/modules/disable"
			if args["enabled"] == true {
				path = "/v1/modules/enable"
			}
			delete(args, "enabled")
			return post(path)(ctx, c, args)
		}},
	{Name: "set_module", Description: "Change where a module's rules with unknown policies go (via), how often its address is checked (interval), or its place in the list (position, 0 = first, applies first).",
		InputSchema: schema(map[string]any{"name": str("from list_modules"), "via": str("proxy, auto, a country code, node:<name>, direct"), "interval": str("12h, 1d"),
			"position": map[string]any{"type": "integer"}, "dry_run": boolean("validate only")}, "name"),
		Annotations: changes, call: post("/v1/modules/set")},
	{Name: "remove_module", Description: "Remove a module and its rules.",
		InputSchema: schema(map[string]any{"name": str("from list_modules"), "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}, "name"),
		Annotations: destructive, call: ifExists(post("/v1/modules/remove"))},
	{Name: "list_temporary_rules", Description: "Temporary rules in force (made by add_rule, route_site or route_app with for or until): what each does, when it ends, its id. They sit before the user's own rules and end by themselves.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/temporary")},
	{Name: "extend_temporary_rule", Description: "Change when a temporary rule ends: for (from now) or until.",
		InputSchema: schema(map[string]any{"id": str("from list_temporary_rules"), "for": str("30m, 2h, 1d"), "until": str("RFC 3339 time"), "dry_run": boolean("validate only")}, "id"),
		Annotations: changes, call: post("/v1/temporary/extend")},
	{Name: "remove_temporary_rule", Description: "End a temporary rule now; its sites or app go the usual way again.",
		InputSchema: schema(map[string]any{"id": str("from list_temporary_rules"), "dry_run": boolean("validate only")}, "id"),
		Annotations: changes, call: post("/v1/temporary/remove")},
	{Name: "list_notifications", Description: "Recent notifications Linker showed or would show (a subscription plan expiring or running out of data, enhanced mode failing or the Helper stopping, a new version, an automatic group leaving a line that stopped answering, a network policy taking effect), and which kinds are on. since returns only newer ones (by id).",
		InputSchema: schema(map[string]any{"since": map[string]any{"type": "integer", "description": "only notifications after this id"}}), Annotations: readOnly, call: query("/v1/notifications")},
	{Name: "set_notifications", Description: "Turn kinds of notifications on or off; kinds not given keep their value. Kinds: subscription, enhanced, update, failover, network, temporary, modules, smart.",
		InputSchema: schema(map[string]any{
			"settings": map[string]any{"type": "object", "description": "kind -> true or false, e.g. {\"failover\": true}"},
			"dry_run":  boolean("validate only"),
		}, "settings"), Annotations: changes, call: patch("/v1/notifications")},
	{Name: "list_events", Description: "Recent routing decisions with reasons (speed picks with measured speeds, line switches, app route changes, reloads, moved connections). Use to explain why an app went through a line.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/events?limit=100")},
	{Name: "get_webdav", Description: "Where backups are uploaded (a WebDAV folder): on or off, address, user, whether a password and passphrase are set (never their values), public or encrypted with credentials, how many are kept, the last upload or failure.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/backups/webdav")},
	{Name: "set_webdav", Description: "Change where and how backups are uploaded; only the given fields change. Passwords and passphrases cannot be set here: the person sets them in the app or with linker webdav set --password -. A new server forgets the saved password. url must be https (http only on this computer or the local network). include_secrets needs a passphrase already set.",
		InputSchema: schema(map[string]any{
			"enabled":         boolean("upload after each scheduled backup"),
			"url":             str("the folder's address"),
			"username":        str("the WebDAV user"),
			"include_secrets": boolean("upload credentials too, encrypted with the saved passphrase"),
			"keep":            map[string]any{"type": "integer", "description": "how many of this device's backups to keep on the server, 1 to 100"},
			"via_proxy":       boolean("upload through Linker's proxy (Linker must be on)"),
			"device":          str("this computer's name in the file names"),
			"dry_run":         boolean("show the setting as it would be; change nothing"),
		}), Annotations: changes, call: patchKeys("/v1/backups/webdav", "enabled", "url", "username", "include_secrets", "keep", "via_proxy", "device", "dry_run")},
	{Name: "list_webdav_backups", Description: "The Linker backups in the WebDAV folder, from every device, newest first: name, device, time, size, whether encrypted. Preview one with preview_profile_restore (webdav_file).",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/backups/webdav/files")},
	{Name: "test_webdav", Description: "Check the WebDAV folder: make or find it, write a probe file, list and remove it.",
		InputSchema: schema(map[string]any{"dry_run": boolean("check the setting and password only; contact no server")}), Annotations: changes, call: post("/v1/backups/webdav/test")},
	{Name: "upload_webdav_backup", Description: "Upload a backup of the current configuration to the WebDAV folder now (public, or encrypted with credentials as set), then remove this device's oldest past the keep count.",
		InputSchema: schema(map[string]any{"dry_run": boolean("say what would be uploaded; upload nothing")}), Annotations: changes, call: post("/v1/backups/webdav/upload")},
	{Name: "get_auto_backup", Description: "The schedule of automatic configuration backups on this computer: on or off, interval, how many are kept, the last and next run and the last failure. The backups list with list_profile_backups (kind auto) and restore like recovery points.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/backups/schedule")},
	{Name: "set_auto_backup", Description: "Change the automatic backup schedule; only the given fields change. interval: 6h, 12h, 24h or 7d; keep: 1 to 100 (older scheduled backups are removed); only_when_changed skips a backup when nothing changed since the last.",
		InputSchema: schema(map[string]any{
			"enabled":           boolean("make scheduled backups"),
			"interval":          map[string]any{"type": "string", "enum": api.AutoBackupIntervals, "description": "how often"},
			"keep":              map[string]any{"type": "integer", "description": "how many to keep, 1 to 100"},
			"only_when_changed": boolean("skip when the configuration did not change"),
			"dry_run":           boolean("show the schedule as it would be; change nothing"),
		}), Annotations: changes, call: patch("/v1/backups/schedule")},
	{Name: "run_auto_backup", Description: "Save an automatic backup of the configuration now, changed or not.",
		InputSchema: schema(map[string]any{"dry_run": boolean("change nothing")}), Annotations: changes, call: post("/v1/backups/run")},
	{Name: "get_logs", Description: "The latest log lines from the proxy core (and the Linker Helper in enhanced mode) and from Linker itself, oldest first, with secrets masked. Use to see why a connection, a subscription update or a start failed. level: that level and above (trace, debug, info, warn, error); source: core or linker; q: only lines with this text; since: the next of an earlier answer, for new lines only. The answer's level is what Linker keeps now (settings log_level).",
		InputSchema: schema(map[string]any{
			"level":  map[string]any{"type": "string", "enum": []string{"trace", "debug", "info", "warn", "error"}, "description": "this level and above"},
			"source": map[string]any{"type": "string", "enum": []string{"core", "linker"}, "description": "core (proxy core) or linker"},
			"q":      str("only lines containing this text (any case)"),
			"since":  map[string]any{"type": "integer", "description": "only lines after this id (the next of an earlier answer)"},
			"limit":  map[string]any{"type": "integer", "description": "how many of the latest (default 200, at most 2000)"},
		}),
		Annotations: readOnly, call: query("/v1/logs", "level", "source", "q", "since", "limit")},
	{Name: "pick_fastest", Description: "Measure real download speed (about 1 MB each) through the quickest nodes and move the automatic groups (Auto, Auto <country>) to the fastest. Lowest latency is often not the fastest line. dry_run measures and says where each group would go, moving none.",
		InputSchema: schema(map[string]any{"dry_run": boolean("measure only; move no group")}), Annotations: changes, call: post("/v1/speed")},
	{Name: "route_app", Description: "Choose how one app's traffic goes. via: follow (the current line and rules), auto (fastest node), a country code like US (fastest node exiting there), node:<name> (exactly that node), proxy (the current line) or direct. Covers all of the app's processes (e.g. ChatGPT Helper). With for or until it is temporary: undone by itself (list_temporary_rules).",
		InputSchema: schema(map[string]any{"name": str("app name from list_apps"), "via": str("follow, auto, proxy, direct, a country code, or node:<name>"), "for": str("temporary: for how long (30m, 2h, 1d; up to 7d); undone by itself, without changing the user's own rules"), "until": str("temporary: until this time (RFC 3339)"), "dry_run": boolean("validate only")}, "name", "via"),
		Annotations: changes, call: post("/v1/apps/route")},
	{Name: "check_update", Description: "Is a newer Linker released? Returns the latest version, its release notes and whether this app can install it.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/update?force=1")},
	{Name: "set_enhanced_mode", Description: "Turn enhanced mode (TUN) on or off. On: a virtual network interface takes every app's traffic, including apps that ignore the system proxy (games, command-line tools, Docker), so per-app routing covers them too. It needs the Linker Helper; on macOS the app asks for the administrator password the first time.",
		InputSchema: schema(map[string]any{"enabled": boolean("on or off"), "dry_run": boolean("validate only")}, "enabled"),
		Annotations: changes, call: post("/v1/tun")},
	{Name: "list_sites", Description: "How kinds of sites (categories: ai, google, streaming, social, telegram, github, microsoft, apple, games, ads, cn), the user's own sites, subscribed rule lists and everything else are routed. Route off means no rule of its own (later rules decide).",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/sites")},
	{Name: "route_site", Description: "Set how one category, one site (and its subdomains), one rule list, or everything else (final) goes. Pass exactly one of category, domain, list, final. via: proxy (the current line), auto (fastest node), a country code like US, node:<name>, direct, reject, or off (remove the rule; not for final).",
		InputSchema: schema(map[string]any{
			"category": str("category id from list_sites"), "domain": str("site such as openai.com, or a URL"), "exact": boolean("only this exact name"),
			"list": str("rule list name"), "final": boolean("everything else"), "via": str("proxy, auto, a country code, node:<name>, direct, reject or off"),
			"for": str("temporary: for how long (30m, 2h, 1d; up to 7d); undone by itself, without changing the user's own rules"), "until": str("temporary: until this time (RFC 3339)"),
			"dry_run": boolean("validate only"),
		}, "via"), Annotations: changes, call: post("/v1/sites/route")},
	{Name: "add_rule_list", Description: "Subscribe to a remote rule list (Surge RULE-SET/DOMAIN-SET list, Clash rule-provider YAML or text, sing-box rule set). Linker downloads and checks it first, then routes matches through via (default proxy) and updates it daily.",
		InputSchema: schema(map[string]any{"url": str("list address"), "name": str("default: from the address"), "via": str("proxy, auto, a country code, node:<name>, direct, reject, or off to subscribe without adding a routing rule"), "dry_run": boolean("validate only")}, "url"),
		Annotations: changes, call: post("/v1/rulelists")},
	{Name: "list_groups", Description: "Policy groups: type (select, url-test, fallback, load-balance, smart), members, the selected member and, for automatic groups, the member in use now; smart groups add each member's score and the latest switch with its reason. Use before select_node, set_group or routing to a group.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/groups")},
	{Name: "share_node", Description: "A node's share link (ss://, vless://, hysteria2://, ...) for another client or a QR code. Secrets are placeholders (YOUR_PASSWORD, ...) unless secrets is true; set secrets only when the user explicitly asks to export the node's password or key. Snell has no share link: use export_nodes with format clash.",
		InputSchema: schema(map[string]any{"name": str("node name"), "secrets": boolean("include the password/UUID/key; only when the user explicitly asks to export secrets")}, "name"),
		Annotations: readOnly, call: func(ctx context.Context, c Caller, args map[string]any) (any, error) {
			q := url.Values{"name": {fmt.Sprint(args["name"])}}
			if args["secrets"] == true {
				q.Set("secrets", "true")
			}
			var out json.RawMessage
			err := c(ctx, http.MethodGet, "/v1/nodes/share?"+q.Encode(), nil, &out)
			return out, err
		}},
	{Name: "export_nodes", Description: "Export nodes as Clash YAML (format clash), sing-box outbounds JSON (singbox) or a base64 share-link list (links). Returns the content, skipped nodes with reasons, and which nodes came from a subscription (better to share the subscription). Secrets are placeholders unless secrets is true; set secrets only when the user explicitly asks to export passwords or keys. Subscription URLs are never exported.",
		InputSchema: schema(map[string]any{
			"format": str("clash, singbox or links"), "names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "nodes to export (default: all)"},
			"secrets": boolean("include passwords, UUIDs and keys; only when the user explicitly asks to export secrets"),
		}, "format"),
		Annotations: readOnly, call: func(ctx context.Context, c Caller, args map[string]any) (any, error) {
			path := "/v1/nodes/export"
			if args["secrets"] == true {
				path += "?secrets=true"
			}
			body := map[string]any{"format": args["format"], "names": args["names"]}
			var out json.RawMessage
			err := c(ctx, http.MethodPost, path, body, &out)
			return out, err
		}},
	{Name: "list_nodes", Description: "Nodes (proxy servers) with type, server and source (profile or subscription:<name>); secrets are masked. Names here are what select_node, route_site (node:<name>) and set_node_via take. Subscriptions can bring thousands: narrow with source, q and limit; total counts the matches and truncated says limit left some out. missing_credentials marks a node restored from a backup without its password or key: it refuses connections until the person imports its share link again.",
		InputSchema: schema(map[string]any{
			"source": str("only nodes from here: profile (added by hand) or subscription:<name>"),
			"q":      str("only nodes whose name contains this (any case), e.g. JP"),
			"limit":  map[string]any{"type": "integer", "minimum": 0, "description": "at most this many nodes (0: all)"},
		}), Annotations: readOnly, call: query("/v1/nodes")},
	{Name: "list_rules", Description: "Routing rules in match order (first match wins), with their index for update_rule, move_rule and remove_rule. Use explain_route to see which one a host hits.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/rules")},
	{Name: "check_routes", Description: "Where do common sites go now: visits them for real through Linker as it runs (rules, mode, lines in use), like an app using the system proxy, 3 small requests each, and says per site the median latency, the HTTP status (any status means reached; it says nothing of whether the service works there: check_unlock does), the rule the core matched and the group and line it left through, or why it failed. hint flags what looks wrong (china_via_line, russia_via_line, iran_via_line, blocked_direct, differs from explain_route). Sites: baidu, bilibili, google, youtube, github, chatgpt, claude. Only this computer's own path through the proxy port, not other devices' and not rules by app. Needs Linker on; run it only when the person asks.",
		InputSchema: schema(map[string]any{"sites": strs("site ids, e.g. google, chatgpt; empty = the usual ones: global and AI sites, and those of the countries the rules send directly")}),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "openWorldHint": true}, call: post("/v1/route/check")},
	{Name: "get_route_check", Description: "The last check_routes result (and the sites it knows). Checks nothing.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/route/check")},
	{Name: "explain_route", Description: "Which rule, group chain and node a request to host (optionally from an app) would use, and why. Does not send traffic.",
		InputSchema: schema(map[string]any{
			"host": str("domain or IP"), "process": str("app name or path, e.g. Cursor"), "port": map[string]any{"type": "integer"},
			"resolve":  boolean("resolve the host for IP rules"),
			"src_port": map[string]any{"type": "integer"}, "protocol": str("sniffed HTTP, HTTPS (TLS) or QUIC"),
			"network":  str("tcp or udp"),
			"listener": str("the listener the request comes in on (list_listeners); default: the main port"),
			"in_port":  map[string]any{"type": "integer", "description": "the local port the request comes in on"},
		}, "host"), Annotations: readOnly, call: post("/v1/route/explain")},
	{Name: "set_dns_host", Description: "Make a name resolve to fixed IP addresses or to another domain, like a hosts file: router.lan, *.dev.test (subdomains) or +.example.com (the domain and its subdomains). Other entries stay. Check with dns_query.",
		InputSchema: schema(map[string]any{"name": str("router.lan, *.dev.test or +.example.com"), "addresses": strs("IP addresses, or one domain"), "dry_run": boolean("validate only")}, "name", "addresses"),
		Annotations: changes, call: post("/v1/dns/hosts/set")},
	{Name: "remove_dns_host", Description: "Remove one hosts entry (get_settings lists dns_hosts); the name resolves normally again.",
		InputSchema: schema(map[string]any{"name": str("the name as listed"), "dry_run": boolean("validate only")}, "name"),
		Annotations: changes, call: post("/v1/dns/hosts/remove")},
	{Name: "dns_query", Description: "Which DNS server Linker uses for a domain (hosts, per-domain server, direct, remote or fake IP) and why; while Linker runs, also the answer and whether it is a fake IP.",
		InputSchema: schema(map[string]any{"name": str("domain to look up"), "type": str("query type, default A (AAAA, ...)")}, "name"),
		Annotations: readOnly, call: post("/v1/dns/query")},
	{Name: "test_latency", Description: "Measure latency now through nodes or groups (names, or every member of group), fastest first; failures say why. Needs Linker running. Results are kept ten minutes (get_delays). For real download speed use pick_fastest.",
		InputSchema: schema(map[string]any{"names": strs("node or group names; empty = every node"), "group": str("test every member of this group")}),
		Annotations: readOnly, call: post("/v1/test")},
	{Name: "probe_group", Description: "For one destination (host:port), time a TLS handshake (port 80: an HTTP HEAD answer) through every member of a smart (Auto) group, next to the member the group uses for it now and why: is Auto on the fastest line for that site? Needs Linker running; records nothing. Sends no app data, but the site sees a handshake from each line.",
		InputSchema: schema(map[string]any{"group": str("a smart group's name"), "dest": str("host:port, e.g. example.com:443"), "dry_run": boolean("show the members and the current pick without connecting")}, "group", "dest"),
		Annotations: readOnly, call: post("/v1/groups/probe")},
	{Name: "select_node", Description: "Make a select group use a member (node, group or DIRECT), e.g. the fastest after test_latency. Takes effect immediately, moves open connections, and is remembered.",
		InputSchema: schema(map[string]any{"group": str("group name"), "member": str("member name"), "dry_run": boolean("validate only")}, "group", "member"),
		Annotations: changes, call: post("/v1/groups/select")},
	{Name: "use_subscription", Description: "Set the current subscription: the main group and its automatic (fastest) group then pick only from that source's lines; other groups, rules and modules are unchanged. source is subscription:<name>, profile (the lines added by hand) or all. With enabled (true or false), only that one source is turned on or off and the other sources stay (the last source in use cannot be turned off). If the main group's line is no longer in use, it moves to the fastest line left. get_status shows lines_from and the sources with enabled.",
		InputSchema: schema(map[string]any{"source": str("subscription:<name>, profile or all"), "enabled": boolean("turn only this source on (true) or off (false); leave out to use only this source"), "dry_run": boolean("validate only")}, "source"),
		Annotations: changes, call: post("/v1/lines/from")},
	{Name: "set_mode", Description: "Switch outbound mode: rule (follow rules), global (everything via proxy) or direct (no proxy).",
		InputSchema: schema(map[string]any{"mode": map[string]any{"type": "string", "enum": []string{"rule", "global", "direct"}}, "dry_run": boolean("validate only")}, "mode"),
		Annotations: changes, call: post("/v1/mode")},
	{Name: "add_rule", Description: "Append a new rule TYPE,VALUE,POLICY before MATCH by default. The same complete condition updates in place, retaining its position; use move_rule to reorder. Explicit position 0 inserts a new condition after device rules. With for or until it is temporary and sits before the user's rules until it expires.",
		InputSchema: schema(map[string]any{"rule": str("TYPE,VALUE,POLICY"), "position": map[string]any{"type": "integer"}, "for": str("temporary: for how long (30m, 2h, 1d; up to 7d); undone by itself, without changing the user's own rules"), "until": str("temporary: until this time (RFC 3339)"), "dry_run": boolean("validate only")}, "rule"),
		Annotations: changes, call: post("/v1/rules/add")},
	{Name: "preview_rule_edit", Description: "Preview one add, update, move, remove or category operation without writing configuration. Reports known complete shadowing and offline example requests. Indexes refer to profile rules, never display positions of modules or overrides. A new condition defaults before MATCH; before_rule identifies a stable condition anchor. Apply only the returned preview_id; it expires when configuration, choices, modules or temporary rules change.",
		InputSchema: schema(map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"add", "update", "move", "remove", "category"}}, "rule": str("rule text for add or update"), "index": map[string]any{"type": "integer"}, "position": map[string]any{"type": "integer"}, "before_rule": str("insert before this complete rule condition"), "from": map[string]any{"type": "integer"}, "to": map[string]any{"type": "integer"}, "category": str("category ID from rule_types"), "policy": str("category policy, an existing group or node, DIRECT, REJECT or off")}, "kind"), Annotations: readOnly, call: post("/v1/rules/preview")},
	{Name: "apply_rule_edit", Description: "Apply a reviewed rule preview with a recovery point. Stale or completely shadowed additions are rejected. saved and live are distinct: apply_error can describe a saved configuration whose reload failed. undo_base also binds group choices and modules when previewing its recovery point.",
		InputSchema: schema(map[string]any{"preview_id": str("ID from preview_rule_edit"), "dry_run": boolean("validate only; retain the preview")}, "preview_id"), Annotations: changes, call: post("/v1/rules/apply")},
	{Name: "rule_types", Description: "Rule types (with what each value is and an example), and the policies (DIRECT, REJECT, groups, nodes) and rule sets a rule can name.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/rules/types")},
	{Name: "check_rule", Description: "Check a rule's syntax, policy and rule sets without saving it; ok false comes with error and suggestion. Pass index to check it as a replacement for that rule.",
		InputSchema: schema(map[string]any{"rule": str("rule text"), "index": map[string]any{"type": "integer"}}, "rule"),
		Annotations: readOnly, call: post("/v1/rules/check")},
	{Name: "update_rule", Description: "Replace the rule at index in place (the final MATCH rule can only change its policy). Device rules (exact SRC-IP-CIDR) stay first.",
		InputSchema: schema(map[string]any{"index": map[string]any{"type": "integer"}, "rule": str("new rule text"), "dry_run": boolean("validate only")}, "index", "rule"),
		Annotations: changes, call: post("/v1/rules/update")},
	{Name: "move_rule", Description: "Move the rule at index from to index to (earlier rules win). The final MATCH rule stays last.",
		InputSchema: schema(map[string]any{"from": map[string]any{"type": "integer"}, "to": map[string]any{"type": "integer"}, "dry_run": boolean("validate only")}, "from", "to"),
		Annotations: changes, call: post("/v1/rules/move")},
	{Name: "remove_rule", Description: "Remove a rule by exact text or index (from list_rules). Traffic it matched falls through to later rules; explain_route shows where it goes now.",
		InputSchema: schema(map[string]any{"rule": str("exact rule text"), "index": map[string]any{"type": "integer"}, "if_exists": boolean("nothing to remove is not an error (changed false)"), "dry_run": boolean("validate only")}),
		Annotations: destructive, call: ifExists(post("/v1/rules/remove"))},
	{Name: "import_surge_profile", Description: "Replace routing configuration from Surge .conf; automatically backs up before applying. This computer's settings (mode, test URL, DNS, listen, ...) are kept unless named in override. Preview with dry_run. Returns counts and unsupported entries without credentials.",
		InputSchema: schema(map[string]any{"conf": str("Surge configuration text"), "dry_run": boolean("validate only"), "override": strs("settings of this computer to take from the config instead of keeping them: mode, test_url, dns.direct, dns.hosts, dns.policy, dns.proxy_server, fake_ip_filter; the result lists them under settings")}, "conf"), Annotations: changes, call: post("/v1/profile/import-surge")},
	{Name: "import_clash_profile", Description: "Replace routing configuration from a Clash or mihomo YAML config; automatically backs up before applying. This computer's settings (mode, test URL, DNS, listen, ...) are kept unless named in override. Preview with dry_run. Returns counts, the proxy and group names it brings in, and dropped entries without credentials.",
		InputSchema: schema(map[string]any{"yaml": str("Clash/mihomo configuration YAML"), "dry_run": boolean("validate only"), "override": strs("settings of this computer to take from the config instead of keeping them: mode, test_url, dns.direct, dns.hosts, dns.policy, dns.proxy_server, fake_ip_filter; the result lists them under settings")}, "yaml"), Annotations: changes, call: post("/v1/profile/import-clash")},
	{Name: "get_profile", Description: "The whole configuration (profile YAML) and its revision, with node secrets and subscription URLs hidden. Use it for settings no other tool covers; check_profile validates an edited copy.",
		InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/profile")},
	{Name: "check_profile", Description: "Validate a profile YAML (as get_profile returns it; hidden secrets are filled back in from the current profile) without saving it, or the current profile when yaml is empty. Returns warnings, or an invalid error naming the problem.",
		InputSchema: schema(map[string]any{"yaml": str("profile YAML to check; empty checks the current profile")}), Annotations: readOnly, call: post("/v1/profile/check")},
	{Name: "detect_profiles", Description: "Read-only discovery of other proxy applications' configurations. Returns IDs, software, names, timestamps, counts and unavailable reasons; no paths, nodes or credentials.", InputSchema: schema(map[string]any{}), Annotations: readOnly, call: get("/v1/profile/detect")},
	{Name: "migrate_profile", Description: "Import only a configuration ID from detect_profiles. First call with dry_run=true, then apply with the returned preview_id. The source must be unchanged; the existing importer saves a recovery point before applying.", InputSchema: schema(map[string]any{"id": str("configuration ID from detect_profiles; never a path"), "dry_run": boolean("preview without writing"), "preview_id": str("required when applying; returned by dry_run"), "override": strs("settings of this computer to take from the config instead of keeping them: mode, test_url, dns.direct, dns.hosts, dns.policy, dns.proxy_server, fake_ip_filter; the result lists them under settings")}, "id"), Annotations: destructive, call: post("/v1/profile/migrate")},
	{Name: "import_nodes", Description: "Add nodes from share links (vless/vmess/ss/trojan/hy2/tuic), a base64 list, Clash YAML or sing-box JSON. New nodes join the first select group.",
		InputSchema: schema(map[string]any{"text": str("links or YAML"), "dry_run": boolean("preview only")}, "text"),
		Annotations: changes, call: post("/v1/nodes/import")},
	{Name: "start", Description: "Turn Linker on (start the proxy core), optionally setting the OS system proxy.",
		InputSchema: schema(map[string]any{"system_proxy": boolean("also point the OS proxy at Linker"), "dry_run": boolean("build and check the config only")}),
		Annotations: changes, call: post("/v1/core/start")},
	{Name: "stop", Description: "Turn Linker off and restore the OS proxy if Linker set it. Interrupts the user's traffic through Linker.",
		InputSchema: schema(map[string]any{"dry_run": boolean("say what stopping would do"), "force": boolean("stop even if the OS proxy or DNS cannot be restored first")}), Annotations: destructive, call: post("/v1/core/stop")},
	{Name: "close_connections", Description: "Close one open connection (id from list_connections) or all (all=true), so apps reconnect on the current route. Interrupts downloads and calls; only when the user wants it.",
		InputSchema: schema(map[string]any{"id": str("connection id"), "all": boolean("close every connection"), "dry_run": boolean("check the id only")}),
		Annotations: destructive, call: post("/v1/connections/close")},
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve answers MCP requests from r on w until r ends or ctx is done.
// opts are WithUploader and the like.
func Serve(ctx context.Context, r io.Reader, w io.Writer, call Caller, opts ...Option) error {
	var o serveOptions
	for _, opt := range opts {
		opt(&o)
	}
	return serve(ctx, r, w, server{
		instructions: "Linker is the user's proxy client. Read status first. Prefer explain_route before changing rules. " +
			"Use dry_run to preview changes. Do not stop Linker or close connections unless the user asked.",
		list: func() any { return tools },
		call: func(ctx context.Context, name string, args map[string]any) (any, *rpcError) {
			for _, t := range tools {
				if t.Name != name {
					continue
				}
				var out any
				var err error
				if t.upload != nil {
					out, err = t.upload(ctx, o.uploader, args)
				} else {
					out, err = t.call(ctx, call, args)
				}
				if err != nil {
					return toolError(err), nil
				}
				text, _ := json.Marshal(out)
				return textResult(string(text), false), nil
			}
			return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool %q", name)}
		},
	})
}

// ToolDef is a tool as tools/list gives it, for ServeTools.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations,omitempty"`
}

// ToolFunc runs one tool for ServeTools: the result's text and whether
// it is an error result. An error ends the call as a JSON-RPC error.
type ToolFunc func(ctx context.Context, name string, args map[string]any) (text string, isError bool, err error)

// ServeTools is Serve with another tool list and another way to run the
// tools (the assistant's propose mode: linker mcp --propose).
func ServeTools(ctx context.Context, r io.Reader, w io.Writer, instructions string, defs []ToolDef, run ToolFunc) error {
	return serve(ctx, r, w, server{
		instructions: instructions,
		list:         func() any { return defs },
		call: func(ctx context.Context, name string, args map[string]any) (any, *rpcError) {
			text, isErr, err := run(ctx, name, args)
			if err != nil {
				return toolError(err), nil
			}
			return textResult(text, isErr), nil
		},
	})
}

func textResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

type server struct {
	instructions string
	list         func() any
	call         func(ctx context.Context, name string, args map[string]any) (any, *rpcError)
}

func serve(ctx context.Context, r io.Reader, w io.Writer, srv server) error {
	in := bufio.NewScanner(r)
	in.Buffer(make([]byte, 1<<20), 32<<20)
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	send := func(resp response) {
		mu.Lock()
		defer mu.Unlock()
		_ = enc.Encode(resp)
	}
	for in.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := in.Bytes()
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			send(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		if len(req.ID) == 0 {
			continue // notification (e.g. notifications/initialized)
		}
		result, rerr := handle(ctx, req, srv)
		resp := response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}
		send(resp)
	}
	return in.Err()
}

func handle(ctx context.Context, req request, srv server) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "linker", "version": version.Version},
			"instructions":    srv.instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": srv.list()}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid params"}
		}
		if p.Arguments == nil {
			p.Arguments = map[string]any{}
		}
		return srv.call(ctx, p.Name, p.Arguments)
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
}

// toolError reports API errors as tool results so the model can act on the suggestion.
func toolError(err error) map[string]any {
	body := map[string]any{"error": "internal", "message": err.Error()}
	var ae *api.Error
	if errors.As(err, &ae) {
		body = map[string]any{"error": ae.Code, "message": ae.Message, "suggestion": ae.Suggestion, "retryable": ae.Retryable}
		if len(ae.Details) > 0 {
			body["details"] = ae.Details
		}
		if ae.ReasonCode != "" {
			body["reason_code"] = ae.ReasonCode
		}
	}
	text, _ := json.Marshal(body)
	return textResult(string(text), true)
}

// ToolNames lists the tools, for docs and tests.
func ToolNames() []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = t.Name
	}
	return out
}

// Tool is one MCP tool, for the built-in assistant (internal/assistant),
// which offers the same tools as this server.
type Tool struct{ t *tool }

// Tools returns every tool, in the order tools/list gives them.
func Tools() []Tool {
	out := make([]Tool, len(tools))
	for i := range tools {
		out[i] = Tool{&tools[i]}
	}
	return out
}

// Name, Description and InputSchema are as tools/list gives them.
func (t Tool) Name() string                { return t.t.Name }
func (t Tool) Description() string         { return t.t.Description }
func (t Tool) InputSchema() map[string]any { return t.t.InputSchema }

// ReadOnly says the tool changes nothing (readOnlyHint).
func (t Tool) ReadOnly() bool { return t.t.Annotations["readOnlyHint"] == true }

// Destructive says the tool may cut traffic or remove things (destructiveHint).
func (t Tool) Destructive() bool { return t.t.Annotations["destructiveHint"] == true }

// HasArg says the tool's schema has this argument.
func (t Tool) HasArg(name string) bool {
	props, _ := t.t.InputSchema["properties"].(map[string]any)
	_, ok := props[name]
	return ok
}

// DryRun says the tool takes dry_run.
func (t Tool) DryRun() bool { return t.HasArg("dry_run") }

// Call runs the tool with these arguments through c.
func (t Tool) Call(ctx context.Context, c Caller, args map[string]any) (any, error) {
	if args == nil {
		args = map[string]any{}
	}
	return t.t.call(ctx, c, args)
}

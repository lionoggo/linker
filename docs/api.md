# Daemon API

`linker daemon run` serves a JSON API on loopback (default `127.0.0.1:9097`). On start it writes `<home>/daemon.json` (mode 0600):

```json
{"addr": "127.0.0.1:9097", "token": "…", "pid": 1234}
```

On exit it removes that file only if it is still its own (same token): a daemon started while another one shuts down keeps its file. If the daemon dies of a panic or a fatal runtime error, the Go runtime's report also goes to `<home>/crash.log` (mode 0600; earlier reports are kept until the file passes 1 MiB), so a daemon whose stderr nobody kept still leaves a trace.

Every request needs `Authorization: Bearer <token>`. The CLI reads this file for you; other clients (the app, agents' own tools) should do the same. The file is removed when the daemon exits.

## Errors

Non-2xx responses carry:

```json
{"error": "not_found", "message": "group \"X\" has no member \"Y\"", "suggestion": "members: A, B", "retryable": false}
```

`retryable` is true only when the same call may work later without anything else changing: a
download that failed, a busy moment, an update download already under way. It is false when
something must be done first, as the suggestion says: turn Linker (the core or the daemon) on,
install the Linker Helper, free a busy port, preview again, fetch the profile again after a
revision conflict, or pick another name.

Some errors add `details`, a list of specifics: for example what still uses a group that cannot be removed.

For a named DNS configuration, a reload can fail **after** the profile
has been written. An `unavailable` error with `applied_revision` identifies
the saved revision; it is not a rejected edit. The daemon attempts to
suspend the old listeners, reports a suspension failure if one occurs,
and will not use the old core for a DNS diagnostic. Fix the reported issue
and start the core again, or restore a known-good recovery point.

A start that fails because another program holds a listen address lists
the facts in `details` (`reason: port_in_use`, `busy: …`, `setting: …`,
`free: …`) and adds them typed as `start_issue`: `{"reason": "port_in_use", "setting": "listen" | "browser_listen" | "socks_listen" | "http_listen", "listen": "127.0.0.1:7890", "free_listen": "127.0.0.1:7891"}`
(`free_listen` is a free port next to it, when one is found). `GET /v1/status` reports the same while it still applies.

A Change may carry `selected: {"group", "member"}` when it picked a line on
its own: importing lines, adding a subscription or importing a Clash or
Surge config into a main group (the first select group) that had no lines
and was on DIRECT chooses its automatic member (a url-test group) if it has
one, else the first line. A group that had lines, or a line someone chose,
is never changed; the choice is logged as a `select` event.

| `error` | HTTP | CLI exit |
|---|---|---|
| `bad_request` | 400 | 2 |
| `not_found` | 404 | 3 |
| `unauthorized` | 401 | 4 |
| `invalid` (bad profile or state) | 422 | 5 |
| `conflict` (stale revision) | 409 | 5 |
| `unavailable` (daemon or core down) | 503 | 6 |
| `unsupported` (platform) | 501 | 7 |
| `internal` | 500 | 1 |

## Changes

State-changing endpoints accept `"dry_run": true` (validate, compile and check with the core, change nothing) and return:

```json
{"dry_run": false, "applied": true, "changed": true, "revision": "d932e2d9eec2", "reloaded": true, "summary": "rule … added at 0", "warnings": []}
```

`reloaded` is true when the running core picked the change up. Select-group choices are kept across reloads.
`changed` is false when there was nothing to do: the profile, the choice or the state already was
as asked (setting the mode it has, adding a rule that is already there, choosing the member a
group already uses, stopping a stopped core); the revision then stays the same. With `dry_run` it
says whether applying would change something. Clients older than this field ignore it.
`backup_id` and `backup_at` name the recovery point saved just before the change, when it saved one
(changes to the profile through the importers, overrides and other bulk edits): what an Undo restores
with `POST /v1/profile/restore/preview` (CLI `linker profile restore --backup <id> --expect-revision <revision>`; with `"expect_revision"`: the change's `revision`, so the preview is
refused with `conflict` when the profile changed after it and an Undo would also undo later changes)
and `POST /v1/profile/restore`.

A change to the profile also lists what it touches, item by item (a dry run: what it would), as
`changes`: `[{"action", "kind", "name"}]`. `action` is `add`, `remove`, `update` or `move` (the
order of the rules); `kind` is `node`, `subscription`, `group`, `rule_list`, `rule`, `override`,
`network_policy`, `nickname`, `via`, `dns_host`, `dns_server`, `dns_policy` or `setting` (its `name` is then the
profile key: `mode`, `listen`, `dns.remote`, ...). Names only, never values, so nothing secret
shows. At most the first 100 are listed; `changes_more` counts the rest. Changes outside the
profile (choosing a line, temporary rules, modules, starting) carry none.

CLI `rule remove`, `group remove`, `node remove`, `sub remove`, `module remove` and `rulelist
remove` take `--if-exists`, and the MCP remove tools `if_exists`: a `not_found` answer then becomes
a Change with `changed: false` (exit 0), so they can be run again safely.

### Temporary rules

`POST /v1/rules/add`, `POST /v1/sites/route` and `POST /v1/apps/route` take `"for"` (a duration: `30m`, `2h`, `1d`) or `"until"` (an RFC 3339 time), from 1 minute to 7 days. The rule is then temporary: it is kept beside the profile (in Linker's state, not in `profile.yaml`), goes after the device rules and before the person's rules (the newest first), and ends by itself. The Change carries `temporary` (the rule as `GET /v1/temporary` lists it) and its summary the value `until`. A new temporary rule about the same site, category, rule list, app or rule replaces the old one. Everything else (the final rule, turning a rule off, device rules) cannot be temporary (`bad_request`). A network policy and temporary rules apply together: the policy sets the mode and the lines groups use, a temporary rule where particular sites or apps go. A temporary rule whose node or group is removed is left out (logged once) until it ends. When one ends, an event `temp.expired` is logged (notification kind `temporary`, off by default).

### Modules

A module (see [modules.md](modules.md)) is a set of rules, hosts and per-domain DNS servers laid over the profile while it is on, after the temporary rules and before the person's rules, in list order. Adding and updating go through a preview: `POST /v1/modules/preview` (or `/update` for a newer version) returns `preview_id`, and nothing changes until `POST /v1/modules/apply` with it. Module addresses are masked unless `?secrets=true`.

### Summary and reason codes

So that apps can show results in the person's language, a Change also
carries `summary_code` and `summary_args` (names to values, all strings),
saying the same as `summary`. `summary` stays English and unchanged, for the
CLI, MCP and clients that do not know a code: show it when the code is
unknown. Any summary may add `new_group` to its values (the change made that
policy group for the choice), and `selected` above adds that a group now
uses a line.

```json
{"applied": true, "summary": "rule \"DOMAIN,a.com,DIRECT\" added at 0", "summary_code": "rule.added", "summary_args": {"rule": "DOMAIN,a.com,DIRECT", "pos": "0"}}
```

Summary codes (values): `app.follow` (app), `app.route` (app, via), `conn.closed` (id), `conn.closed_all`, `core.started` (listen), `core.started_proxy` (listen; the system proxy was turned on too), `core.stopped`, `core.stopped_proxy` (the system proxy was turned off too), `device.follow` (ip), `device.route` (ip, via), `gateway.on` (interfaces), `gateway.off`, `group.selected` (group, member), `group.set` (name), `group.removed` (name), `override.set` (name), `override.removed` (name), `override.enabled` (name), `override.disabled` (name), `override.moved` (name, to), `mode.set` (mode), `netpolicy.set` (name), `netpolicy.removed` (name), `nodes.imported` (count), `nodes.removed` (count), `nodes.located`, `node.nickname` (name, nickname), `node.nickname_clear` (name), `node.via` (name, via), `node.via_direct` (name), `profile.replaced`, `profile.valid`, `profile.clash`, `profile.surge`, `restore.valid`, `restore.unchanged`, `restore.done`, `rule.added` (rule, pos), `rule.added_replacing` (rule, pos, replaced), `rule.moved` (rule, to), `rule.removed` (rule), `rule.replaced` (index, old, rule), `rule.unchanged` (index), `rulelist.added` (name, rules, kind, via), `rulelist.added_kind` (name, kind, via), `rulelist.removed` (names), `rulelist.updated`, `settings.saved`, `settings.login_on` (saved; opens at login), `settings.login_off` (saved; does not open at login), `settings.unchanged`, `site.category` (category, via), `site.category_clear` (category), `site.domain` (domain, via), `site.domain_clear` (domain), `site.list` (list, via), `site.list_off` (list), `site.final` (via), `sub.added` (name), `sub.added_nodes` (name, count), `sub.changed` (name), `sub.changed_renamed` (name, count), `sub.removed` (names), `sub.updated`, `lines.all`, `lines.manual`, `lines.manual_moved` (node), `lines.sub` (name), `lines.sub_moved` (name, node), `sysproxy.on` (addr), `sysproxy.off`, `tun.on`, `tun.off`, `tun.fallback`.

Errors that are a known problem carry `reason_code` and `reason_args`; `error`
stays the broad category that sets the HTTP status and exit code. The same
codes describe a stored failure: `GET /v1/status` has `last_error_code` and
`last_error_args` beside `last_error`, `GET /v1/subscriptions` has them for a
subscription's `last_error`, and `POST /v1/subscriptions/update` results have
`error_code` and `error_args` beside `error`.

Reason codes (values): `sub.http` (status: an HTTP status code), `sub.format`, `sub.network`, `sub.exists` (name), `core.port_busy` (addr), `sysproxy.na`, `group.in_use` (name, count; details list the references), `group.not_found` (name), `node.not_found` (name), `node.via_cycle`, `rulelist.fetch`, `rulelist.exists` (name), `core.not_running`, `profile.conflict`.

`internal/api/summary.go` lists the codes and their values; new codes may be
added, so treat an unknown one as absent.

## Endpoints

| Method and path | Body | Returns |
|---|---|---|
| `GET /v1/status[?brief=true]` | | version, core, running, mode, listen, system proxy (`system_proxy`: the OS setting, `{"enabled", "server"?, "services"?, "owned"?}`; `owned` is true while Linker set it, the OS still points at Linker's endpoint, and Linker will turn it off again; another app's proxy reads as enabled but not owned), groups (with `brief=true` each group's `members` is empty and `member_count` says how many it has, and smart-group `scores` are left out: a status that stays small with thousands of lines; CLI `linker status --brief`, MCP `status {brief}`), `nicknames`, `via` (node → node or group it connects through), last error; `tun` (enhanced mode on) and `helper` (`ready`, `outdated` when its core or RPC protocol is incompatible, `missing`, or empty where enhanced mode is not available); `helper_update` (true while a `ready` helper comes from another Linker release: it keeps working, the app offers to update it, and turning enhanced mode on updates it); `helper_setup` (`{"command", "mode"}`) where this Linker cannot install the helper itself (the CLI daemon on macOS; Linux without systemd, or without polkit in a desktop session): the command a person runs, `mode` `install` (a service) or `run` (keeps running in the foreground); `start_issue` (`{"reason", "setting", "listen", "free_listen"}`) while the last start failed on a busy listen address and that setting is unchanged; `lines_from` (the current subscription, as for `POST /v1/lines/from` without `enabled`; absent otherwise) and `sources` (`[{"id", "name"?, "lines", "enabled"}]`: the lines added by hand, id `profile`, when there are any, then each subscription, id `subscription:<name>`; `enabled` says whether the source's lines are in use, which is how several sources in use show; older daemons leave it out); `features` (`{"network_audit", "platform", "unlock", "tailscale"}`): optional parts this build and platform offer (the tunnel audit works on macOS only), which clients hide when false; `platform` is `ios` or `android` inside a phone app (the core runs in the system VPN; no system proxy, helper, LAN port or update check) and absent on a desktop; `unlock` is true on a desktop and false inside a phone app, where the `/v1/unlock` endpoints answer `unsupported`; `tailscale` is true where this build can run the built-in tailnet (profile `tailscale`; desktops built with `with_tailscale`), absent otherwise; `accent` and `accent_chosen`: the UI's accent colour (see below) |
| `POST /v1/core/start` | `{"system_proxy": bool, "dry_run"?}` | Change; a dry run builds the config and has the core check it, without starting |
| `POST /v1/core/stop` | `{"dry_run"?, "force"?}` (or no body) | Change (also restores the OS proxy if Linker set it); a dry run says so without stopping. When the OS proxy or DNS cannot be restored, a plain stop keeps the core running (the proxy still points at it) and fails; `force` stops the core anyway and the error names what was left behind (CLI `linker core stop --force`). Quitting with "Quit Anyway" and a logout or shutdown stop this way |
| `GET /v1/profile` | `?secrets=true` | `{"yaml", "revision", "secrets_hidden"?}`. Without `secrets=true`, node passwords, UUIDs and keys, and `transport.headers` values (all but `Host`) are `***`, share links (`uri:`) have their credentials as `***` (links whose credentials are encoded keep only the scheme and `#name`), and subscription URLs are `scheme://host/…`; `secrets_hidden` is then true. The revision is the saved profile's either way |
| `PUT /v1/profile` | `{"yaml", "revision"?, "dry_run"?}` | Change; `conflict` if `revision` is stale. Placeholders from a hidden GET are replaced by the saved values: node fields by node name, a link only if it is unchanged, a subscription URL by subscription name. A saved secret only goes where it went before: a node whose protocol, server, port, SNI or transport host changed, that now connects via another node or group, or whose certificate checks are now off needs its secret again, and an override's saved header values stay pinned to the servers they were saved for (see `POST /v1/overrides/set`). A placeholder with nothing saved to keep (a new or renamed node or subscription, a link edited while hidden, a node moved to another server) is refused: `invalid` with `reason_code` `profile.secret_placeholder`. `POST /v1/profile/check` merges the same way |
| `POST /v1/profile/check` | `{"yaml"?}` | Change (dry run) |
| `GET /v1/profile/compiled` | | sing-box config JSON (contains secrets) |
| `POST /v1/profile/import-surge` | `{"conf", "dry_run"?, "override"?}` | Change plus proxies/groups/rules counts and dropped entries; backs up before applying; keeps this computer's settings (mode, listeners, LAN, enhanced mode, test URL, DNS, nicknames, network policies) and lists those the config sets differently in `settings` (`[{"key", "current", "imported", "overridden"}]`); `override` names keys to take from the config instead: `mode`, `test_url`, `dns.direct`, `dns.hosts`, `dns.policy` (others are refused, `bad_request`). Also `replaces`, `overrides` (as for `import-clash`), and may pick a line (`selected`). In earlier versions supplied DNS fields replaced the current ones |
| `GET /v1/profile/detect` | — | Metadata-only local source profiles: IDs, software, names, format, modified time, node/group counts, current flag and unavailable reasons; no paths or configuration content |
| `POST /v1/profile/migrate` | `{"id", "dry_run"?, "preview_id"?, "override"?}` | Existing import result plus source metadata; dry-run returns a ten-minute preview ID, required on apply. Source changes invalidate it. Saves a recovery point before applying. `settings` and `override` as for the importers |
| `POST /v1/profile/import-clash` | `{"yaml", "dry_run"?, "override"?}` | counts, `proxy_names`, `group_names`, `dropped` items and `replaces` (`{"proxies", "groups", "rules"}`: what of the current profile it replaces; subscriptions and this computer's settings stay, with `settings` and `override` as for `import-surge` (earlier versions reset mode, enhanced mode and the test URL); `subscriptions_join` lists kept subscriptions no imported group uses, whose lines join `main_group`; `overrides` lists the profile's overrides, which are kept and applied to the imported routing, each `{"name", "scope", "enabled", "switched_off"?, "warnings"?}` with what of it no longer matches; an override that no longer fits the imported routing is switched off rather than refusing the import, `switched_off` with the reason in `warnings`). Saves a restore point first; may pick a line (`selected`) |
| `POST /v1/mode` | `{"mode": "rule\|global\|direct", "dry_run"?}` | Change; another mode is `bad_request` (earlier versions answered `invalid`) |
| `GET /v1/update[?force=1]` | | UpdateInfo: `current`, `latest`, `newer`, `notes` (the release notes), `url`, `asset` (the file this computer would install), `downloaded`, `can_install`, `checked_at`, `error`; `disabled` says why a build does not update itself (preview). While a download runs, `downloading` and `progress` (`{"done", "total"}` in bytes; `total` 0 when unknown); after a failed one, `download_error` (English) and `download_error_code` (`update.network`, `update.server`, `update.checksum`). Linker asks GitHub at most every 6 hours unless `force` |
| `POST /v1/update/download` | | UpdateInfo. Downloads this computer's file of the latest release (directly, else through Linker's proxy) and verifies it against the release's `SHA256SUMS`. The download goes on if the request is dropped; one at a time (`conflict` while one runs, and when it is cancelled) |
| `POST /v1/update/cancel` | | UpdateInfo once the download under way (if any) has stopped; its partial file is removed. A cancelled download is not a failure (no `download_error`). CLI `linker update cancel`, MCP `cancel_update` |
| `POST /v1/update/install` | | UpdateInfo. Downloads if needed, then the desktop app checks the file (on macOS: signature, Gatekeeper/notarization, bundle ID), quits, swaps itself (restoring the old copy if the swap fails) and restarts |
| `POST /v1/tun` | `{"enabled": bool, "dry_run"?}` | Change. Enhanced mode: a virtual network interface (TUN) takes every app's traffic, including apps that ignore the system proxy. The core then runs in the Linker Helper (it needs administrator rights). Turning it on installs the helper first when it does not answer or has an incompatible core or RPC protocol, and the app can install it; a compatible helper from another Linker release is updated too, and if that update fails the installed helper is used (a warning says so) (macOS asks for the administrator password; on Linux with systemd, the app and `linker daemon run` in a desktop session ask through polkit). If the core cannot start in the helper, Linker goes back to normal mode and reports the error |
| `POST /v1/helper/install` | | Status. Installs or upgrades the Linker Helper (app only; asks for the administrator password) and waits until it answers |
| `GET /v1/nodes[?secrets=true][&source=][&q=][&limit=]` | | `{nodes, total, truncated?}`: nodes with `source` (`profile` or `subscription:<name>`) and `via` when the node is chained. `added_by` names the override that added a node; `changed_by` (`[{override, fields}]`) the overrides whose patches changed it, with the field names they changed (`tls.sni`, …, `via`; never values). Both are left out for nodes no override touched. `source` keeps one source (an unknown one is `not_found`, its suggestion listing the sources), `q` keeps names containing it (any case), `limit` keeps the first that many (0: all; not a whole number: `bad_request`). `total` counts the matches before `limit`; `truncated` is true when `limit` left some out. CLI `linker node list --source --q --limit` (`--source manual` or a subscription name), MCP `list_nodes` |
| `POST /v1/nodes/import` | `{"text", "dry_run"?}` share links, base64 or Clash YAML (lines only) | `imported`, `skipped`; may pick a line (`selected`). A node the profile already has (the same server, port, protocol and credentials, whatever its name) is skipped with the reason `already in the profile as "<name>"`; when every node is such a duplicate the answer is a Change with `changed: false` (earlier versions added copies named `<name> 2`) |
| `POST /v1/nodes/remove` | `{"names": [], "dry_run"?}` | Change |
| `GET /v1/nodes/share?name=<node>[&secrets=true]` | | `{name, uri, secrets, source, warnings}`: the node's share link. Without `secrets=true` passwords, UUIDs, keys and `transport.headers` values but `Host` are placeholders (`YOUR_PASSWORD`, `YOUR_UUID`, `YOUR_HEADER_VALUE`, ...). `warnings` lists settings a link cannot carry and notes nodes from a subscription. Snell has no share link: `unsupported` |
| `POST /v1/nodes/export[?secrets=true]` | `{"format": "clash"\|"singbox"\|"links", "names"?}` (default: every node) | `{format, filename, content, secrets, nodes, skipped: [{name, reason, code}], from_subscription: [{name, subscription}], warnings}`. `clash`: a `proxies:` list (subscription nodes carry a comment); `singbox`: `{"outbounds", "endpoints"}`; `links`: base64 of one share link per line. Secrets follow the same `?secrets=true` rule; subscription URLs are never exported. `code` is `no-link`, `no-clash` or `unsupported` |
| `GET /v1/groups` | | `[{"name", "type", "strategy"?, "members", "selected", "now", "unhealthy"?, "scores"?, "last_switch"?, "site_moves"?, "country"?, "picked"?}]`; `country` is the profile's country for a group of every line exiting there, `picked` is true when the members are listed by hand and nothing else is set (no `use`, `filter`, `country`, `include_all`, `pick`, `strategy`, `url`, `interval`, `tolerance` or `timeout`), with `proxies` the members as the profile lists them, so a client may rewrite the group as `{name, type, proxies}` losing nothing; `type` is `select`, `url-test`, `fallback`, `load-balance` (with `strategy` `round-robin` or `consistent-hashing`; `selected` is the member the latest connection went to) or `smart`. For `fallback`, `selected` is the member in use and `unhealthy` maps members that are down to the reason (`health check failed: …` or `3 connection failures in a row: …`). For `smart`, `selected` is the member in use, `scores` maps each member to `{"score" (0–100), "success_rate", "latency_ms"?, "samples", "few"?, "down"?, "down_reason"?, "failures"?}`: `success_rate` (0–1) is the share of recent results that worked as it is, newer ones weighing more (the score uses a smoothed rate, not this one); `latency_ms` the average time of the results that worked, absent when none did (failures never count toward it); `samples` the results kept (0: not tested yet); `few` true when there are too few recent results (less than about 3) for `success_rate` to mean much, so apps say "just started" instead of a percentage; `down_reason` why a member that is `down` is down, `failures` (`failures` real connections in a row failed) or `check` (its latest health check failed); `failures` the real connection failures in a row, and `last_switch` is `{"from", "to", "reason", "failover"?, "at"}` (`from` is empty for a smart group's first choice, made when a member first tests good or first connects; until then `selected` and `now` are empty, and a select group over it has an empty `now`); `site_moves` (smart groups) is how many sites moved to a line faster for them in the last hour: a count, never which sites; `reason` names members and numbers only, e.g. "JP 85 (99% success, 110 ms) scores better than HK 70 (90% success, 160 ms)" or "HK is down (3 connection failures in a row); JP 85 (…)". Scores carry numbers only, never addresses |
| `POST /v1/groups/select` | `{"group", "member", "dry_run"?}` | Change; a dry run checks the group and member |
| `GET /v1/performance` | | what Linker's own processes use: `memory` (total bytes), `at`, and `processes`: this one (`role` `linker`: the app, or the daemon the CLI runs) and, while enhanced mode runs the core there, the Linker Helper (`helper`). Each has `pid`, `memory` (`memory_source` `os`: the memory footprint Activity Monitor shows on macOS, the working set on Windows, the resident set on Linux; `go`: what the Go runtime holds, where the OS does not say, as on iOS), `go_memory`, `go_heap`, `goroutines`, `started`, and `cpu_percent`: the share of one processor used since the previous request a second or more before (above 100 when several were busy; absent on the first request, and repeated for requests less than a second apart). A helper too old to measure itself is `{"role": "helper", "unreported": true}` until it is updated; one not answering is left out. The web view the app draws its window with is the operating system's and is not counted. `alert` (absent when nothing looks wrong): `{"kind", "since", "from"?}`, kind `high` (all processes together above 1 GB for half a minute) or `growing` (over the last half hour, the lowest memory of its last 10 minutes is above the highest of its first 10, by 64 MB and half again; `from` is where it began; the half hour starts 2 minutes after the latest core start at the earliest, since a start loads lists). Raising one logs the event `perf.memory_high` (memory) or `perf.memory_growing` (from, to, minutes), notification kind `performance` (on by default). Once up, an alert stays until memory is clearly back, so memory hovering at the line does not raise it again and again: `high` until a sample is below 90% of 1 GB, `growing` until a sample is at or below the highest of the first 10 minutes. `core_starts`: the latest 20 starts of the proxy core, oldest first, `{"at", "took_ms", "reload"?, "enhanced"?, "failed"?}`: `reload` when it replaced a running core (open connections ended; `took_ms` is about how long connections were cut), `enhanced` when the Linker Helper ran it. With `?history=true`, `history`: `[{"at", "memory"}]`, sampled every 10 seconds over the last hour (the daemon samples; the phone apps do not). CLI `linker performance show [--history]` (`perf show`), MCP `get_performance` (`history`) |
| `GET /v1/connections` | | open connections: `id`, host, app, rule and route (`chain`), newest first |
| `POST /v1/connections/close` | `{"id"}` or `{"all": true}`, `"dry_run"?` | Change; apps reconnect on the current route. A dry run checks that the connection is open; an unknown `id` is `not_found`. CLI `linker conn close`, MCP `close_connections` |
| `POST /v1/lines/from` | `{"source", "enabled"?, "dry_run"?}` | Change. Which sources the main group and its automatic groups take lines from ([sources in use](profile.md#sources-in-use)). Without `enabled` (the original form): the current subscription, only the lines of `source` (`subscription:<name>`, `profile` for the lines added by hand; empty or `all` for every line), kept as the profile's `lines_from` and clearing `lines_off`. With `enabled` (`true` or `false`): turn only that source on or off and keep the others, kept as `lines_off` (a `lines_from` is turned into the equivalent `lines_off`); `source` must name one source, and turning off the last source in use is `invalid`. When the main group's line is no longer in use it moves to the fastest line left (`lines.manual_moved` / `lines.sub_moved`, or `lines.manual_off_moved` / `lines.sub_off_moved`, with `node`). Other summaries: `lines.all`, `lines.manual`, `lines.sub`, `lines.manual_on`, `lines.manual_off`, `lines.sub_on`, `lines.sub_off`. `not_found` for an unknown source. CLI `linker sub use --name <name|manual|all> [--on|--off]` |
| `POST /v1/groups/set` | `{"group": {"name", "type", "proxies"?, "use"?, "filter"?, "include_all"?, "country"?, "strategy"?, "url"?, "interval"?, "timeout"?}, "dry_run"?}`; `type` select, url-test, fallback, load-balance or smart (`strategy` round-robin or consistent-hashing; `timeout` in ms for fallback and smart) | Change. Adds the group or replaces the one with this name (fields left out are cleared); the profile checks apply (members must exist, no loops). Saves a recovery point first. Names starting with `App: ` are Linker's per-app groups |
| `POST /v1/groups/probe` | `{"group", "dest", "dry_run"?}` | For one destination (`host:port`), the time to reach it through every member of a smart group, next to the member the group uses for it now. Answers `group`, `dest`, `key` (what the group scores the destination by: a registrable domain, the full name for wildcard DNS such as sslip.io, or an IP prefix), `kind` (`tls`: a handshake, the certificate checked when `dest` has a name; `http` for port 80: the first byte of a HEAD answer), `pick` and `pick_reason` (the member the next connection starts on, and why; `pick` empty while the group has no member), `fastest`, and `members` (fastest first, then the failures: `member`, `ms` or `error`, `score` for the destination, `down`). Up to 8 members at a time, each within the group's timeout. No app data is sent and nothing is recorded, but the site sees a handshake from each line. `dry_run` dials nothing: `members` with scores only. `not_found`: no such group; `bad_request`: not a smart group, or `dest` is not `host:port`; `unavailable`: Linker is not running |
| `POST /v1/groups/remove` | `{"name", "dry_run"?}` | Change; `invalid` with `details` listing what still uses the group (other groups, `via` chains, rules, the global policy, network policies). Saves a recovery point first |
| `GET /v1/overrides` | `?secrets=true` | `{"overrides": [{...override, "active", "warnings"?}], "patch_fields"}`: the profile's [overrides](profile.md#overrides) in order (applied first to last), each as written plus `active` (on, and its subscription exists) and `warnings` (`[{"override", "code", "text", "node"?}]`: `override.no_match`, `override.scope_missing`, `override.field_unsupported`, `override.insecure` for certificate checks turned off, `override.name_taken`, `override.header_skipped`, `override.via_plaintext` when a patch sends a SOCKS node, or an HTTP node without TLS, that has a username or password via another node: the credentials go through it unencrypted). `patch_fields` are the node fields a patch may set. Without `secrets=true`, secrets of nodes an override adds and `transport.headers` values are `***`. Inside a phone app (linkerkit `Call`) overrides apply as on a desktop; the iOS and Android apps show this list, and the rules `GET /v1/rules` reports in `overrides` and `removed_by`, read-only and without `secrets=true`. Overrides are edited on a desktop |
| `POST /v1/overrides/set` | `{"override": {"name", "scope"?, "enabled"?, "nodes"? (`remove`, `patch`, `add`, `via`), "groups"?, "rules"?}, "dry_run"?, "expect_revision"?}`, or `{"yaml", "dry_run"?}`: the override as written in the profile (YAML or JSON, unknown keys refused), read and checked by the daemon instead of `override` (the app's YAML editor) | `Change` (`override.set`) plus `diff` (`expect_revision`, on this and the other override changes: the `revision` the dry run reported; the change is refused with `conflict` if the profile changed since, so what is applied is what was previewed): `nodes` (`added`, `removed`, `changed: [{name, field, from, to}]`, chains as field `via`), `groups` (`added`, `removed`, `members: [{group, added, removed, order_from?, order_to?}]`; a new group lists its members as `added`, and `order_from`/`order_to` are the whole member list when the members kept change order), `rules` (`added: [{line, at}]`, `removed`, `moved: [{line, from, to}]`: the fewest kept rules whose order changed), `insecure` (nodes whose certificate checks the change turns off: show it as a security change) and `warnings`. Adds the override or replaces the one with this name in place; `scope` defaults to `all`. Placeholders (`***`) from a listing without secrets keep the saved values (nodes by name, headers by patch `match` and header name) only while they go to the same place: an added node whose protocol, server, port, SNI or transport host changed, that now connects via another node or group, or whose certificate checks are now off is refused like one with nothing saved (`profile.secret_placeholder`). A patch with `transport.headers` is pinned to servers (`servers`, set by Linker, never taken from the request): when the values are given, the servers of the nodes it matches then; when they are kept from placeholders, the servers they were saved for. A node that matches later (an import, a subscription update) on another server does not get the headers and is reported with `override.header_skipped` naming the node; give the values again to include it. When the profile as saved does not resolve, the diff is empty and `warnings` has `override.no_diff`. The diff never holds secrets or header values. With `yaml`, the result also has `override`: the override as read, secrets `***`. Saves a recovery point first; invalid overrides are refused naming the override (`override.invalid`, `override.too_large`, `override.main_group`, `override.group_exists`) |
| `POST /v1/overrides/enable` | `{"name", "enabled", "dry_run"?, "expect_revision"?}` | `Change` (`override.enabled` / `override.disabled`) plus `diff` |
| `POST /v1/overrides/move` | `{"name", "to", "dry_run"?, "expect_revision"?}` | `Change` (`override.moved`) plus `diff`: puts the override at position `to` (0 first); the diff lists the rules that change position under `rules.moved`. MCP `move_override` |
| `POST /v1/overrides/import-cvr` | `{"yaml", "kind"?, "name"?, "scope"?, "dry_run"?, "expect_revision"?}`; `kind` rules, proxies, groups or merge (empty: told from the file); `name` defaults to `cvr` | `Change` (`override.set`) plus `diff` as for set, `override` (as made, secrets `***`), `rule_sets` (rule lists added for the rules it adds) and `skipped: [{item, reason}]`. Turns a Clash Verge Rev override file into one override, replacing one with the same name ([profile.md](profile.md#importing-clash-verge-rev-overrides)); `diff.insecure` lists nodes with `skip-cert-verify`. `bad_request` for a Script or a file with nothing to import, `invalid` with `override.too_large` over 1 MB. CLI `linker override import-cvr`, MCP `import_cvr_override` |
| `POST /v1/overrides/remove` | `{"name", "dry_run"?, "expect_revision"?}` | `Change` (`override.removed`) plus `diff`; `not_found` when there is no such override |
| `POST /v1/test` | `{"names"?, "group"?, "url"?, "timeout_ms"?}` | delays, fastest first, failures last. A failure has `error` (the core's message) and `error_code`: `delay.timeout`, `delay.refused`, `delay.dns`, `delay.tls`, `delay.closed` or `delay.failed` |
| `GET /v1/delays?max_age=` | | `{"delays": {name: {"ms"?, "error"?, "error_code"?, "at"}}}`: the last latency test (`POST /v1/test`) of each node or group. `max_age` is in seconds, default 600 (the last ten minutes, what the menu bar shows); `0` returns every result kept. Linker keeps the last result per node or group in `delays.json` (0600) across restarts, at most 2000, and drops results for nodes no longer in the profile or a subscription when it next tests. CLI `linker node delays --max-age 0`, MCP `get_delays` |
| `GET /v1/apps` | | apps that used the network recently, one row per app: `name`, `path`, `match` and `matches` (every process name it runs as, e.g. `ChatGPT` and `ChatGPT Helper`; a per-app choice needs a `PROCESS-NAME` rule for each), `last_host`, `via`, `rule`, `route`, `routes` (open connections by where they go: `via`, `count`, a few `hosts`), and `background` for command-line tools and system services (the app hides those by default). Sorted by name, so the order stays put |
| `POST /v1/check` | `{"sites"?}` | whether common sites open through Linker right now |
| `GET /v1/events?limit=N` | | recent routing decisions with reasons, oldest first: `kind` (start, stop, reload, select, route, speed) and `text`, e.g. "Auto → la (fastest download, 866 KB/s); moved 3 open connections". Events worth telling people about also have `code` and `args`: `sub.expired` (name, date), `sub.exhausted` (name), `sub.expiring` (name, date), `sub.low` (name), `group.failover` (group, from, to), `group.smart` (group, from, to, reason: a smart group moved to a member that scores better), `update.available` (version, current), `tun.failed` (error), `helper.lost`, `netpolicy.applied` (name), `temp.expired` (subject), `module.update` (name), `backup.failed` (count: scheduled backups that failed in a row; once per run of failures). Kept in memory (last 300) |
| `GET /v1/diagnostics` | query: `format` (`json`, the default, or `zip`) | a report for support with no secret in it: `version`, `core`, `core_version`, `os`, `arch`, `go_version`, `platform`, `running`, `mode`, `tun`, `system_proxy`, `helper`; `settings` (`listen`, `browser_listen`, `socks_listen`, `http_listen`, `allow_lan`, `web_password`: whether a LAN web UI password is set, `test_url` and DNS servers with any URL path masked, `dns_hosts` and `dns_policy` as counts, `log_level`); `profile` (`nodes` as name, type and source; `groups` as name, type and member count; `subscriptions` as name, node count, update time and last error, no URL; `rule_sets` and `modules` by name; `rules` as a count); `last_error`, `last_error_code`, `start_issue`, `warnings`, `last_diagnosis` (the last `POST /v1/diagnose` since the daemon started); the recent `notifications`, the last 100 `events` and the last 500 `logs`; `unlock` (service checks in counts only: `list` `builtin` or `downloaded`, `services`, `lines` and `results` kept, `rate_limited` and `errors` among them, `last_check`; never a line, a region or a per-line result; absent in the phone apps); `tailnet` (the built-in tailnet, when the profile has one, in counts and states only: `control` `tailscale` or `custom`, `state`, `joined`, `key_saved`, `peers`, `peers_online`, `exit_node` (one is chosen), `exit_node_from`, `exit_node_in_use`, `exit_node_error_code`, `accept_routes`, `advertise_routes` and `allow_local_ports` as counts, `advertise_exit_node`, `external_client` (a Tailscale app runs too); never an address, a device name, a login page or a key). Free text passes through the same masking as `GET /v1/logs`. `format=zip` answers `application/zip` with `diagnostics.json` and `logs.txt`. `linker diag export` writes either (mode 0600; on Windows, where file modes do not apply, the folder's permissions), replacing a file of that name, and refuses a name that ends in neither `.zip` nor `.json`. In the report, besides the log's masking, every node's server address (with or without its port) becomes `server#N`, and an encrypted DNS server's account ID label (NextDNS `tls://<id>.dns.nextdns.io`) becomes `***`. Unknown `format`: `bad_request` |
| `GET /v1/logs` | query: `level` (`trace`, `debug`, `info`, `warn`, `error`: that level and above), `source` (`core` or `linker`), `q` (text, any case), `since` (the `next` of an earlier answer), `limit` (default 200, at most 2000); `follow=true` streams | `{logs: [{id, time, level, source, text}], next, level, boot}`: the latest lines, oldest first, from the core (sing-box; the Linker Helper's too in enhanced mode) and from Linker itself; `level` is the one the buffer keeps now; `boot` changes when the daemon restarts (lines are numbered from 1 again: start over with `since=0`, and a `since` beyond the last line reads every line). Linker keeps the last 2000 lines (at most 1 MB) in memory. Secrets are masked as lines come in, so no answer, copy or export holds them: node passwords, UUIDs and keys, share links' user part, subscription URLs and their tokens, and the path and query of any URL (`https://host/…`). With `follow=true` the answer is `application/x-ndjson`: one entry per line, new ones as they come, until the client goes away. Unknown `level` or `source`, or a bad `since`/`limit`: `bad_request`. `linker log list` and `linker log tail` (which asks again with `since` every second rather than using `follow=true`) and the MCP tool `get_logs` read it. |
| `GET /v1/temporary` | | `{"rules": [{"id", "subject", "code", "args", "text", "via", "rules", "created", "expires", "switches_live", "fallback"?}]}`: temporary rules in force, the soonest to end first. `code`/`args`/`text` say what each does (a summary, as the Change that made it). `switches_live`: when it ends, its sites switch to `fallback` (where they went before) without restarting other connections; otherwise the core reloads, and those ending within 30 s end with it |
| `POST /v1/temporary/extend` | `{"id", "for"? \| "until"?, "dry_run"?}` | Change; the rule's new end (`for` from now). No reload |
| `POST /v1/temporary/remove` | `{"id", "dry_run"?}` | Change; ends it now, the way it would end by itself |
| `GET /v1/modules?secrets=` | | `{"modules": [{"name", "description"?, "source", "remote", "interval"?, "enabled", "via", "rules", "hosts", "dns_policy", "skipped"?, "left_out"?, "added", "updated", "checked"?, "last_error"?, "update"?}]}` in the order they apply. `source` is `text` or the https address (masked); `rules` are as used, unknown policies mapped to `via`; `left_out` are rules not used now (a rule list that is not subscribed); `skipped` (`section`, `line` or `lines`, `code`, `key`?, `reason`; `code` is one of `profile.SkipReasons`, `reason` its English text) what the module had that Linker does not take; `update` a waiting newer version (a preview) |
| `POST /v1/modules/preview` | `{"url"? \| "text"?, "name"?, "via"?, "interval"?}` | a preview: `{"preview_id", "kind": "add", "name", "description"?, "expires", "rules", "hosts", "dns_policy", "sites", "sites_more"?, "overrides"?, "skipped"?}`. `sites` are what its rules route (domains, `*keyword*`, `geosite:x`, `list:x`; up to 30), `overrides` the person's own routes (a domain, `category:<id>`, `list:<name>`) it would decide instead. Changes nothing. `url` is https only, at most 1 MB, no redirect to http; at most 5000 rules. Errors: `reason_code` `module.fetch` or `module.invalid`; `conflict` if the name is taken |
| `POST /v1/modules/apply` | `{"preview_id", "dry_run"?}` | Change (`module.added` or `module.updated`); adds the previewed module (on), or uses the waiting newer version (`u-…` ids). Add previews last a day |
| `POST /v1/modules/update` | `{"name", "dry_run"?}` | reads the module's address now. A preview with `kind` `update` and the differences: `rules_added`, `rules_removed`, `hosts_changed`, `dns_changed`; `unchanged` when there is no newer version (no `preview_id`). The newer version waits (shown in `GET /v1/modules`) until applied; the first time a version is found, event `module.update` |
| `POST /v1/modules/enable`, `/disable` | `{"name", "dry_run"?}` | Change |
| `POST /v1/modules/set` | `{"name", "via"?, "interval"?, "position"?, "dry_run"?}` | Change; `position` 0 is first (applies first) |
| `POST /v1/modules/remove` | `{"name", "dry_run"?}` | Change |
| `GET /v1/notifications?since=ID` | | `{"settings": {kind: bool}, "recent": [{"id", "time", "category", "code", "args", "text", "page"}]}`: the notifications made from coded events, oldest first, newer than `since`; `text` is English, `page` the app page that shows more (`whats-new`: Settings with the new version's release notes open). Kinds: `subscription`, `enhanced`, `update`, `modules`, `backup`, `tailnet` (a file arrived over the built-in tailnet with Taildrop, or the tailnet waits for a login), `performance` (Linker's memory above 1 GB or rising for half an hour) (on by default), `failover`, `network`, `temporary`, `smart` (off by default). The same thing is notified at most once an hour. Texts carry names, never addresses or secrets. Kept in memory (last 50); the switches are kept |
| `PATCH /v1/notifications` | `{"settings": {kind: bool}, "dry_run"?}` | the same as GET with every kind; kinds not given keep their value; `bad_request` for an unknown kind |
| `GET /v1/requests` | query: `app`, `host`, `via` (`direct`, `proxy`, `reject`), `state` (`active`, `closed`, `failed`), `q`, `limit` (default 200, at most 1000) | request history, newest first: open connections (`active`) and the last 1000 closed ones, each with `host`, `dest_ip`, `dest_port`, `process`, `app` (display name), `rule`, `chain` (group → node), `via`, `upload`, `download`, `start` and `end`. `layer` says where the matched rule comes from, as in route explain: `override:<name>`, `module:<name>` or a temporary rule's id; it is left out for the profile's own rules and the final rule. An open connection gets it from the running configuration; a closed one keeps the layer it had when the daemon recorded it (within about two seconds of closing), so a later configuration does not relabel it. A connection the core could not open (the node refused it, its TLS handshake failed, …) has `error_code` (`conn.timeout`, `conn.refused`, `conn.dns`, `conn.tls`, `conn.closed`, `conn.unreachable` or `conn.failed`) and `error`, the node and the kind of failure in English (`jp-01: connection refused`), never an address or a secret. A direct connection to a name has `dest_ip`, the address it reached. `total` counts matches before `limit`. Kept in memory by the daemon, so it survives core restarts and switching enhanced mode; `app`/`host` match substrings, `q` searches host, app, rule and route |
| `GET /v1/stats?days=N` | | data used, counted by the daemon from every connection: `days` (the last N days, local time, default 30, at most 90) and `months` (every month still kept), oldest first, each `{date, up, down, apps, vias}` where `apps` and `vias` (the line: a node name, `DIRECT` or `REJECT`) are `{name, up, down}`, largest first; connections without a known program count under app `Other`. Kept per day in `stats.json` in the home directory (saved every minute and when the daemon stops) for 90 days |
| `GET /v1/stats/series?by=&range=&top=` | | data used over time by one dimension: `by` is `app` (program), `line` (a node, `DIRECT` or `REJECT`) or `device` (other devices using Linker over the LAN; `label` is the name the Devices page shows); `range` is `today` (24 hourly `buckets`, `2006-01-02T15`), `7d` or `30d` (daily, `2006-01-02`); `top` (default 10, up to 50). Returns `{by, range, buckets, total: [{up, down}], up, down, items: [{name, label?, up, down, series: [{up, down}], other?}]}`, largest first; the rest, and names past the stored limits, are one item `Other` (`other: true`), last. Hourly detail is kept for today and yesterday; each day keeps at most 100 names per dimension and each hour 50 (more count under `Other`). CLI `linker stats series`; MCP `get_usage_series` |
| `GET /v1/network` | | the network this computer is on: `network` (`interface`, `type` wifi/ethernet/other, `addrs`, `gateway`, `router_mac`, `ssid`, `ssid_hidden` when the OS hides the Wi-Fi name), `known` (read yet), `policies` (the profile's `network_policies`), and `policy`, `mode`, `select`: the matching policy and what it still sets on top of the person's own settings (a choice made by hand on this network removes it). `status` also reports the matching `network_policy`, and its `mode` is the mode in force |
| `POST /v1/network/policies` | `{"policy": {"name", "match": {"router"?, "gateway"?, "cidr"?, "ssid"?, "type"?}, "mode"?, "select"?}, "here"?, "dry_run"?}` or `{"remove": name, "dry_run"?}` | Change. Adds or replaces a network policy by name, or removes one. `here` adds the current network's router MAC (else its gateway IP) to the match. See [network policies](profile.md#network-policies) |
| `GET /v1/speed` | | last speed results: `groups` (speed-picked group → node in use) and `speeds` (node → `bps`, `ms`, `checked_at`, `error`) |
| `POST /v1/speed` | `{"dry_run"?}` | measure now: latency of every member of each speed-picked group, then download about 1 MB through the quickest few, and select the fastest; runs by itself after start/reload and hourly. With `dry_run` it measures the same way and answers `{groups, speeds, dry_run: true}`: where each group would go, moving none |
| `POST /v1/diagnose` | | is it this computer's network or the node? Dials public DNS servers directly (10 samples) and tests the node in use (6 samples); `verdict`: `ok`, `local` (the direct test is bad, which Wi-Fi, the cable, the router or the broadband can cause: switching nodes will not help), `line` (node unstable), `offline`, `off` (Linker off, network only); `local` and `line` carry `avg_ms`, `jitter_ms`, `lost`/`samples`, `bad`. Takes a few seconds |
| `POST /v1/nodes/nickname` | `{"name", "nickname", "dry_run"?}` empty nickname removes it | Change; saved in the profile (`nicknames`), shown in `GET /v1/status` as `nicknames`; the core is not reloaded |
| `POST /v1/nodes/via` | `{"name", "via", "dry_run"?}` node or group to connect through; empty removes the chain | Change; saved in the profile (`via`). Loops through group members and other chains, `DIRECT`, `REJECT` and unknown names are refused (`invalid`). The core reloads |
| `POST /v1/apps/route` | `{"name", "via", "matches"?, "dry_run"?}` `via`: `follow`, `auto`, `proxy`, `direct`, a country code, or `node:<name>` for one node | Change. The app routes through its own select group `App: <name>` (DIRECT, the main group, the automatic groups and every node; one `PROCESS-NAME` rule per process name points at it), so changing between those later just switches the group's member: no reload, other apps' connections untouched. The first choice, going back to `follow`, and a country that needs a new `Auto <CC>` group (speed-picked, see `/v1/speed`) change the profile and reload once. The app's own open connections are closed so they reconnect on the new route; `GET /v1/apps` reports the choice as `route` |
| `GET /v1/sites` | | routing in plain terms: `categories` (built-in kinds of sites: `ai`, `google`, `streaming`, `social`, `telegram`, `github`, `microsoft`, `apple`, `games`, `ads`, `cn`, each with the rule lines it writes), `sites` (your `DOMAIN-SUFFIX`/`DOMAIN` rules), `lists` (subscribed rule lists with `kind`, `rules`, `updated_at`, `error`) and `final` (the `MATCH` rule). `overridden_by` names the enabled module whose rules decide a site, category or list first. Each has `route`: `off` (no rule of its own), `proxy` (the main group), `auto`, a country code, `node:<name>`, `direct`, `reject` or `custom` (rules Linker did not write, or that disagree), and `policy` |
| `POST /v1/sites/route` | `{"category"\|"domain"\|"list"\|"final": true, "exact"?, "via", "dry_run"?}` `via`: `off` (remove the rule; not for `final`), `proxy`, `auto`, a country code, `node:<name>`, `direct`, `reject` | Change. Rules keep this order: apps' `PROCESS-NAME` rules, your sites (subdomains included unless `exact`), rule lists, categories (ad blocking first, mainland sites last), then `MATCH`. A category or site already in the rules is rewritten in place. A domain may be a pasted URL |
| `POST /v1/rulelists` | `{"url", "name"?, "via"? (default proxy), "interval"? (default 24h), "dry_run"?}` | Change. Linker downloads the list first (directly, else through its own proxy) and refuses what it cannot read. It reads Surge `RULE-SET` lists and `DOMAIN-SET` lists, Clash rule-providers (YAML `payload:` or text) and sing-box rule sets (`.json`, `.srs`); entries it cannot express (`USER-AGENT`, `URL-REGEX`, `AND`, ...) are counted as `skipped`. The converted copy lives under `rulesets/` in Linker's home, the core loads it from there and picks up updates without a reload |
| `POST /v1/rulelists/update` | `{"names"?}` | per list: `kind`, `rules`, `skipped`, `changed`, `error`. With no names, includes implicit IP-ASN subscriptions (cached by the same daily updater). Failed downloads preserve the previous data. Changed lists frozen for named DNS revalidate and reload the core as with `/v1/rulesets/update` |
| `GET /v1/rulesets` | | `{"rule_sets": [{"name", "kind", "source", "loaded", "format"?, "updated_at"?, "tried_at"?, "bytes"?, "rules"?, "error"?, "interval"}]}`: every rule set Linker downloads. `kind` is `list` (the profile's rule lists), `asn` (the IP-ASN data a rule uses; `name` is `AS<number>`) or `geoip` / `geosite` (the GeoIP and GeoSite data the rules use; `name` is `geoip-cn`, `geosite-apple`). `source` is only where the address points, `scheme://host/…`: a path, even a file name, may hold a token. `loaded` is what the core uses: `local` (Linker's copy, reloaded in place when it changes), `core` (the core downloads it itself: a geo set Linker has no copy of in use yet) or `waiting` (a list not downloaded yet; it matches nothing). `rules` is a converted list's count (a `.srs` fetched as it is has none); `error` is the last update's failure, with the copy from before still in use. Before the core first starts, a list with a copy reads `local` |
| `POST /v1/rulesets/update` | `{"names"?, "dry_run"?}` | `{"results": [{"name", "changed"?, "bytes"?, "rules"?, "error"?}], "reload", "reload_reason"?, "reload_for"?, "dry_run"?}`. Downloads now (all when no names), direct first, then through Linker's proxy. An explicit `geosite-<category>` can be prefetched before it is in use. A download replaces the copy only if it checks out: at most 32 MB, a list Linker reads, and for geo data a whole sing-box binary rule set (read through as the core would). Otherwise the previous copy stays and `error` says why. `reload` is `none` when the core reads changes in place or is stopped; `reloaded` means the core had to restart (open connections end; `reload_for` lists the sets), and on a dry run `would_reload`. Background updates do not reload for an ordinary geo set's first copy. Sets used before or in a named DNS policy are checked and held fixed for each core start; changed contents require revalidation and reload, including during background updates. If the new data cannot be activated, Linker reports the error and attempts to suspend the stale listeners. Redirects from HTTPS to plain HTTP are refused. One update runs at a time (including `POST /v1/rulelists/update`); copies are synced and renamed into place. `404` for an unknown name |
| `POST /v1/rulelists/remove` | `{"names", "dry_run"?}` | Change; drops the lists, their `RULE-SET` rules and files |
| `GET /v1/apps/icon?path=<exe>` | | PNG icon of a recently seen app (from its .app bundle or .exe); `not_found` for programs without one |
| `GET /v1/regions` | | measured exit regions by node name (see below) |
| `POST /v1/regions/locate` | `{"names"?, "force"?}` empty names = every node; `force` re-checks results younger than 24 h | regions by node name; needs Linker on |
| `GET /v1/unlock` | | service checks (see below): `targets` (`[{"id", "name", "category"}]`, category `streaming`, `ai` or `other`), `list` (`{"source", "updated"?}`: `builtin`, or the address the list was downloaded from, down to its host unless it is Linker's own), `results` (`{line: {service: {"status", "region"?, "checked_at", "error"?}}}`; lines that are gone or now go to another server are left out), `running` while a check runs. Checks nothing. `unsupported` in the phone apps. Reading it also drops kept results of lines that are gone or whose destination changed (and saves `unlock.json` if so) |
| `POST /v1/unlock/check` | `{"nodes"?, "group"?, "targets"?, "force"?, "dry_run"?}`: `nodes`, or `group`'s lines (nested groups followed), else every line; `targets` (service ids) default to all; `dry_run` asks nothing and answers `pending` (`{line: [service]}`: what would be asked) with `skipped` and the cached `results` | asks each service through each line: `{"results", "checked", "skipped"?, "rate_limited"?}`: `results` for those lines as in `GET /v1/unlock`, `checked` (line and service pairs asked now), `skipped` (`{line: [service]}` reused from the cache: younger than 6 h, or, with `force`, than 10 minutes), `rate_limited` (services that asked to slow down in this run), `canceled` (the run was stopped or reached its 10-minute limit; what it had not checked is not in `results` and not kept). The run does not depend on the request: if the client goes away it goes on and keeps its results (read them with `GET /v1/unlock`); the request then ends `unavailable`. `unavailable` when Linker is off or another check runs (`POST /v1/unlock/cancel` stops it); `invalid` for more than 100 lines; `not_found` for an unknown line, group or service; `unsupported` in the phone apps. Takes up to a few minutes for many lines |
| `POST /v1/unlock/cancel` | | stops the check under way: `{"canceled"}` (false when none ran). What it had not checked is not kept. `unsupported` in the phone apps |
| `POST /v1/unlock/update` | `{"url"?, "dry_run"?}`: an `https` address (default: the last one used, else Linker's own list on GitHub) | `{"dry_run", "changed", "list", "targets"}` after switching to the downloaded list (a dry run checks it without switching). A list that breaks the limits is `invalid`, saying why, and the list in use stays; a failed download is `unavailable`. `unsupported` in the phone apps |
| `GET /v1/rules` | | `rules` retains profile indexes and parsed fields (`type`, `value`, `policy`, `no_resolve`, `line`, logical `conditions`, `source`, optional `error` and `removed_by`). `source` is inferred from the rule condition and policy (`device`, `app`, `browser`, `site`, `category`, `list`, `final`, `manual`); it is not a persisted author or creation-page label. Legacy `overrides` remains available. `revision` identifies configured profile rules, modules, effective mode and active temporary rules; live selections do not change it. `preview_base` also includes personal/network selections and the current network fingerprint, for hypothetical test invalidation. `effective` is the matching-order display list, each with optional profile `index`, optional `layer` (`module:<name>`, `override:<name>` or temporary ID) and parsed fields; `display_policy` may show the selected temporary outlet. Removed profile rows remain in `rules` but are absent from `effective`. Only profile indexes can be passed to mutation endpoints |
| `GET /v1/rules/types` | | Existing `types`, `policies`, `groups`, `rule_sets`, plus `categories` (`id`, `matches`) for category presets |
| `POST /v1/rules/check` | `{"rule", "index"?}` | `{"ok", "rule"?, "error"?, "suggestion"?}`: syntax, policy and rule sets, without saving. With `index`, checked as a replacement for that rule (the final rule must stay `MATCH`) |
| `POST /v1/rules/add` | `{"rule", "position"?, "dry_run"?}` | Change. Omitted position or -1 means before MATCH; explicit 0 means the first allowed position after device rules. An identical full condition (including logical children and no-resolve) is replaced in place; a no-op does not reload. Unknown fields are ignored, as everywhere, and named in a warning (`ignored unknown field(s): …`), so a misspelt `for` does not silently add a lasting rule |
| `POST /v1/rules/preview` | `{"kind", "rule"?, "index"?, "position"?, "before_rule"?, "from"?, "to"?, "category"?, "policy"?, "sample"?}` | `RuleEditPreview`: `preview_id`, `revision`, `expires_at`, `changed`, `can_apply`, proposed `rule`/profile `index`, optional one-based effective `ordinal`, `shadow` and representative `impacts`. Kinds: add, update, move, remove, category. Add defaults before MATCH; `before_rule` is a stable full-condition anchor, mutually exclusive with position. Preview writes no profile or state. Certain coverage blocks a new condition; existing covered edits can be saved with explicit feedback. Missing/complex matcher data remains uncertain |
| `POST /v1/rules/apply` | `{"preview_id", "dry_run"?}` | `RuleEditResult`: Change plus `saved`, `live`, `mode`, optional `shadow`, `undo_base` and `apply_error`. Previews expire after ten minutes, are bounded in memory, and are invalidated by profile, selection, module, network or temporary-rule changes. Apply rechecks the operation and saves a recovery point before writing. Reload failure returns the saved revision and recovery point with `live:false` and an error; it does not pretend the saved configuration is running. CLI `rule preview` / `rule apply`; MCP `preview_rule_edit` / `apply_rule_edit` |
| `POST /v1/rules/update` | `{"index", "rule", "dry_run"?}` | Change; replaces the rule in place |
| `POST /v1/rules/move` | `{"from", "to", "dry_run"?}` | Change; the final `MATCH` rule stays last |
| `POST /v1/rules/remove` | `{"rule"? or "index"?, "dry_run"?}` | Change |
| `POST /v1/route/explain` | `{"host", "port"?, "src_port"?, "protocol"?, "network"?, "process"?, "user"?, "ips"?, "resolve"?, "verbose"?}` | matching rule and its `rule_index`, policy chain, final node, `via` (proxies the connection to that node goes through, first hop first), rules that could not be evaluated offline. `layer` replaces `rule_index` when a temporary rule (its id), a module (`module:<name>`) or an override (`override:<name>`) matched; `rule_index` is always an index into the profile's own `rules`. `src_port` is the client source port; `protocol` is the sniffed HTTP/HTTPS (TLS)/QUIC protocol. The daemon supplies its current network snapshot and local ASN rule-list data; missing data is reported as uncertain |
| `POST /v1/dns/query` | `{"name", "type"?}` type `A` (default), `AAAA`, ... | DNS explanation: `step` (`hosts`, `alias`, `policy`, `local`, `direct`, `ip-check`, `fake-ip`, `final`, `ipv6-off`), `server` (`hosts`, `direct`, `remote`, `fake-ip`, `none` when nobody is asked, a legacy `dns.policy` address or a named resolver), `resolver` (name, if known), `address` (a named resolver's URL path is masked), `via` (configured outbound policy, not a measurement), `match` (hosts key, DNS policy match or rule), `reason` (English), `reason_code` (`hosts`, `hosts-empty`, `alias`, `policy`, `local`, `fake-ip-filter`, `direct-rule`, `ip-check`, `fake-ip`, `final`, `ipv6-off`, `ipv6-ula`) and `reason_args` (e.g. `key`, `type`, `alias`, `match`, `suffix`, `entry`, `rule`, `server`), `hosts`, `alias`, `fake_ip`, and `uncertain` (entries that need rule-set data to check offline). While a matching core is running: `live: true`, `rcode` (including `SERVFAIL` for named transport failures), `answers` (`name`, `type`, `ttl`, `data`), and `fake_ip` says whether the actual answer is fake. Otherwise `live_error` explains why no live answer is available. A saved named DNS revision that failed to reload is not queried through the previous configuration. Sends no traffic besides the DNS query |
| `GET /v1/subscriptions[?secrets=true]` | | subscriptions with node counts, `updated_at` (last successful update), and for the last attempt `last_attempt`, `last_error` and `failures` (failed fetches in a row; the cached nodes stay in use, and automatic retries wait 5 minutes, doubling up to the interval). `usage` (the plan from the provider's `subscription-userinfo` header: `upload`, `download`, `used`, `total`, `remaining`, `expire`, `days_left`, `alert` expired/exhausted/expiring/low) and `suggested_interval` (`profile-update-interval`). `url` is masked to `scheme://host/…` (it carries the provider's token) unless `secrets=true`; errors never contain it |
| `POST /v1/subscriptions/add` | `{"name", "url", "filter"?, "exclude"?, "rename"?, "flag"?, "interval"?, "group"?, "update"?, "dry_run"?}`; without `interval`, the provider's suggestion or 24h ("0": manual) | Change |
| `POST /v1/subscriptions/set` | `{"name", "interval"?, "filter"?, "exclude"?, "rename"?: [{"pattern", "replace"}], "flag"?, "dry_run"?}`; omitted fields stay; `interval` "0" means manual | Change. References to renamed nodes (group members, rule policies, `via` chains on either side, nicknames, network policies, selections) follow the new names; an edit that drops a node the profile still needs is refused |
| `POST /v1/subscriptions/preview` | as `/set` | `{"nodes": [{"original", "name", "kept"}], "total", "kept", "renamed", "follow": [{"name", "new_name", "where"}], "lost": [{"name", "where"}]}`: the cached nodes as the edit would name and filter them; nothing is saved |
| `POST /v1/subscriptions/update` | `{"names"?}` | per-subscription results |
| `POST /v1/subscriptions/remove` | `{"names", "dry_run"?}` | Change |
| `POST /v1/system-proxy` | `{"enabled", "dry_run"?}` | Change |
| `GET /v1/tailscale` | | the built-in tailnet (profile `tailscale`): `configured`, `policy`, `running`, `state`, `auth_url`, `tailnet`, `magic_dns_suffix`, `self`, `peers`, `exit_node`, `exit_node_want`, `exit_node_from`, `exit_node_error` (+ `exit_node_error_code`), `joined`, `key_saved`, `external_client`, `taildrop_dir`, `taildrop_error` (+ `taildrop_error_code`), `error`, and `config` (the profile's block, without any key) with `profile_revision` (also returned when no tailnet is configured, to protect first-time mode changes). CLI `linker tailscale status`, MCP `tailscale_status` |
| `PUT /v1/tailscale` | `{"config"?, "off"?, "preserve_external"?, "profile_revision"?, "dry_run"?}`: exactly one of `config` (replaces the whole block) and `off` (removes it; the node's identity stays until a logout) | Change (`tailscale.settings` / `tailscale.off`). A `profile_revision` that is not the profile's answers `conflict` + `profile.conflict`; `config.name` must equal the current name (`invalid`), since another name is another node: rename it in the profile. Optional `preserve_external` saves `tun_preserve_tailscale` in the same transaction; use false with `config`, or true with `off`. Failed validation or a revision conflict saves neither setting. CLI `linker tailscale set [--preserve-external=true|false]`, MCP `set_tailscale` |
| `POST /v1/tailscale/login` | `{"auth_key"?, "dry_run"?}` | `{"change", "state"?, "auth_url"?}`: a key is saved (write-only, never answered back) and the tailnet restarts once with it; without one the login page is returned. A key is refused (`invalid`) while this computer already has a node (unless `ephemeral`): log out first. CLI `linker tailscale login [--auth-key-stdin]`, MCP `tailscale_login` (no key) |
| `POST /v1/tailscale/logout` | `{"dry_run"?}` | Change; deletes the node's identity and the saved key |
| `PUT /v1/tailscale/exit-node` | `{"peer", "dry_run"?}` (`""` uses none) | Change; live, without a restart. CLI `linker tailscale exit-node --peer … \| --none`, MCP `set_tailscale_exit_node` |
| `GET /v1/taildrop` | | `{"dir", "files": [...], "receiving": [...]}`: received files and transfers in progress. CLI `linker taildrop list`, MCP `list_taildrop` |
| `POST /v1/taildrop/send` | query `peer`, `name`, `dry_run`; body: the file's bytes (`application/octet-stream`) with `Content-Length` (a dry run needs none) | Change; the file is streamed to the peer. A peer the control server reports offline is tried anyway, with a warning in the Change's `warnings`; a failure of the send itself is an error. CLI `linker taildrop send --peer … --file …`, MCP `send_taildrop` (a local `path`, needs `confirm`) |
| `POST /v1/taildrop/delete` | `{"name", "dry_run"?}` | Change; deletes a received file. CLI `linker taildrop delete --name …`, MCP `delete_taildrop` |
| `POST /v1/taildrop/cancel` | `{"name", "sender"?, "dry_run"?}` | Change; stops receiving a file. CLI `linker taildrop cancel --name … [--sender …]` |

Device rules (an exact-host `SRC-IP-CIDR`, written by the Devices page) always
come first. `rules/add` puts other rules after them (position 0 is the first
place after the device rules) and a device rule among them; `rules/move` and
`rules/update` refuse to put another rule above a device rule. Compatibility app/site route endpoints update existing conditions in place and append new conditions before MATCH. The desktop no longer has separate Apps or Sites pages.

Exit regions are measured, not guessed: Linker fetches `https://ipinfo.io/json` through the node, then `https://api.ip.sb/geoip`, then Cloudflare's trace (country only), and records what the first one with a country says about the node's real exit IP: `{"country": "TW", "city": "Taipei", "area": "Taipei City", "org", "ip", "checked_at", "error"?}`. A result without `country` was not measured: probes failed (see `error`), and it never carries a city. A failed re-check keeps the last good answer and sets `error`. Results are cached for 24 hours in `regions.json`, and every node is checked in the background when the core starts. The app guesses a country from the node's name only when there is no measurement, and says so; a name never gives a city.

Service checks ask each service, through the line, whether it works there (design: [design-service-unlock.md](design-service-unlock.md)). `status` is `available` (with `region`, an ISO 3166 code, when the service says which), `partial` (Netflix: only its own titles), `blocked`, `unknown` (an answer no rule recognises: Linker never guesses) or `error` with `error` `rate_limited` (the service asked to slow down: try again later), `timeout`, `failed` (the line failed) or `canceled`; never an address. The requests go directly through the line (not through the rules, not on open connections), with a plain browser's headers and no cookies; at most 4 at once, at most 2 at once to one service, 300–800 ms apart. A service that answers `429` is not asked again in that run. A result is reused for 6 hours, a failed one for 10 minutes; `force` asks again, except results of the last 10 minutes. One check runs at a time, for at most 10 minutes. Only nodes are checked, never `DIRECT`; a host name in a list that resolves to a private address reaches the node's network, not this computer's. A line whose destination changes (protocol, server, port or chain; not a password) loses its results. Results are kept in `unlock.json` (0600) in the Linker home, without the lines that no longer exist. The services and how to read their answers come from a list (`internal/unlock/targets.yaml`, built in); `linker unlock update` downloads a newer one into `unlock-targets.yaml` (0600), read with the same limits as the built-in one.

Subscriptions are fetched with a User-Agent containing `clash.meta`, so providers return Clash YAML when they can. If a direct fetch fails while the core is running, Linker retries through its own proxy.

## Desktop app only

The Linker app answers these paths itself, beside the daemon's API, so they
work even when the daemon does not answer. The CLI daemon (`linker daemon run`)
answers `GET /v1/app` with `{"app": false, "restart": false}` and has none of
the others; older daemons answer 404.

| Method and path | Body | Result |
| --- | --- | --- |
| `GET /v1/app` | | `{"app": true, "restart": true, "open_url": true}`; `open_url` means the app can launch the system browser |
| `GET /v1/app/action` | | The `linker://` link waiting to be allowed: `{"id", "action": {"kind", "mode"?, "group"?, "member"?, "site"?, "via"?, "for"?, "until"?}, "expires"}`, or 204 when none (see [linker:// links](links.md)) |
| `POST /v1/app/action/{id}` | `{"allow", "remember"}` | `{"done", "change"?}`: runs the action when allowed; with `remember` that kind of link (`mode`, `select` or `route`) runs without asking from now on; a route becomes a temporary rule ending at `until`. 409 when the link expired or was answered |
| `POST /v1/app/open-url` | `{"url"}`: an HTTP or HTTPS URL, without user credentials | `{"opened": true}` after the native system-browser opener accepts the request; failure is `internal` + `app.open_url_failed`. URLs are never logged or echoed. This desktop-only route has no daemon CLI equivalent. |
| `POST /v1/app/restart` | `{}` | `{"restarting": true}`; Linker opens a new instance and quits. As for an update, a running core moves into the Linker Helper first when there is one, so the proxy keeps working; without the Helper the core and system proxy stop and the new Linker turns them back on. The new instance waits up to 15 seconds for the old daemon to quit, and otherwise stops with an error rather than compete for the profile and proxy port. |

The web UI uses them on its offline screen: after the status has failed for a
few seconds it shows that Linker is reconnecting, and after 30 seconds offers
**Restart Linker**.

## LAN web UI (routers)

`linker daemon run --web-addr <address:port>` also serves the web UI and the
same `/v1` API on that address, for browsers on the LAN (OpenWrt: the service
does this on `br-lan:9099`, see [OpenWrt](openwrt.md#the-web-page)). An
interface name in place of the address stands for that interface's address
once it has one. There, a browser signs in with the password set by
`linker web password` (stored as a bcrypt hash in `<home>/web-password`) and
gets a session cookie (`linker_session`, HttpOnly, SameSite=Strict); the
bearer token does not work on that address. It is plain HTTP: serve it only on
a trusted LAN, never forwarded to the WAN. Requests from another site are
refused (`Origin` or `Sec-Fetch-Site`), and pages may not be framed.

| Method and path | Body | Result |
| --- | --- | --- |
| `GET /login` | | The sign-in page (HTML) |
| `GET /v1/web/state` | | `{"password_set", "signed_in"}`; needs no session |
| `POST /v1/web/login` | `{"password"}` | `{"password_set": true, "signed_in": true}` and the cookie. Otherwise 401 with `reason_code` `web.wrong_password`, `web.no_password`, or `web.wait` (`reason_args.seconds`, `Retry-After`, `retryable: true`): after 5 wrong passwords from one address each try waits 2 s, 4 s, ... up to 5 minutes; one address has one try checked at a time (another meanwhile waits 1 s); all addresses together get 30 tries a minute |
| `POST /v1/web/logout` | | `{"signed_in": false}`; ends the session |
| `GET /v1/app` | | `{"app": false, "restart": false, "web": true}`, plus `"server": true` when the daemon runs as a server's service (`daemon run --server`, written by `linker server install`; see [Linux server](linux-server.md)): the UI then hides what needs a desktop (system proxy, open at login, menu bar, enhanced mode) |

Without a session, `/v1` answers 401 with `reason_code` `web.signed_out`
(the UI then goes to `/login`), and other paths redirect to `/login`. A
session ends after 12 hours without a request, after 7 days, on sign-out, or
when the password changes.

## Network audit (macOS)

`GET /v1/net/audit` is a read-only local network inspection. Query `redact` defaults
to `true`; `redact=false` includes private network details. Repeated `target`
parameters accept at most 16 IP literals; no name resolution or probes occur.
Non-macOS returns `supported: false`. The result includes `snapshot` (interfaces,
routes, DNS resolvers, collection errors), `services`, `known_software`, `port53`,
`lookups`, `findings`, `limitations`, the configured `tailscale_bypass` flag, and
optional `changes` (`dns`, `session`) from the owner-checked Helper.

Findings are observations/potential issues, never a certificate of connectivity
or precise process ownership. Redacted exports omit addresses, domain/service
identifiers, listener details and raw finding evidence. CLI: `linker net audit`;
MCP: `audit_network {targets?, redact?}`.

GET/PUT/PATCH `/v1/settings` carry `dns_hosts` (name → IP address list or
one domain), `dns_servers` (`[{"name", "url", "via"}]`) and `dns_policy`
(`[{"match", "server"}]` or `[{"match", "resolver"}]`, mixed in one ordered
list). An omitted collection is kept; an empty map or list clears it.
Set both collections in one PATCH to make an atomic resolver and policy
change. An entry must set exactly one of `server` and `resolver`. A
referenced resolver cannot be removed by itself. GET masks the path of a
named DNS URL. Writing back that mask keeps the saved URL only when the
name, outbound and displayed URL still match; retargeting a masked
resolver requires its full URL again. The ordinary profile GET/PUT has
the same treatment of named URLs. DNS edits that change the profile
revision create a full local recovery point when named resolvers are in use.

`GET /v1/settings` returns `profile_revision`. For a read/modify/write
edit, pass that revision in a PATCH containing only `dns_hosts`,
`dns_servers`, `dns_policy`, or any combination of those collections
(and optional `dry_run`). A stale revision returns `409 conflict`;
refresh the settings and reapply the edit rather than retrying the old
list. Older clients can omit the revision. Older daemons that do not
return it should be upgraded before writing a named resolver.

CLI: `linker dns show`, `dns resolver-set --name <name> --url <url> --via
<policy>`, `dns resolver-remove --name <name>`, `dns policy-add --match
<match> --resolver <name>` (or `--server <address>`), `dns policy-remove`,
`dns host-set`, `dns host-remove`, and `dns query --name <domain> [--type
AAAA]`. Mutations support `--dry-run`. MCP: `get_settings`, `set_settings`
(`dns_servers`, `dns_policy`), and `dns_query {name, type?}`.

`GET /v1/diagnostics` includes `settings.dns_servers` as names and configured
`via` values only. With named resolvers, `route explain --resolve` uses the
running Linker DNS policy and does not fall back to the OS resolver. While the
core is stopped it explains without IP addresses (as without `--resolve`), so
IP rules do not match; while the core runs a DNS policy that does not match the
saved profile, it fails instead of guessing.

GET/PUT `/v1/settings` additionally supports optional `tun_preserve_tailscale`.

GET/PUT/PATCH `/v1/settings` also carry `android` (`{"per_app": "off" | "include" | "exclude", "apps": [package, …]}`), the profile's `android` section: Linker for Android's per-app VPN ([profile.md](profile.md#android-per-app-vpn)). GET leaves it out when it is not set; a PUT or PATCH without it keeps it; a PATCH replaces it as a whole, and `per_app` `off` with no apps removes it. It is checked like the profile (`include` needs an app; apps are package names). CLI: `linker settings set --android-per-app include --android-app org.telegram.messenger`.

`POST /v1/dns/hosts/set` (`{"name", "addresses", "dry_run"?}`: IP addresses or one domain) and `POST /v1/dns/hosts/remove` (`{"name", "dry_run"?}`; `not_found` if absent) change one `dns_hosts` entry and leave the others, under the same lock as the settings, so concurrent edits of different names all stick. CLI `dns host-set` / `host-remove`, MCP `set_dns_host` / `remove_dns_host`.

`PATCH /v1/settings` takes the same fields, each optional, and changes only those given (DNS collections are replaced whole): two clients changing different settings at the same time both keep their change. The CLI and MCP use it; PUT replaces the settings except where omission explicitly means to keep a field, and stays for older clients.

`log_level` (GET/PUT/PATCH `/v1/settings`) is the least important level the log keeps: `trace`,
`debug`, `info` (default), `warn` or `error`. It is kept on this computer (`state.json`), not in the
profile, so backups and exports do not carry it. It applies at once, without reloading the core:
the core skips the lines below it before formatting them, and the buffer filters what comes in
(in enhanced mode the Linker Helper keeps only that level and above too). The environment
variable `LINKER_CORE_LOG` wins over the setting; GET reports the level in force, and a setting
made meanwhile is still saved for when the variable is gone.

What the log holds, and its limits:

- A line is cut to 8 KB (after masking; the core hands on at most 64 KB of one) and ends in
  ` …(cut)`. When a line was already cut before masking, its last part goes too, so half a secret
  is never kept.
- Masking replaces the secrets Linker knows (node passwords, UUIDs and keys, share links,
  subscription and module URLs with their tokens) wherever they appear, and every URL's path and
  query. Secrets shorter than 4 characters are not masked: they would hide ordinary words. A short
  one (4 or 5 characters, e.g. `1234`) also masks that text where it appears in other lines.
- Who can read it: clients with the API token, and on the LAN web UI address (below) anyone signed
  in with the web UI password. Lines are masked before they are kept, so neither sees a secret.

In the desktop app, GET/PUT `/v1/settings` also carries `menu_bar_speed`: whether the menu-bar icon shows the download and upload speed (macOS; on Windows the tray tooltip shows it either way). It is an app preference kept in `state.json`, not in the profile; outside the app GET leaves it out and a PUT with it is refused (`unsupported`). Likewise `quick_links_trusted`: the kinds of `linker://` link (`mode`, `select`, `route`) that run without asking ([linker:// links](links.md)); an empty list makes every link ask again, and other kinds are refused (`bad_request`). Settings can only take trust back: a kind that is not trusted now is refused (`bad_request`), because trust is given only by the person, in the app, when a link asks. CLI `linker settings set --quick-links-trusted <kinds|none>`, MCP `set_settings` `quick_links_trusted`. `browser_listen` is also `linker settings set --browser-listen` and MCP `set_settings` `browser_listen`.

`socks_listen` and `http_listen` are extra ports that speak only SOCKS5 or only HTTP (`""`: off, the default). GET always gives them; a PUT that leaves them out (an older client) keeps them, and PATCH or `""` changes them. `listen` stays the main port and the one the system proxy uses; the extra ports never change the system proxy. With `allow_lan` they are open to the network like `listen`, without a password (the LAN web UI password does not protect proxy ports). The SOCKS and HTTP ports must not share a port number with any other Linker port (`listen`, `browser_listen` or each other), whatever their hosts; `listen` and `browser_listen` may still differ by host alone, as before. A clash is refused with `bad_request` and `reason_code` `settings.listen_conflict` (`setting`, `other`, `port`). Their address takes an IP host; an empty host (`:7892`) means `127.0.0.1`, and anything else that is not `host:port` with an IP host (`localhost` included) gets `settings.listen_invalid` (`setting`, `addr`). With `allow_lan` off they must be on loopback (`127.0.0.1`, `::1`): another address would open the port to the network while the switch says it is closed, and is refused with `settings.listen_not_local` (`setting`, `addr`), including when `allow_lan` is turned off while one is set that way. A start failing on a busy extra port gives `start_issue` with `setting` `socks_listen` or `http_listen`. CLI `linker settings set --socks-listen --http-listen` (`''` turns one off), MCP `set_settings` `socks_listen` / `http_listen`.

GET/PUT/PATCH `/v1/settings` also carry `accent`: the accent colour of the desktop app's window and the LAN web UI on this computer, one of `mist` (the default), `sage`, `mint`, `clay`, `mono`. It is a preference of this computer kept in `state.json` (mode 0600, like the rest of the state), not in the profile, and unlike the app preferences below it works outside the app too (the LAN web UI and the CLI daemon set it). GET reports the colour in force and `accent_chosen`: false while it is the default nobody picked. `GET /v1/status` carries both too, so every open window follows a change on its next status poll (the UI polls every 2 seconds). Another value is refused (`bad_request`, the suggestion lists the colours); a PATCH with `dry_run` says whether it would change (`changed`) and saves nothing; choosing the colour that was already chosen is `settings.unchanged` (`changed` false); any other choice, including `mist` while none was chosen yet (it then becomes the chosen colour, `accent_chosen` true), is `settings.saved`. A PUT that sends back the colour GET gave (as older clients do) does not count as a choice; leaving it out keeps it. Clients that do not know the field are unaffected, and a status without it (an older Linker) means `mist`. CLI `linker settings set --accent sage [--dry-run]` (`linker settings show` shows it), MCP `get_settings` / `set_settings` `accent`. The UI's own light/dark/system choice stays in each browser. See [Appearance](appearance.md).

GET/PUT/PATCH `/v1/settings` also carry `home_layout`: which cards the Overview page (the home page) of the desktop app and the LAN web UI shows, in order, and how wide each is, `{"version": 1, "cards": [{"id": "connection", "size": "full"}, {"id": "location", "size": "third"}, ...]}`. `size` is `third`, `twoThirds` or `full` of the page's three columns (empty: the card's default). Like `accent` it is a preference of this computer kept in `state.json`, not in the profile, and works outside the app too. GET leaves it out while nobody changed the home page (the UI then shows its default). The daemon does not know the cards: the UI owns them and skips ids it does not know (cards a newer UI added, or one an older UI no longer has), so the daemon only refuses a layout no UI writes (`bad_request`): more than 64 cards, an id other than lower-case letters, digits and dashes (at most 40), the same card twice, or another size. A PATCH with `home_layout` replaces the layout as a whole (an empty `cards` list is a home page without cards; a layout without `cards`, such as `{}` or `null`, is refused with `bad_request`); `home_layout_reset: true` forgets it, back to the default (not both in one request). A PUT without `home_layout` keeps it. Like `accent`, the layout is saved only when the rest of the request is accepted. Saving the layout already saved, or resetting the default, is `settings.unchanged`. CLI `linker settings set --home-layout '{"cards":[...]}'` and `--home-layout-reset` (`--dry-run` says whether it would change); MCP `get_settings` / `set_settings` `home_layout`, `home_layout_reset`. See [Overview page](home.md).

`ipv6`, `ipv6_allow_ula`, `tun_stack`, `tun_mtu` and `tun_strict_route`: GET gives the values in force (`true`, `false` by default, `mixed`, `0` for the core's default, `true` when not set); a PUT that leaves one out keeps it, and a default value is stored as absent (the profile and the compiled config stay as before). `ipv6: false` makes names resolve to IPv4 only (DNS strategy `ipv4_only`) and refuses connections to public IPv6 addresses with a route rule right after DNS hijacking and the router gateway's devices left alone (`exclude_mac`), ahead of every other rule; private and ULA IPv6 (the LAN, a tailnet's `fd7a:115c:a1e0::/48`) go by the rules as before. `ipv6_allow_ula: true` with `ipv6: false` keeps DNS strategy `prefer_ipv4` and the public IPv6 reject rule, and the core removes public AAAA answers (and public `ipv6hint` values) from every DNS transport's response while keeping A, CNAME and non-public IPv6 such as ULA, link-local and loopback; a response with only public IPv6 answers becomes NOERROR with an empty answer (NODATA), cached with a negative SOA. Public IPv6 addresses in `dns.hosts` are ignored with a warning, and Fake IPv6 is off so AAAA answers stay real. It has no effect while `ipv6` is on, and enhanced mode refuses it when the system has no IPv6 address for the TUN (`invalid`), or when the Linker Helper is too old to filter public IPv6 (`unavailable`, with an update prompt). In enhanced mode the interface keeps its IPv6 address, so public IPv6 is dropped, never sent around the proxy. Tailscale's own connections to public IPv6 addresses (its control plane, DERP relays) are refused too and it falls back to IPv4; the tailnet ranges are not affected. The phone apps have no IPv6 switch: there `ipv6: false` (from a restored backup, say) does not apply. `tun_stack` (`system`, `gvisor`, `mixed`), `tun_mtu` (1280 to 9000) and `tun_strict_route` apply to enhanced mode on a desktop (not on phones or the router gateway). Out-of-range values are refused with `invalid` and `reason_code` `settings.tun_stack` (`value`) or `settings.tun_mtu` (`value`, `min`, `max`). CLI `linker settings set --ipv6 on|off --ipv6-allow-ula on|off --tun-stack --tun-mtu --tun-strict-route on|off` (`--dry-run`), MCP `set_settings`. Diagnostics report `ipv6`, `ipv6_allow_ula`, `tun_stack`, `tun_mtu` and `tun_strict_route` when set (as in the profile: `false` when turned off). With strict routing off, the compiled config carries a warning.

`fake_ip_filter` lists names that keep their real answer while Fake IP is on (enhanced mode), in Clash's syntax: `example.com` (the name only), `+.example.com` (the name and its subdomains), `.example.com` (its subdomains only, not the name), `*.example.com` (one label below), `geosite:<category>`, `rule-set:<name>` (one of the profile's rule lists; only its domain entries apply, since a DNS query has no IP address yet, and the compile warns about it). GET always gives it; PATCH or PUT replaces it whole (`[]` clears it); a PUT without it keeps it. They are answered by the direct resolver, next to the built-in local names (`lan`, `local`, `home.arpa`, ...) and ahead of the fake IP rule; without Fake IP the list has no effect. Refused with `invalid` and `reason_code` `settings.fake_ip_filter_entry` (`entry`: one Linker cannot read), `settings.fake_ip_filter_rule_set` (`entry`, `name`: no such rule list) or `settings.fake_ip_filter_too_many` (`count`, `max`: at most 500). CLI `linker settings set --fake-ip-filter` (repeatable; `''` clears), MCP `set_settings` `fake_ip_filter`. A Clash config's `dns.fake-ip-filter` imports as this setting (`fake_ip_filter` among the settings `override` can take; entries Linker cannot express are skipped with a warning).

Two more app preferences in `state.json` work the same way (left out outside the app, refused there): `launch_silently` (default true) makes the app, when opened at login, start in the menu bar or tray without its window. The login entry (LaunchAgent, Run key, XDG autostart) passes `--hidden`, and the app writes the entry again when it starts or the choice changes. With no tray to open it from (a Linux desktop without tray icons), the window shows anyway. `lightweight_window` (default false) makes closing the window free it: its web view goes (on Linux the app also ends WebKit's web process, which would otherwise stay), leaving the tray and the core, and opening the window builds it again. Started silently with `lightweight_window` on, the app builds no window until it is opened. CLI `linker settings set --launch-silently true|false --lightweight-window true|false`, MCP `set_settings` `launch_silently`, `lightweight_window`.
Absent on PUT preserves the setting. It is off by default and, only in enhanced
mode, bypasses tailnet ranges and known Tailscale process names before ordinary
proxy rules, including Global mode. CLI: `linker settings set --tailscale-bypass` (or `--no-tailscale-bypass`;
`--tailscale-bypass true|false` works too) `[--dry-run]`. See [network-audit.md](network-audit.md) for exact scope,
recovery semantics, privacy and integration-test limitations.

On macOS, `tun_preserve_tailscale` also protects explicitly configured UDP/TCP
Quad100 DNS servers through dynamic interface binding, even outside enhanced
mode. The settings shape is unchanged; existing DNS policy entries determine
the query scope. Rules already selecting DIRECT also receive a narrower bound
TCP/UDP route for tailnet addresses in normal and enhanced mode, preserving
preceding REJECT/proxy rules. The matching Helper is required for enhanced mode.
Live `POST /v1/dns/query` forwards to that active Helper core in enhanced mode;
an unavailable DNS capability returns `live_error` without using another resolver.
Requests through the internal bound DIRECT outbound are reported as `via:
direct`, with a terminal `DIRECT` chain entry. Classification uses the actual
outbound type, so a user node named `tailscale-direct` retains its proxy identity.

## LAN proxy devices

- `GET /v1/lan` → `{allow_lan,running,listen,port,addresses:[{ip,interface}]}`.
  `listen` is the effective mixed-proxy listener, not the control API. Addresses
  are local interface candidates; discovery does not probe the network.
- `GET /v1/lan` also has `gateway` (router mode) where it can run (Linux as root:
  a router) or where the profile turns it on:
  `{supported,enabled,interfaces,dns_listen,lan_dns}`. `lan_dns` says the LAN's
  DNS server forwards to Linker (OpenWrt `option lan_dns`).
- `POST /v1/gateway` accepts `{enabled,interfaces?,dry_run?}` and turns router
  mode (profile `gateway`) on or off; on keeps the profile's interfaces (default
  `br-lan`) unless `interfaces` is given. Returns the usual Change
  (`gateway.on` / `gateway.off`). On a computer turning it on answers
  `unsupported`; with enhanced mode on, `invalid`. CLI `linker gateway on/off`,
  MCP `set_router_mode`.
- `GET /v1/devices` → `{days:90,devices:[{ip,name?,up,down,active,last_seen?,recent,route,policy?,mac?,source,tailnet?}]}`.
  On a router, the DHCP leases (dnsmasq, `/tmp/dhcp.leases`) give `mac` and,
  when the core knows no name, `name`; in router mode every leased device is
  listed, and LAN traffic through the TUN inbound counts as device traffic.
  `recent` contains up to five ordinary Request objects. Traffic aggregates the
  existing 90-day usage device dimension; recent/last-seen share the closed
  request window. A device retained only in usage has no `last_seen`.
  `source` is always `lan` or `tailnet` (older clients ignore it). A `tailnet`
  row is a peer of the [built-in tailnet](#built-in-tailnet-profile-tailscale):
  every online peer is listed whether or not it ever sent traffic through this
  computer, an offline peer stays while it has a device rule, and peers that
  share a node with this computer are left out. It carries
  `tailnet: {online, uses_this_machine, addresses}` (`uses_this_machine`: the
  peer was seen in the 90-day usage, in an open connection or in the recent
  request window), its `ip` is the peer's first IPv4 address (its first
  address without one) and its traffic on every address is merged into that
  one row. Tailnet rows follow the LAN devices.
- `POST /v1/devices/route` accepts `{ip,via,dry_run?}`. `via` is `follow`,
  `proxy`, `auto`, `direct`, `reject`, a country code or `node:<name>`.
  It replaces exact source-host rules with an ordinary `SRC-IP-CIDR` rule
  at the top of the rule list, before existing site, app, category and subnet
  rules. `follow` removes
  only exact-host rules; other rules remain. Returns the usual Change.
  When the IP belongs to a known tailnet peer, one exact rule is written for
  **each** of that peer's addresses (and `follow` removes them all), so its
  IPv6 traffic follows the choice too; with the tailnet not running only the
  given IP is written and `warnings` says so. `via` also accepts the
  tailnet's policy name.

Connections and Requests additionally carry optional `source_ip`, `source_port`
and `source_name` (passively provided by the core when known). The daily and
monthly entries in `/v1/stats` add `devices`, an array of the same
`{name,up,down}` items as apps and vias; `name` is a normalized source IP.
Device bytes are a subset of total traffic, not an additional amount to sum
into totals. Existing clients and old stats files remain compatible.

CLI: `device setup`, `device list`, `device route --ip … --via … [--dry-run]`,
`gateway on [--interface …] [--dry-run]`, `gateway off [--dry-run]`.
MCP: `get_lan_setup`, `list_devices`, `route_device` (same JSON fields).
All API routes use the existing local authentication contract. No new service
is exposed on the LAN by these endpoints.

## Built-in tailnet (profile `tailscale`)

A `tailscale` block in the profile makes Linker itself a node of a tailnet
(see [profile.md](profile.md#tailnet)); the endpoints in the table above
drive it. Without the block they answer `invalid` + `tailscale.not_configured`,
and `unsupported` + `tailscale.not_built` / `tailscale.unsupported` where this
build or the core in use cannot run it.

- **Status.** `GET /v1/tailscale` adds `config` (the profile's block as
  stored, without any key) and `profile_revision` to the fields listed in the
  table, so a client can read the block, change it and write it back.
- **Settings.** `PUT /v1/tailscale` replaces the whole block (`config`) or
  removes it (`off`); both or neither is `bad_request`. The profile is
  validated as a whole, so a change that breaks it (an exit node together with
  `advertise_exit_node`, one of Linker's own ports in `allow_local_ports`,
  the policy name taken by a node, …) is refused with the same `reason_code`s
  the compiler uses. Removing the block leaves the node's identity and the
  saved key in place; `POST /v1/tailscale/logout` deletes them. An unchanged
  settings request validates but does not save the profile or reload the
  core. Empty `allow_local_ports` uses native local service access; a nonempty
  list remains an explicit restriction. Linker's own ports are always blocked
  before local access. Authentication and device approval make ordinary
  bidirectional access available without extra inbound/outbound setup.
- **Login.** A key is write-only: it is kept in the secret store, never
  returned by any endpoint, and deleted once the node has logged in (kept for
  an `ephemeral` node). Without a key the tailnet waits with a login page in
  `auth_url`. The CLI reads the key from standard input
  (`--auth-key-stdin`); MCP's `tailscale_login` takes no key at all.
- **Exit node.** `PUT /v1/tailscale/exit-node` is live: the choice is kept
  with the select groups' choices and re-applied after every start, and `""`
  clears one the node itself remembered.
- **Taildrop.** `POST /v1/taildrop/send` takes the file's bytes as the
  request body and `peer`, `name` and `dry_run` in the query string; a
  non-dry-run request needs `Content-Length` (otherwise `bad_request`), and
  the body is streamed to the peer without being buffered. A peer the
  control server reports as offline is not refused: like `tailscale file
  cp` the send is attempted anyway and the Change carries the warning
  `<peer> is reportedly offline; trying anyway`; a real failure is reported
  as an error, as before. In enhanced mode
  the daemon streams the file to the Linker Helper, which never opens a path
  of yours; received files are moved from the Helper's own folder into
  `taildrop_dir` as the user (`taildrop.no_space` when there is no room).
  Deleting and cancelling take JSON bodies (`name`, and `sender` for a
  transfer in progress).

## Configuration backups

See [Backup and restore](backups.md) for the versioned format, redaction,
local recovery-point permissions and retention, API schemas and MCP tools.
`POST /v1/profile/checkpoint` (`{"reason"?}`) saves a recovery point of the
current configuration now, so a change made next can be undone; it returns the
point's `id`, and Linker keeps the latest ten. CLI `linker profile checkpoint`,
MCP `save_recovery_point`.
Scheduled backups: `GET /v1/backups/schedule`, `PATCH /v1/backups/schedule`
(`{enabled?,interval?,keep?,only_when_changed?,dry_run?}`) and
`POST /v1/backups/run` (`{dry_run?}`); see [Scheduled backups](backups.md#scheduled-backups).
They list in `GET /v1/profile/backups` with `kind: "auto"`; files that can't
be read are left out and named in `unreadable` (IDs). CLI
`linker autobackup show|set|run`, MCP `get_auto_backup`, `set_auto_backup`,
`run_auto_backup`.
WebDAV sync: `GET/PATCH /v1/backups/webdav` (password and passphrase
write-only; a new server forgets the password), `POST /v1/backups/webdav/test` (`{dry_run?}`)
and `POST /v1/backups/webdav/upload`; see [WebDAV sync](backups.md#webdav-sync).
CLI `linker webdav show|set|test|upload` (secrets from stdin or a file only),
MCP `get_webdav`, `set_webdav` (cannot set secrets), `test_webdav`,
`upload_webdav_backup`.
Restore from WebDAV: `GET /v1/backups/webdav/files`, and
`POST /v1/profile/restore/preview` with `webdav_file` (and `passphrase` for an
encrypted one, else the saved one); see [Restore from WebDAV](backups.md#restore-from-webdav).
Nodes restored without credentials carry `missing_credentials: true` and
`missing_fields` (the credential fields left out) in `GET /v1/nodes`;
`POST /v1/nodes/import` with the same node (name and destination) and those
fields fills such a node in place and lists it in `filled`.
`GET /v1/nodes/share` refuses such a node (`invalid`).
`POST /v1/profile/backup`, `GET /v1/profile/backups`,
`POST /v1/profile/restore/preview` and `POST /v1/profile/restore` use the same
local authentication as other endpoints. Restores require a reviewed,
unexpired candidate and preserve activation/update-handoff state.

MCP `import_surge_profile` takes `conf` and optional `dry_run` with the same import and backup behavior;
`import_clash_profile` takes `yaml`, `dry_run` and `override` for `POST /v1/profile/import-clash`.
MCP `get_profile` is `GET /v1/profile` (always with secrets hidden) and `check_profile` is
`POST /v1/profile/check`.

## Local application migration

`GET /v1/profile/detect` checks known configuration locations read-only. Each `profiles`
entry contains `id`, `software`, `name`, `format`, `modified_at`, `proxies`, `groups`,
`current`, `available`, and optional `reason` / `reason_code`. An unreadable, missing,
undownloaded iCloud or invalid configuration is an unavailable entry; it does not
interrupt the list. Neither source paths nor configuration bodies are returned.

`POST /v1/profile/migrate` accepts a detected `id`, never a path or user-controlled
file location. Use `dry_run: true` to obtain counts, skipped entries, `preview_id`
and `expires_at`; apply with the same `id` and `preview_id`. Previews expire after ten
minutes, are single use, and bind source contents and modification time. Applying
uses the existing Surge/Clash import transaction and its automatic recovery point.

MCP: `detect_profiles`, then `migrate_profile {id, dry_run: true}` and
`migrate_profile {id, preview_id}`. No migration request contains source credentials.

## Rule references and guarded undo

Requests may carry `rule_index` and `rule_revision`, recorded from the core configuration actually loaded when the request was created. `rule_index` points into profile rules; source-layer matches use `layer`. Unknown matches and records without a trustworthy load reference omit these fields. History is never relabelled after a reload. Clients may edit a matched rule only when the recorded revision equals `GET /v1/rules.revision`; otherwise they should open current rules without choosing an index.

`GET /v1/rules.revision` identifies configured rules and sources, independent of live group selections. `preview_base` additionally binds personal and network selections and the current network fingerprint, including the inputs used by SUBNET. Clients should invalidate hypothetical rule-test results when `preview_base` changes, while using `revision` for request navigation. On an apply conflict, refresh the list and select the target again; do not preview old update/remove/move indexes against the new list. Category previews check each changed condition: a provably covered new member blocks the category operation, and covered existing members retain explicit feedback.

Restore preview accepts optional `expect_base`, in addition to `expect_revision`. The rule edit result's `undo_base` checks the profile, group selections and module state, so Undo cannot silently overwrite a subsequent selection or edit. Pass both guards to restore preview and retain them when applying its preview. Existing profile/backup/import/export schemas and legacy mutation endpoints remain compatible.

## Helper compatibility

Helper readiness uses the core engine/version and an independent RPC protocol
generation, not equality with the desktop application release. Compatible older
application builds remain ready. Helpers predating an explicit protocol field
identify generation 1 through the established named-DNS and embedded-tailnet
capabilities. Generation 2 additionally guarantees DNS recovery before stopping
its provider, including orphaned self-resolver recovery; generation 1 Helpers
must be updated for this actual contract change. Unknown protocols,
unknown legacy capabilities or different core versions still require an update.
The check is a single bounded read and never restarts the Helper.

DNS ownership entries in network audit reports may include `restored_dns`:
the actual verified restore target. An explicit empty list means automatic
DNS. This distinguishes recovery from an original orphaned loopback value
and prevents a retry from reclaiming settings changed by another application.

`linker helper status` additionally returns `compatible` when an installed
Helper answers and a local core factory is available. `version` remains the
Helper application release for diagnostics; `compatibility_error` distinguishes
a failed probe. Existing clients can ignore these additive fields.

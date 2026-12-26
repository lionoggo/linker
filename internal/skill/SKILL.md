---
name: linker
description: Control the user's Linker proxy app (Surge-like, sing-box core) with the `linker` CLI or its MCP tools - check status and live traffic, see which app/site goes through which node, test latency and pick the fastest, switch nodes, route sites and apps, edit rules and policy groups, switch by network, manage subscriptions, undo configuration changes. Use when the user mentions Linker, proxies/VPN nodes, "which route does X take", making an app or site go through a node, or network routing on this computer.
---

# Linker: the user's proxy app

Linker routes this computer's traffic through proxy nodes by rules. Everything the app can do,
you can do too, two ways:

- **CLI**: `linker <noun> <verb>` talks to the running Linker app (or `linker daemon run`).
  Output is JSON when piped. `linker schema` lists every command, flag and exit code; `linker schema --brief` is a
  small index, and `linker schema --command "node test"` one command's flags and allowed values.
- **MCP**: `linker mcp` serves the same operations as tools over stdio (`linker skill install`
  and the app's AI page set it up). Tool names are given below next to each command.

Exit codes: 0 ok · 2 bad usage · 3 not found · 4 auth · 5 invalid/conflict · 6 Linker not running
(ask the user to open the Linker app) · 7 unsupported · 10 dry run ok.
Errors are JSON with `message`, `suggestion` and sometimes `details` (for example what still uses
a group): follow the suggestion. MCP tools report the same as an error result.

## Look before you change

| What | CLI | MCP |
|---|---|---|
| On/off, mode, proxy address, groups and what each uses | `linker status` (`--brief`: no member lists, for thousands of lines) | `status` (`brief`) |
| Speed, totals, open connections | `linker traffic show` | `traffic` |
| Memory and CPU Linker itself uses, memory alerts, how long core restarts take | `linker performance show` | `get_performance` |
| Live connections: host, app, rule, route | `linker conn list` | `list_connections` |
| Request history (also closed), by app/host/route | `linker request list --app Chrome` | `list_requests` |
| Which app is using the bandwidth now (live speed per app) | `linker request apps` | `list_request_apps` |
| Data used per day/month, by app and line | `linker stats show --days 7` | `get_stats` |
| Which app, line or device used the most, and when (today by hour, 7d/30d by day) | `linker stats series --by device --range today` | `get_usage_series` |
| Which rule and node a request uses, and why | `linker route explain --host api.openai.com [--process Cursor]` | `explain_route` |
| Policy groups and members | `linker group list` | `list_groups` |
| Nodes (secrets masked); narrow a long list | `linker node list --source airport --q JP --limit 20` | `list_nodes` (`source`, `q`, `limit`) |
| A node's share link (secrets are placeholders unless the user explicitly asks for them) | `linker node share --name "HK 01" [--secrets]` | `share_node` |
| Export nodes as Clash, sing-box or a link list (same secrets rule; subscription URLs never included) | `linker node export --format clash [--secrets] [--output file]` | `export_nodes` |
| Rules in match order (first match wins) | `linker rule list` / `linker rule types` | `list_rules` / `rule_types` |
| Sites: categories, own sites, rule lists, everything else | `linker site list` | `list_sites` |
| Apps seen recently and their routes | `linker app list` | `list_apps` |
| Last latency per node (no new test) | `linker node delays` | `get_delays` |
| Exit country/city per node | `linker node regions` (cached) / `node locate [--force]` (measures) | `list_regions` (cached), `locate_nodes` (measures) |
| Which lines work with Netflix, Disney+, YouTube Premium, ChatGPT, Claude, Gemini, and in which region | `linker unlock list [--node X]` (cached) / `linker node unlock [--node X]… [--group G] [--target netflix]… [--force] [--dry-run]` (asks the services through the lines; only what the person asked about; `linker unlock cancel` stops it) / `linker unlock update` (newer list of services) | `get_unlock` (cached), `check_unlock` (asks; `dry_run` previews), `cancel_unlock` |
| Why traffic went where it did | `linker event list` | `list_events` |
| Recent log lines (core and Linker; secrets masked) | `linker log list --level warn [--source core] [--q text] [--limit 200]` / `log tail` (follows) | `get_logs` (`level`, `source`, `q`, `since`, `limit`) |
| A report for support (version, system, settings and profile summary, recent logs and errors; no secrets) | `linker diag export [--output report.zip\|report.json\|-]` | — (CLI or `GET /v1/diagnostics`) |
| Notifications Linker showed (plan expiring, enhanced mode failing, updates, ...) | `linker notification list` | `list_notifications` |
| "It's slow": Wi-Fi or the node? | `linker net check` | `check_network` |
| What could take traffic over (VPNs, DNS, proxies) | `linker net audit` | `audit_network` |
| The network this computer is on, and its policy | `linker network show` | `get_network` |
| Subscriptions: plan used/left, expiry, failures | `linker sub list` | `list_subscriptions` |
| LAN devices using this computer as a gateway | `linker device list` / `device setup` | `list_devices` / `get_lan_setup` |
| Settings (listen, LAN, DNS, ...) | `linker settings show` / `dns show` | `get_settings` |
| A DNS answer as Linker resolves it | `linker dns query --name example.com` | `dns_query` |
| Do the big sites open? | `linker site check` | `check_sites` |
| Where do common sites really go now (rule and line the core used, latency; visits them, only when asked) | `linker route check [--site google]` / `route check --last` | `check_routes` / `get_route_check` |
| Configuration recovery points | `linker profile list-backups` | `list_profile_backups` |
| A newer Linker? | `linker update check` | `check_update` |
| This Linker's version | `linker version` (the global flag `--version` too) | `status` (`version`) |

## Typical tasks

**Migrate from another proxy application.** `linker profile detect` / `detect_profiles` lists
local configurations using metadata only. Choose its ID; paths and configuration contents are
not API inputs. Preview with `linker profile migrate --from <id> --dry-run` /
`migrate_profile {id, dry_run: true}`, then apply with the returned `preview_id` (CLI:
`--preview <preview_id>`). The source must be unchanged and the preview expires after ten
minutes. Migration uses the existing Surge/Clash importer and saves a recovery point first;
the source application files are never changed. CLI without `--preview` validates a fresh
preview before importing.

**Make chatgpt.com go through a US node.**
1. `linker node list` / `list_nodes` (and `list_regions` if names don't say the country): pick a
   US node, say `us-la-01`. With several, `--via US` picks the fastest US node automatically.
2. `linker route explain --host chatgpt.com` / `explain_route`: see what it uses now.
3. `linker site route --domain chatgpt.com --via node:us-la-01 --dry-run`, then without
   `--dry-run` / `route_site {domain, via: "node:us-la-01"}`.
4. `explain_route` again to confirm. For a whole kind of site use `--category ai`; for one app,
   `linker app route --name ChatGPT --via US` / `route_app`.

**Undo a configuration change.** Before a change the user may want to undo, save a recovery
point: `linker profile checkpoint --reason "..."` / `save_recovery_point` (bulk rule edits, group
changes and restores save one by themselves; Linker keeps the latest ten). To undo:
1. `linker profile list-backups` / `list_profile_backups`: the newest point before the change.
2. `linker profile restore --backup <id>` / `preview_profile_restore {backup_id}`: shows what
   would change and returns a `preview_id` (valid ten minutes). Tell the user what changes.
3. `linker profile restore --apply --preview <preview_id>` / `restore_profile {preview_id}`.

**Test all nodes and pick the fastest.**
- Latency: `linker node test --group Proxy` / `test_latency {group}`; then `get_delays`, and
  `linker group select --group Proxy --member <fastest>` / `select_node`.
- Real download speed (better, ~1 MB per node): `linker node speed` / `pick_fastest` moves the
  automatic groups to the fastest line.
- One site slow or unreachable through Auto: `linker group probe --group Auto --dest host:443` /
  `probe_group {group, dest}` times a TLS handshake to that site through every member and shows
  the member Auto uses for it now, and why. Nothing is recorded.

**Home Wi-Fi direct, the office through one line.** On that network:
`linker netpolicy set --name Home --here --mode direct` / `set_network_policy {name, here: true,
mode: "direct"}` (matches this network's router; macOS hides Wi-Fi names without Location
permission, so prefer the router). `--select Proxy=jp-01` picks a line instead. It overlays the
user's own settings and is never saved as theirs. Remove with `netpolicy remove` /
`remove_network_policy`.

**Is the subscription about to expire / how much data is left?** `linker sub list` /
`list_subscriptions`: `usage.remaining`, `usage.days_left`, `usage.alert` (expired, exhausted,
expiring, low). Update now: `linker sub update` / `update_subscriptions`. Clean node names:
`linker sub preview` then `sub set --exclude "剩余|到期" --rename "^【.*?】=>" --flag` /
`preview_subscription` then `set_subscription` (renamed nodes keep their place in groups and
rules). A provider that refuses Linker (HTTP 403, or an empty or HTML answer) may answer only some
clients: `linker sub set --name air --user-agent "clash-verge/v2.0.0"` (`user_agent`), then
`sub update`.

**Add a Surge module (ad blocking, a service's rules).** A module is rules, hosts and
per-domain DNS servers switched on and off as a whole; its rules go before the user's own.
1. `linker module add --url https://… ` (or `--file x.sgmodule`) / `preview_module {url}` or
   `{text}`: shows rules, sites it routes, which of the user's routes it would decide instead
   (`overrides`) and what was skipped (MITM, scripts, rewrites are never taken). Nothing changes.
2. Tell the user; once they agree: `linker module apply --preview <id>` / `apply_module {preview_id}`.
3. `linker module list` / `list_modules`; `module enable|disable --name` / `set_module_enabled`;
   `module set --name --via US --position 0` / `set_module`; `module remove` / `remove_module`.
Remote modules are checked daily, but a newer version is never used by itself:
`linker module update --name X` / `check_module_update` shows the diff, then apply its
`preview_id`. Policies the module names that Linker lacks (PROXY) go to `via` (default proxy).

**Something fails and the cause is unclear.** Read the log first: `linker log list --level warn`
/ `get_logs {level: "warn"}` (add `source: core` for connections, `q` for a node or site name).
For more detail, `linker settings set --log-level debug` (takes effect at once, connections stay
up), reproduce, read again, then set it back to `info`. For support, `linker diag export` saves a
zip with the version, system, a settings and profile summary, recent logs and errors; it holds no
passwords, UUIDs, tokens or subscription addresses, so it can be shared.

**A load-balancing group, or a chain.**
`linker group set --name Balance --type load-balance --proxies hk-01,jp-01 --strategy consistent-hashing`
/ `set_group {name, type, proxies, strategy}`; send traffic to it with `route_site`, `route_app`
or `add_rule`. A chain (node A connects through B): `linker node via --name A --via B` /
`set_node_via`. `group remove` / `remove_group` is refused while something uses the group; the
error's `details` say what. `set_group` replaces the whole group, so to change one setting read it
first with `linker group config` / `group_config` and send it back changed. `linker group rename
--name Old --to New` (`set_group` with `old_name`) renames a group, and the groups, rules,
listeners, chains, network policies, overrides and saved choice that name it follow.

**A second proxy port that routes differently (listeners).** A listener is an extra local port
(mixed, socks or http) whose connections use a sub-rule table (`sub_rules` in the profile, in the
syntax of the rules; one without MATCH falls back to the main rules), one policy, or the main rules:
`linker listener add --name work --listen 127.0.0.1:7920 --rules work --dry-run` / `set_listener`.
`0.0.0.0` opens it to other devices: give `--user` and `--password`, or tell the person the result's
warning (anyone on the network can use it). Rules can also test the way in: `IN-NAME`, `IN-PORT`,
`IN-TYPE`, and `SUB-RULE,(CONDITION),TABLE` hands matching traffic to a table. Check with
`linker route explain --host H --listener work` / `explain_route {listener}`: it says which table and
rule matched, or that it fell back to the main rules. Listeners apply in rule mode only.

**Changes that survive subscription updates and imports (overrides).**
Fix a provider's nodes the same way every time (an SNI, certificate checks, a chain), drop or add
nodes, or keep rules and groups across a Clash/Surge import: an override, not a profile edit.
`linker override list` / `list_overrides` shows them with warnings; `linker override set --file o.yaml --dry-run`
/ `preview_override` (or `set_override` with `dry_run`) shows the diff first: nodes, groups, rules,
and `insecure` nodes whose certificate checks it turns off (say so to the person). Then
`set_override` without `dry_run`; `linker override enable` / `linker override disable` / `enable_override`, `linker override move --name X --to 0` / `move_override` (order matters; the diff lists moved rules), `linker override remove` /
`remove_override`. Overrides cannot change secrets, the server, the main group or the final MATCH.
A Clash Verge Rev override file (rules/proxies/proxy-groups sequence or Merge): `linker override import-cvr --file f.yaml --dry-run` /
`import_cvr_override` with `dry_run`; show the diff, `skipped` and `insecure` first.

## Change things (preview with --dry-run first)

The desktop app uses Rules for configuration and Requests for observation. App/site commands remain compatible. New rules default to before MATCH; existing identical conditions keep their position. Use the preview/apply flow to review shadowing and representative route changes; use move explicitly to reorder. A request can open its matched rule only when its recorded runtime reference still matches the current configuration.

| What | CLI | MCP |
|---|---|---|
| Switch a group's member (live) | `linker group select --group Proxy --member "Tokyo 02"` | `select_node` |
| Use one subscription's lines only (main group and its auto group) | `linker sub use --name tapnow` (`manual`, `all`) | `use_subscription` |
| Route a site, a kind of site, or everything else | `linker site route --domain openai.com --via auto` | `route_site` |
| Route one app (all its processes) | `linker app route --name ChatGPT --via US` | `route_app` |
| Block an app when Linker is off (Windows; it gets no network unless Linker carries it, also after Linker quits; loopback and the LAN stay open; asks for administrator rights; only when the user asks) | `linker app block --name Discord --dry-run` / `linker app unblock --name Discord` / `linker appblock status` / `linker appblock sync` (after an app update) / `linker appblock clear` | HTTP `POST /v1/appblock` |
| Route a LAN device | `linker device route --ip 192.168.1.20 --via direct` | `route_device` |
| Name a LAN device | `linker device name --mac 02:00:00:00:00:01 --name TV` | `name_device` |
| Gateway mode on this Mac/PC: LAN devices that set this computer as gateway and DNS go through Linker (needs enhanced mode; no authentication, only on a trusted network, only when the user asks) | `linker device gateway on --dry-run` / `linker device gateway off` / `linker device gateway status` | `set_gateway_mode` |
- `linker device gateway power --keep-awake true --dry-run` previews idle-sleep prevention only while the desktop gateway works; `linker device gateway power --keep-awake false` turns it off. `--keep-lid-awake true|false` is separate and macOS-only: requires a current Helper, changes system-wide sleep, increases heat/battery use; never put a running Mac in a bag. Both default off. Status reports preferences, held state and failures.

| Router mode: capture every LAN device (Linux router, daemon as root; only when the user asks) | `linker gateway on --interface br-lan --dry-run` / `gateway off` | `set_router_mode` |
| Preview and apply a rule draft | `linker rule preview --kind add --rule "DOMAIN-SUFFIX,example.org,Proxy"`, then `linker rule apply --preview-id <id>` | `preview_rule_edit` / `apply_rule_edit` |
| Add / check / change / move / remove a rule | `linker rule add/check/set/move/remove` | `add_rule` / `check_rule` / `update_rule` / `move_rule` / `remove_rule` |
| Subscribe to a rule list; update; remove | `linker rulelist add/update/remove` | `add_rule_list` / `update_rule_lists` / `remove_rule_list` |
| Downloaded rule sets and GeoIP/GeoSite data: when updated, size, last error; update now (a failed download keeps the old copy) | `linker ruleset list`, `linker ruleset update [--name …] [--dry-run]` | `list_rule_sets` / `update_rule_sets` |
| Add, replace, rename or remove a policy group | `linker group set/rename/remove`, `linker group config` | `set_group` (`old_name` renames) / `remove_group`, `group_config` |
| Give the main group an automatic "fastest line" group when it has none | `linker group add-auto` | `add_auto_group` |
| Chain a node through another | `linker node via --name A --via B` | `set_node_via` |
| Display name for a node | `linker node nickname --name N --nickname "Home TW"` | `set_nickname` |
| Import nodes (links, base64, Clash YAML) | `linker node import --text "vless://..."` | `import_nodes` |
| Remove nodes | `linker node remove --name N` | `remove_nodes` |
| Profile lines a subscription also serves (copied in by a whole-config import or a migration); remove the copies, references follow (ask first) | `linker node duplicates`, `linker node dedupe --dry-run` | `list_duplicate_nodes` / `remove_duplicate_nodes` |
| Replace nodes, groups and rules with a Surge .conf (saves a recovery point first; preview with --dry-run) | `linker profile import-surge --file surge.conf --dry-run` | `import_surge_profile` |
| Same with a Clash or mihomo YAML | `linker profile import-clash --file config.yaml --dry-run` | `import_clash_profile` |
| Read the whole profile YAML (secrets hidden); validate an edited copy without saving | `linker profile get` / `profile check --file p.yaml` | `get_profile` / `check_profile` |
| Replace the whole profile with an edited YAML (check it first; `--revision` from `profile get` refuses a stale edit) | `linker profile set --file p.yaml --revision R --dry-run` | — |
| The sing-box config the profile compiles to (contains secrets: never print it) | `linker profile compile` | — |
| Print or install this skill | `linker skill show` / `skill install` | — |
| Password of the LAN web UI on a router (a person chooses it; pipe it in, never on the command line) | `linker web password` | — |
| One-time sign-in link for the LAN web UI (works once within 60 s, without the password; it is a credential: give it only to the person, never paste it anywhere else) | `linker web login-link` | — |
| Install, upgrade or remove Linker as a systemd service on a Linux server without a desktop, managed from a browser (needs root; plan it first with `--dry-run`) | `linker server install --password-stdin` · `linker server uninstall` · `linker server status` | — |
| Add / edit / preview / update / remove a subscription | `linker sub add/set/preview/update/remove` | `add_subscription` / `set_subscription` / `preview_subscription` / `update_subscriptions` / `remove_subscription` |
| Switch by network | `linker netpolicy set/remove` | `set_network_policy` / `remove_network_policy` |
| A separate local port with its own routing (a sub-rule table, one policy, or the main rules; rule mode only) | `linker listener list/add/remove` | `list_listeners` / `set_listener` / `remove_listener` |
| Sub-rule tables for listeners and SUB-RULE (no final MATCH: falls back to the main rules) | `linker subrule list/set/remove` | `list_sub_rules` / `set_sub_rules` / `remove_sub_rules` |
| Mode: rule, global, direct | `linker mode set --mode rule` | `set_mode` |
| Enhanced mode (every app, needs the Linker Helper) | `linker tun on` / `tun off` | `set_enhanced_mode` |
| Is the Linker Helper (enhanced mode) installed and answering; install or remove it (needs sudo; only when the user asks) | `linker helper status` / `helper install` / `helper uninstall` | `status` (`helper`) |
| The Linker Helper stopped or restarted unexpectedly (enhanced mode): the end of its crash.log and helper.log, which are root's, without sudo; diagnostics reports carry them too | `linker helper log` | — |
| Enhanced mode runs in an outdated Helper (`status` says `helper_stale`): update it through the app (on macOS 13+ the Helper in the app restarts without a password; otherwise it asks for the administrator password; only when the user asks) | `linker helper update` | — |
| macOS 13+: `status` says `helper_registration: requires_approval`: open System Settings where the person allows the Linker Helper once (they click; you cannot) | `linker helper approve` | — |
| System proxy | `linker sysproxy enable` / `sysproxy disable` | `set_system_proxy` |
| Settings (only the ones given change; on/off ones take `--allow-lan` / `--no-allow-lan`) | `linker settings set --test-url ... --no-allow-lan` | `set_settings` |
| Stop trusting a kind of linker:// link (trust itself is only given in the app, when a link asks) | `linker settings set --quick-links-trusted none` | `set_settings` (`quick_links_trusted`) |
| The app's window (app only): start silently at login; free the window when closed; hide the Dock icon when closed (macOS) | `linker settings set --launch-silently` / `--lightweight-window` / `--hide-dock-icon` (or `--no-…`) | `set_settings` (`launch_silently`, `lightweight_window`, `hide_dock_icon`) |
| The accent colour of the app and the LAN web UI on this computer (mist, sage, mint, clay, mono) | `linker settings set --accent sage` | `set_settings` (`accent`) |
| Turn kinds of notifications on or off | `linker notification set --failover true` | `set_notifications` |
| Route something only for a while (undone by itself) | `linker site route --domain chatgpt.com --via US --for 2h` (also `rule add --ttl`, `app route --for`) | `route_site` / `add_rule` / `route_app` with `for` |
| Modules: list, add (preview, then apply), check for update, on/off, settings, remove | `linker module list` / `module add --url U` + `module apply --preview ID` / `module update --name N` / `module enable\|disable --name N` / `module set` / `module remove --name N` | `list_modules` / `preview_module` + `apply_module` / `check_module_update` / `set_module_enabled` / `set_module` / `remove_module` |
| Temporary rules: list, extend, end now | `linker temp list` / `temp extend --id ID --for 1h` / `temp remove --id ID` | `list_temporary_rules` / `extend_temporary_rule` / `remove_temporary_rule` |
| A hosts entry: a name to fixed IPs or another domain | `linker dns host-set --name router.lan --value 192.168.1.1` / `dns host-remove` | `set_dns_host` / `remove_dns_host` |
| Send one domain's DNS queries to a server of its own | `linker dns policy-add --match corp.example.com --server 10.0.0.53` / `dns policy-remove --match corp.example.com` | `set_settings` (`dns_policy`) |
| Send a lookup through a dedicated outbound | `linker dns resolver-set --name work --url https://1.1.1.1/dns-query --via Work`, then `linker dns policy-add --match example.com --resolver work`; remove references before `linker dns resolver-remove --name work` | `set_settings` (`dns_servers`, `dns_policy`) |
| Start / stop Linker | `linker core start --system-proxy` / `core stop` | `start` / `stop` |
| Close connections | `linker conn close --id ID` / `--all` | `close_connections` |
| Save a recovery point now (to undo what comes next) | `linker profile checkpoint --reason "..."` | `save_recovery_point` |
| Save a backup file of the configuration | `linker profile backup` | `export_profile_backup` |
| Scheduled backups on this computer (on/off, interval, how many kept; restore them like recovery points) | `linker autobackup show` / `autobackup set --enabled --interval 24h --keep 7 --dry-run` / `autobackup run` | `get_auto_backup` / `set_auto_backup` / `run_auto_backup` |
| Upload backups to a WebDAV folder (public by default; credentials only encrypted with a passphrase). Passwords go on stdin, never on the command line; agents do not set them | `linker webdav show` / `webdav set --url https://… --username me --password - --enabled` / `webdav test` / `webdav upload --dry-run` | `get_webdav` / `set_webdav` (no passwords) / `test_webdav` / `upload_webdav_backup` |
| Restore from a WebDAV backup (preview first; apply only what the person approved) | `linker webdav list` / `webdav restore --file <name>` then `linker profile restore --apply --preview <id>` | `list_webdav_backups` / `preview_profile_restore` (`webdav_file`) then `restore_profile` |
| Install an update (only when the user asks) | `linker update install` (or `update download` first, which installs nothing) | `install_update {confirm: true}` |
| Stop the update download under way | `linker update cancel` | `cancel_update` |
| The built-in tailnet: state, login page, this node, peers, exit node, Taildrop folder, the profile's block | `linker tailscale status` | `tailscale_status` |
| Files received over the tailnet and transfers in progress | `linker taildrop list` | `list_taildrop` |
| Stop reminders of new releases: all (`linker settings set --update-reminders=false`; a check asked for still works) or one release | `linker update dismiss --version vX.Y.Z` | `set_settings {update_reminders: false}` |
| Linker's built-in AI assistant (the person's own API key; its changes are proposals the person applies). Set up and ask only when the user asks; keys go on stdin, never on the command line; never apply a proposal for the person | `linker assistant show` / `assistant set --provider anthropic --model claude-sonnet-5-5` / `assistant set-key --provider anthropic --key -` / `assistant remove-key` / `assistant ask --text "…"` / `assistant list` / `assistant get --id ID` / `assistant cancel --id ID` / `assistant remove --id ID` / `assistant apply --proposal ID` / `assistant reject --proposal ID` | — |

Rule format: `TYPE,VALUE,POLICY`. `linker rule types` / `rule_types` lists the types (DOMAIN,
DOMAIN-SUFFIX, PROCESS-NAME, SUBNET, AND/OR/NOT, ...). Policies are group names, node names,
DIRECT or REJECT. A rule for the same type and value replaces the old one.

**Use the built-in tailnet (Linker is a tailnet node itself).** It needs a `tailscale` block in
the profile; `linker tailscale status` / `tailscale_status` shows its state, this node, the peers,
the exit node, the Taildrop folder and the block itself.
- Settings: `linker tailscale set --control-url https://… --hostname mac --accept-routes on --advertise-routes 192.168.1.0/24 --allow-local-ports 8080 --taildrop-dir ~/Taildrop --dry-run` /
  `set_tailscale` (only the fields given change, a list replaces its list, and `off: true` removes
  the block while this computer's node identity stays).
- Login: `linker tailscale login` / `tailscale_login` returns the login page for the user to open.
  A login key is never given to an agent and never passed on a command line: the user runs
  `linker tailscale login --auth-key-stdin < key.txt` themselves.
- Exit node, live: `linker tailscale exit-node --peer <device>` / `set_tailscale_exit_node`
  (`--none`, or an empty peer, uses none).
- Leaving: `linker tailscale logout` / `tailscale_logout` deletes this computer's node identity.
- Taildrop: `linker taildrop send --peer <device> --file <path>` /
  `send_taildrop {peer, path, confirm: true}` (the file leaves this computer, so it needs
  `confirm`; `dry_run` checks first); `linker taildrop delete --name <file>` / `delete_taildrop`;
  `linker taildrop cancel --name <file>` stops a transfer in progress.
- Every online tailnet peer is a device: `linker device list` / `list_devices` shows it with
  `source: tailnet`, and `linker device route --ip <tailnet address> --via TAILNET` routes it.

## Working rules

- Read `status` first. If exit code 6, Linker is not running: ask the user to open it.
- Explain a route (`route explain`) before changing rules, and confirm after.
- Use `--dry-run` (`dry_run: true`) for anything you are unsure about: its `changes` list says item
  by item what would be added, removed or updated. Most changes also save a recovery point you
  can return to.
- Changes answer `changed: false` when there was nothing to do, so repeating one is safe;
  importing the same nodes again adds nothing, and removes take `--if-exists` (`if_exists`).
- Do not stop Linker, close connections, turn off the system proxy or remove nodes, groups and
  subscriptions unless the user asked: it cuts their network.
- Install updates only when the user asked for it.
- Never print subscription URLs, tokens or node passwords; Linker masks them by default. Keep a
  subscription, module or rule-list address out of the command line: pipe it in with `--url -`
  (`printf '%s\n' "$SUB_URL" | linker sub add --name air --url -`) or use `--url-file`.
- Per-app rules (PROCESS-NAME) see apps that use the system proxy, or every app in enhanced mode.

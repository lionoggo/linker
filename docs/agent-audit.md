# Agent audit: can an agent do everything the app does, and is the CLI agent-friendly?

Status: written 2026-12-03 against `main` at a8d0bc4. All 16 fixes of section 3 are merged (#115–#131); see [Fix status](#fix-status). The sections below describe Linker as it was at the audit.

Two questions:

- **A.** Can an agent do everything a person can do in the app?
- **B.** Is the `linker` CLI agent-friendly, measured against the ten principles of [agent-cli-guide](https://github.com/Johnixr/agent-cli-guide)?

Method:

- Every `/v1` route registered in `internal/daemon/server.go` (100 method+path routes, 95 distinct paths) was cross-checked against four things:
  - the paths the web UI calls (`web/src`);
  - the paths the CLI calls (`internal/cli`, `internal/client`);
  - the paths the MCP server calls (`internal/mcp`);
  - the tray actions (`internal/traymenu`), the app-only routes in `cmd/linker-app`, and the `linker://` actions (`internal/quickaction`).
- After that path-level pass, the request fields were compared for the places where a single route carries many settings (`PATCH /v1/settings`).
- The CLI was built with `make build` and run on Linux:
  - against a daemon on a temporary `--home` and test ports (API 19601, proxy 19602);
  - with 2,000 dummy nodes for the output-size checks;
  - with a separate empty home for the "daemon not running" case.
- All quoted output below comes from those runs.

## Summary

- **A: mostly yes.**
  - The CLI covers the API almost completely: 90 of the 95 paths, and every path the web UI uses except one cosmetic read (`/v1/regions`) and the download-only update step.
  - The MCP server has 87 tools and is behind the CLI. It cannot turn router mode on or off, read or replace the profile YAML, import a Clash config, or cancel an update.
  - A few settings that the Settings page writes have neither a CLI flag nor an MCP field: `browser_listen` and `quick_links_trusted`.
  - Every remaining app-only item is deliberately for people: confirming a `linker://` link, asking the OS for notification permission, restarting the app after an update, copying to the clipboard and opening the window.
- **B: good foundation, and several principles are only partly met.**
  - Already in place:
    - noun-verb commands, long flags only, and JSON output whenever stdout is not a terminal;
    - JSON errors with `error`, `message`, `suggestion` and `retryable`;
    - documented exit codes, including 10 for a successful dry run;
    - `--dry-run` on 51 commands, `linker schema`, and no prompts or pagers.
  - Gaps:
    - **Help:** group help (`linker node --help`), `linker help <cmd>` and `--version` all fail.
    - **Global flag errors:** these are plain text, not JSON.
    - **Large output:** reads are unbounded. `node list` printed 391 KB with 2,000 nodes, and the MCP tool `list_nodes` returned 311 KB.
    - **Schema:** `linker schema` can only print the whole tree (57 KB) and has no value lists for flags.
    - **Dry run:** the output is a one-line summary, not the list of changes.
    - **Idempotency:** `node import` is not idempotent, and repeated removes fail with exit 3.
    - **Missing `--dry-run`:** several commands that change state have none.
    - **Wrong error class:** an invalid value for a flag exits 5 and suggests running `linker profile check`, which doesn't help.

## Fix status

Every fix in section 3 is merged, each in its own PR.

| # | Fix | PR |
|---|---|---|
| 1 | MCP parity: `set_router_mode`, `get_profile`, `check_profile`, `import_clash_profile`, `cancel_update` | #115 |
| 2 | Bounded reads: `node list --source --q --limit`, `status --brief`, the same for MCP | #116 |
| 3 | Usage errors as JSON, enums checked by the CLI, `mode` error suggestion | #117 |
| 4 | `linker <noun> --help`, `linker help <noun> [verb]`, `--version` | #118 |
| 5 | Duplicate-aware `node import`; `--if-exists` on removes | #121 |
| 6 | `changed` on every change result | #120 |
| 7 | `--dry-run` on select, start, stop, speed pick, close, export | #122 |
| 8 | `--url -` and `--url-file` keep tokens out of argv | #123 |
| 9 | `retryable` only when waiting helps | #124 |
| 10 | `linker schema --command/--noun/--brief`, `schema_version`, more enums | #125 |
| 11 | `changes` list on profile changes | #131 |
| 12 | `settings set --browser-listen/--quick-links-trusted`; on-off flags; settings cannot grant link trust | #127 |
| 13 | Help leads with examples; root help grouped | #130 |
| 14 | SKILL.md names every CLI command, with a test | #126 |
| 15 | `node regions`, `update download`; exports refuse credential folders | #128 |
| 16 | Aliases `profile show`, `profile backups`; aliases in the schema | #129 |

Found and fixed along the way:
- **#116:** the MCP `query()` helper appended each call's query string to the path it captured, so a second call to `list_requests`, `get_stats`, `get_usage_series`, `get_delays` or `list_notifications` reused the first call's filters.
- **#127:** any API client could grant `linker://` link trust through `PATCH /v1/settings`. Trust is now given only in the app's confirmation.

### Compatibility changes

Everything else is additive: new commands, flags and response fields.

| PR | Change |
|---|---|
| #117 | A value outside a flag's fixed set exits 2 (it was 5). `POST /v1/mode` answers an unknown mode with `bad_request` (it was `invalid`). |
| #121 | `node import` skips a node the profile already has instead of adding `<name> 2`. When every node is a duplicate, the answer is a Change with `changed: false` (it was copies, or `bad_request` for an empty import). |
| #123 | In the schema, `--url` of `sub add` and `rulelist add` is no longer marked required (`--url-file` can stand in); the CLI still requires one of them. |
| #124 | Errors that need an action first now say `retryable: false`, among them "daemon not running" and "core not running". Codes and exit codes are unchanged. |
| #127 | `PATCH`/`PUT /v1/settings` refuses a `quick_links_trusted` kind that is not trusted now. Twelve on-off flags of `settings set` and `notification set` have schema type `on-off` (it was `string`); `--name true\|false` still works. |
| #128 | `node export --output` and `profile backup --file` refuse paths in `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.azure`, `~/.kube`, `~/.docker` and `~/.config/gcloud` (exit 2). |
| #130 | Command help shows examples before flags instead of one example after them. |

## 1. Gap table (App vs CLI vs MCP)

The table is ordered by how much each gap matters to an agent. ✓ means present, ✗ means missing, and "—" means not applicable.

| # | Capability | App entry | API | CLI | MCP | Recommendation |
|---|---|---|---|---|---|---|
| 1 | Router mode on/off | Devices page (router) | `POST /v1/gateway` | ✓ `gateway on/off` | ✗ | Add an MCP `set_router_mode` tool with `enabled`, `interface` and `dry_run`. It is the main switch of the OpenWrt edition (LNK-69). |
| 2 | Read the profile YAML | Settings › Profile | `GET /v1/profile` | ✓ `profile get` | ✗ | Add an MCP `get_profile` tool, read-only, with secrets masked. Without it, an MCP agent cannot see constructs that have no dedicated tool. |
| 3 | Replace or validate the profile | Settings › Profile editor | `PUT /v1/profile`, `POST /v1/profile/check` | ✓ `profile set/check` | ✗ | Add MCP `check_profile` and `set_profile`. `set_profile` should require `revision` and support `dry_run`, and the description should say a recovery point is saved first. |
| 4 | Import a Clash/mihomo config | Getting started, Settings | `POST /v1/profile/import-clash` | ✓ | ✗ (only `import_surge_profile` exists) | Add an MCP `import_clash_profile` tool that mirrors the Surge one. |
| 5 | Bounded reads of lines and status | Lines page (search, source filter) | `GET /v1/nodes`, `GET /v1/status` | ✗ filters (no `--source`, `--q` or `--limit`) | ✗ filters | Add filters and a limit to `node list`/`list_nodes` and a compact status. See P3. |
| 6 | Cancel an update download | Settings › Version | `POST /v1/update/cancel` | ✓ `update cancel` | ✗ | Add an MCP `cancel_update` tool. |
| 7 | Download an update without installing | Settings › Version | `POST /v1/update/download` | ✗ (`update install` downloads and installs) | ✗ | Add `update download`. Low priority, because install already covers the agent case. |
| 8 | Browser-extension listen address | Settings › Browser extension | `PATCH /v1/settings` `browser_listen` | ✗ | ✗ | Add `settings set --browser-listen` and the MCP field. |
| 9 | Revoke trust for `linker://` links | Settings › Quick links | `PATCH /v1/settings` `quick_links_trusted` | ✗ | ✗ | Add `settings set --quick-links-trusted` (a list, or `none`) and the MCP field. Agents should be able to revoke trust but not grant it (see "Intentionally app-only"). |
| 10 | LAN web UI password | — (router web) | none: the CLI writes `web-password` in the home | ✓ `web password` (stdin) | ✗ | Keep it out of MCP, because it is a credential. In SKILL.md, say that a person sets it with the CLI. |
| 11 | Cached exit regions | Lines page flags | `GET /v1/regions` | ✗ (only `node locate`, which measures) | ✓ `list_regions` | Add `node regions` (read the cache, no measuring), or a `--cached` flag on `node locate`. |
| 12 | Install the helper from the UI | Enhanced mode prompt | `POST /v1/helper/install` | ✓ `helper install` (local, sudo) | — (`set_enhanced_mode` reports what is missing) | No change. |

Covered everywhere, including the recently added features:

- **Current subscription:** `sub use` / `use_subscription`.
- **Temporary lines:** `app route`/`site route` with `--for`/`--until`, and `temp list/extend/remove` with the matching MCP tools.
- **Updates:** `update check/install`.
- **Devices page:** `device list/route/setup` / `list_devices`, `route_device`, `get_lan_setup`.
- **Policy groups, rules, rule lists, modules, DNS, network policies, notifications, backups and restore, and migration.**
- **Every tray action:**
  - start/stop → `core start/stop`;
  - system proxy → `sysproxy enable/disable`;
  - enhanced mode → `tun on/off`;
  - mode → `mode set`;
  - line → `group select`;
  - current subscription → `sub use`;
  - an app's or a site's line ("Apps & Sites") → `app route` / `site route`;
  - test → `node test`.
- **`linker://` actions:**
  - `mode` → `mode set`;
  - `select` → `group select`;
  - `route` → `site route --for`;
  - `open` is UI navigation only.

Intentionally app-only. These are for the person at the screen, and no change is recommended:

- Confirming a pending `linker://` link (`/v1/app/action`). This prompt exists so that other programs cannot act without the person's consent. An agent uses the API directly instead.
- Asking the OS for notification permission (`/v1/app/notifications/authorize`).
- Restarting the app (`/v1/app/restart`) and installing a downloaded update. `update install` hands off to the app.
- Tray "copy proxy command" (clipboard), "open window" and "quit".

SKILL.md: every MCP tool is named, and `TestSkillNamesEveryTool` enforces this. The CLI side has no such check. 24 of the 110 command paths don't appear literally in SKILL.md, for example `gateway on/off`, `profile get/set/compile`, `profile import-clash`, `rule set/move/remove`, `dns policy-add/remove`, `update cancel` and `web password`. Some of them are covered by a nearby mention such as "module enable/disable". A test like the MCP one would keep the skill complete.

## 2. agent-cli-guide, principle by principle

| # | Principle | Verdict | Evidence |
|---|---|---|---|
| 1 | Noun-verb command structure | Mostly conforms | See 2.1. |
| 2 | Long flags first | Partial | See 2.2. |
| 3 | Structured output as API contract | Partial | See 2.3. |
| 4 | TTY-aware behaviour | Conforms | See 2.4. |
| 5 | Dry-run for side effects | Partial | See 2.5. |
| 6 | Semantic exit codes | Mostly conforms | See 2.6. |
| 7 | Input validation and schema introspection | Partial | See 2.7. |
| 8 | Idempotent operations | Partial | See 2.8. |
| 9 | Actionable error messages | Mostly conforms | See 2.9. |
| 10 | Help text is the agent's brain | Partial | See 2.10. |

### 2.1 Noun-verb command structure: mostly conforms

- **Conforms:**
  - All 110 commands are `noun verb` and declared once in `commands.go`.
  - Verbs are reused: list/set/remove/add, on/off.
  - There is no prefix matching: `linker frobnicate` is rejected and `sub` is an explicit alias.
- **Deviations:**
  - Several verbs are spelled differently for reading one thing: `show` (settings, traffic, network, dns, stats), `get` (profile only) and `list`.
  - Some verbs carry a noun: `dns host-set`, `dns host-remove`, `dns policy-add`, `dns policy-remove` and `profile list-backups`.
  - Updates are named inconsistently: `rule set` replaces by index, `sub set` modifies, and `profile set` replaces the whole file.

### 2.2 Long flags first: partial

- **Conforms:**
  - Every flag is long; `-h` is the only short form.
  - The one real password is not a flag. `web password` reads stdin or a prompt and fails fast without input:
    `{"error":"bad_request","message":"no password given","suggestion":"type it when asked, or pipe it: printf '%s\n' \"$PW\" | linker web password",...}` (exit 2).
- **Deviations:**
  - **Missing GNU names:**
    - `linker --version` fails: `flag provided but not defined: -version`, exit 2, and not JSON.
    - `--verbose` exists only on `route explain`.
    - There is no `--quiet`.
    - `--output` exists only on `node export`.
  - **Two styles for booleans:**
    - Switches: `--no-update`, `--no-rename`, `--secrets`.
    - String values: `settings set --allow-lan` requires a value and fails with `"--allow-lan must be true or false"`.
    - Help prints `--no-update <bool>`, which suggests that it needs a value. It doesn't.
  - **Secrets in arguments:**
    - Subscription URLs usually contain an account token.
    - Module and rule-list URLs sometimes do.
    - `sub add --url` puts them in argv, where `ps` and shell history can see them.

### 2.3 Structured output as API contract: partial

- **Conforms:**
  - JSON on stdout whenever stdout is not a terminal; `--json` forces it.
  - Errors and diagnostics go to stderr.
  - Change results share one shape: `dry_run`, `applied`, `revision`, `reloaded`, `summary`, `summary_code`, `summary_args`.
  - AGENTS.md requires API compatibility ("keep old clients working").
- **Deviations:**
  - **Unbounded output.** With 2,000 nodes:

    | Command | Size |
    |---|---|
    | `node list` | 391,300 bytes |
    | `profile get` | 312,674 bytes |
    | `status` | 39,618 bytes (it embeds every group with all of its members) |
    | `group list` | 35,043 bytes |
    | MCP `list_nodes` | 311,303 bytes in one response |

    Only `request list` has `--limit`. `node list --limit 5` fails with `flag provided but not defined: -limit`.
  - **No other formats:** there is no `--format table|csv|ndjson`, so output is either the human view or JSON.
  - **No version marker:** there is no JSON schema version in output or in `linker schema`.

### 2.4 TTY-aware behaviour: conforms

- **Conforms:**
  - With a non-terminal stdout, output is JSON (the stdout-is-a-character-device check in `internal/cli/cli.go`).
  - The human view never uses colours, so `NO_COLOR` and `TERM=dumb` are trivially honoured.
  - There is no pager.
  - The only prompt is `web password`, which reads stdin when stdin is not a terminal and fails fast when stdin is empty.
  - `module add` and `module update` only preview unless `--yes` is given.
- **Note:** nothing needs `--no-interactive` today. If prompts are ever added, add `--yes` everywhere.

### 2.5 Dry-run for side effects: partial

- **Conforms:**
  - 51 commands accept `--dry-run`, and a successful dry run exits 10. Example:
    `linker rule add --rule DOMAIN-SUFFIX,example.com,DIRECT --dry-run` exits 10 with `{"dry_run":true,"applied":false,"summary":"rule \"DOMAIN-SUFFIX,example.com,DIRECT\" added at 0",...}`.
  - Previews with real detail exist for `sub preview`, `module add`, `profile restore --preview` and `profile migrate --preview`.
- **Deviations:**
  - **Dry runs say what, not exactly what changes.** `profile set --dry-run` prints `"summary": "profile replaced"`. `node remove --dry-run` prints `"removed 1 node(s)"` without naming the groups and rules it would also edit. The guide asks for the precise list of what would be created, changed or deleted.
  - **Commands that change state but have no `--dry-run`:**
    - `group select`: `--dry-run` gives `flag provided but not defined: -dry-run`, exit 2.
    - `core start/stop`.
    - `node speed`, which moves speed-picked groups.
    - `sub update`, `rulelist update`, `conn close`.
    - `update install/cancel`, `profile checkpoint`.
    - `node export --output`, which writes a file.
  - **No `--force` in a terminal for destructive commands** (`sub remove`, `node remove`, `profile set`). Linker relies on recovery points instead: `group set` and `profile migrate` save one first and `profile checkpoint` makes one on demand (whether `profile set`, `node remove` and `sub remove` save one first was not verified). That is a defensible design, but the guide wants it stated. Recommendation: document it rather than add prompts.

### 2.6 Semantic exit codes: mostly conforms

- **Conforms:**
  - The codes are documented in `--help` and in `linker schema`: 0 ok, 1 internal, 2 usage, 3 not found, 4 auth, 5 invalid/conflict, 6 daemon/core unavailable, 7 unsupported, 10 dry run ok.
  - Observed:

    | Case | Result |
    |---|---|
    | Daemon not running | exit 6, `retryable: true` |
    | `group select --group Nope` | exit 3 |
    | Unknown flag | exit 2 |
    | `sysproxy disable` on headless Linux | exit 7 |

- **Deviations:**
  - **Invalid and conflict share 5.** The guide gives conflict its own code and uses 2 for bad arguments.
  - **A bad enum value is classed as invalid profile data, not a usage error.** `mode set --mode turbo` exits 5 with `"suggestion":"fix the profile; `linker profile check` shows every problem"`. The suggestion is wrong for this case; it should be exit 2 with the allowed values.
  - **`retryable: true` for something that is not transient.** `node test` with the core stopped returns `{"error":"unavailable","message":"core is not running","suggestion":"run `linker core start` first","retryable":true}`. Retrying without acting will not help.

### 2.7 Input validation and schema introspection: partial

- **Conforms:**
  - Subscription URLs must be http or https: `javascript:alert(1)` and `file:///etc/passwd` are refused (exit 2).
  - Module URLs must be https.
  - Required flags are checked: `--member is required`, exit 2.
  - Integers are checked: `--timeout-ms abc` exits 2.
  - Unexpected positional values are refused with `values go in long flags`.
  - `linker schema` lists every command, flag, type, default, "required", example and dry-run marker, plus the exit codes and rule types.
- **Deviations:**
  - **No value domains in the schema.** For example, `mode set --mode` has `"usage": "rule, global or direct"` but no `enum`. The MCP schema for `set_mode` does have the enum, but only 2 of 87 MCP tools declare enums.
  - **Whole-tree schema only.** `linker schema` prints 56,662 bytes at once, and neither `linker schema --command "mode set"` nor `linker schema mode set` works. The guide asks for on-demand schema per command.
  - **No path checks on output files.** `node export --output /root/.ssh/linker-audit-out.yaml` wrote into `~/.ssh` (removed again after the test).
  - **Credentials in URLs pass silently.** `https://user:pass@…` is accepted. That may be legitimate for subscriptions, but such URLs are secrets in argv (see P2).
  - **Repeated non-repeatable flags:** the last one wins silently, as in `mode set --mode rule --mode global`.

### 2.8 Idempotent operations: partial

- **Conforms:**
  - `rule add` with an identical rule replaces it: the revision is unchanged and the summary is `"added at 0, replacing …"`.
  - `group set` is declarative (add or replace).
  - `tun off`, `core stop` and `mode set` can be repeated safely.
- **Deviations:**
  - **`node import` duplicates.** Importing the same link twice produced `"imported": ["Audit1 2"]`, a second copy.
  - **Removes are not idempotent.** A second `rule remove` or `group remove` exits 3 (`rule not found`, `no group "G1"`), and there is no `--if-exists`.
  - **"Nothing changed" looks like a change.** It returns `"applied": true` with the same revision, and there is no `changed` field to tell an agent that nothing happened.
  - **No idempotency key:** non-idempotent calls such as `node import` and `sub add` have no `--idempotency-key`.

### 2.9 Actionable error messages: mostly conforms

- **Conforms:**
  - Command errors are JSON on stderr with `error`, `message`, `suggestion` and `retryable`, and many add `reason_code` and `reason_args`.
  - Example: `{"error":"not_found","message":"group \"Proxy\" has no member \"Nope\"","suggestion":"members: DIRECT","retryable":false}`.
- **Deviations:**
  - **Global flag errors are plain text.** `linker --bogus status` gives `flag provided but not defined: -bogus`, which is not JSON.
  - **Some errors lack a suggestion:** `{"error":"bad_request","message":"url must be http or https","retryable":false}`.
  - **Some errors don't echo the input:** `rule not found` doesn't repeat the rule text.

### 2.10 Help text is the agent's brain: partial

- **Conforms:**
  - Per-command help is short (9–19 lines), marks `(required)`, shows types and defaults, mentions `--dry-run (exit 10)`, and ends with an example.
  - `-h` and `--help` both work on a command.
  - The root help lists every command with one line each, plus the exit codes.
- **Deviations:**
  - **Group help fails.** `linker node --help` exits 2 with `unknown command "node --help"`.
  - **`linker help node test` fails** with `unknown command "help node test"`.
  - **Few examples.** Only 40 of the 110 commands have an example, and none has the 2–3 realistic examples the guide asks for.
  - **Value domains appear only in prose** (`rule, global or direct`), not as `--mode rule|global|direct`.
  - **Root help is long.** It runs to 118 lines; grouping it by noun would help an agent narrow down.

## 3. Fix list

These are ordered by priority, and each item can go in its own PR. Sizes:

| Size | Meaning |
|---|---|
| S | under half a day |
| M | about a day |
| L | several days |

### P1: agents are blocked or misled

| # | Fix | Size |
|---|---|---|
| 1 | MCP parity, part 1: `set_router_mode` (gateway), `get_profile`, `check_profile`, `import_clash_profile`, `cancel_update`. Add tests and SKILL.md rows. | S |
| 2 | Bounded reads: `node list --source --q --limit` and the same fields on MCP `list_nodes`. Add `status --brief` without member lists, or cap members per group with a count. | M |
| 3 | Usage errors in the CLI: global flag errors as JSON; enum validation in the CLI before the API call (exit 2, allowed values in the suggestion). In the daemon, `mode` enum errors should not suggest `profile check`. | S |
| 4 | Help entry points: `linker <noun> --help` (group help listing its verbs), `linker help <noun> [verb]`, and `linker --version`. | S |

### P2: robustness and safety

| # | Fix | Size |
|---|---|---|
| 5 | Idempotency: `node import` skips a node identical to an existing one (same server, port, type and credentials) and reports it as `skipped`. Add `--if-exists` on `rule remove`, `group remove`, `node remove`, `sub remove`, `module remove` and `rulelist remove`, which returns exit 0 with `changed: false`. | M |
| 6 | Add a `changed` boolean to every change result (same revision means false). This is a non-breaking API field; update docs/api.md. | S |
| 7 | Add `--dry-run` on `group select`, `core start/stop`, `node speed`, `conn close` and `node export --output`. | S |
| 8 | Keep secrets out of argv: `sub add/set --url-file` or `--url -` (stdin), and the same for `module add` and `rulelist add`. | S |
| 9 | Correct `retryable` values: `core is not running` and other errors that need an action become `retryable: false`. Audit every place that sets `retryable`. | S |

### P3: precision

| # | Fix | Size |
|---|---|---|
| 10 | Schema: an `enum` on flags with fixed values (mode, type, format, by, range, via kinds); `linker schema --command "<noun> <verb>"` for a single command; a `schema_version`. | M |
| 11 | Structured dry runs: add a `changes` list (`[{action, kind, name}]`) to change results, starting with `profile set`, `node remove`, `group remove`, `sub remove` and `profile import-*`. | L |
| 12 | Settings parity: `settings set --browser-listen`, `--quick-links-trusted` (revoke only), and the same MCP fields. Make the boolean flags of `settings set` accept the bare `--allow-lan` and `--no-allow-lan` while keeping `true|false`. | S |
| 13 | Help depth: 2–3 examples on the 30 most used commands; value domains in flag help (`--mode rule|global|direct`); root help grouped by area. | M |
| 14 | SKILL.md completeness test for CLI commands, like `TestSkillNamesEveryTool`, and rows for the 24 missing commands. | S |
| 15 | Small additions: `node regions` (cached exit regions without measuring), `update download`, and a refusal to write `node export --output` and `profile backup --file` into `~/.ssh`, `~/.gnupg` or other dot-directories with credentials. | S |
| 16 | Naming consistency, with aliases so nothing breaks: `profile show` as an alias of `get`, and `profile backups` as an alias of `list-backups`. Document `show` for one thing and `list` for many. | S |

Deliberately not recommended:

- An MCP tool for the LAN web password.
- MCP or CLI paths that confirm `linker://` links or grant link trust.
- Terminal confirmation prompts for destructive commands (recovery points cover them; document this).

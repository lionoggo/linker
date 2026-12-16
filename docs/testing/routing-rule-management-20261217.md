# Unified rule management implementation and validation

Date: 2026-12-17. Source baseline: `v0.3.15-21-g43c841f`. Embedded core: sing-box `v1.14.6`.

## Delivered behavior

The desktop has one Rules page for configuration and one Requests page for observation. Apps and Sites are removed from navigation; old addresses redirect to Requests and Rules. Application information remains available in optional request filters, connection details and advanced rule conditions. The Home page no longer presents a separate application observation list.

New conditions append before the final MATCH. Updating an existing full condition retains its position, including app-route rebuilding and category updates with non-contiguous rows. Reordering is an explicit operation. The preview/apply API provides drafts, conservative shadowing checks, representative offline examples, stale-preview protection and recovery points. Saved configuration and successful runtime loading are reported separately. Undo guards profile, group choices and module state.

Requests retain references from the configuration actually loaded by the core. Old history is not reinterpreted against current rules. A stale or unknown match opens current rules without guessing which row to edit. Effective display numbering is separate from profile indexes used by the API.

PROCESS-NAME explanations now use exact basenames, matching the embedded core. Raw history keeps parenthesized helper names. Only decorated Clash API paths have recognized account suffixes removed.

## Compatibility and rollback

Profile YAML, backup version 1, import and export schemas remain unchanged. Existing rules, app selector groups and order are preserved. Legacy CLI/MCP app/site routing and rule mutation endpoints remain available; omitted add positions now append before MATCH, while explicit positions are still accepted for new conditions. The new rule preview/apply commands and tools are documented alongside the legacy paths.

No configuration migration is needed. Recovery points can undo edits while their guards match. Code rollback needs no data conversion. Older clients that explicitly request position zero can still insert a new condition before existing non-device rules; that is an explicit operation and is not the new default.

## Validation

Passed:

- `GO111MODULE=on GOPROXY=off GOSUMDB=off make vet PKGS='./internal/... ./cmd/linker ./mobile/...'`, including iOS, Android and desktop cross-platform checks.
- `GO111MODULE=on GOPROXY=off GOSUMDB=off make test PKGS='./internal/... ./cmd/linker ./mobile/...'`, with the required sing-box tags and race detection.
- `make web`, including TypeScript checking and the production frontend build.
- iOS and Android shared-string generation and `git diff --check`.
- `make preview-app APP_BUILD_DIR=/tmp/linker-routing-preview-final-20261217`, with strict signature verification.

The temporary GO111MODULE and package-list overrides avoid inherited environment settings and ignored local probe files outside the formal source packages. They do not change global Go settings or remove existing workspace files.

The final browser smoke test uses a fixed copy of the built UI under `/tmp/linker-routing-ui-accepted-20261217`. This prevents a concurrent rebuild from replacing assets while a browser reads them. The final run passed all 148 checks with zero failures (262.6 seconds). Evidence: `/var/folders/h1/c_11jnyn5r399ltn5s9hxvhw0000gn/T/linker-ui-smoke-GqZyeT/log.json` and its `screenshots/` folder. The suite includes all pages in light/dark at 1100/860 pixels, request details, rule editing and undo, explicit shadow resolution, source management, legacy navigation, restore and all three UI languages.

Covered behaviors include stable rule order, duplicate conditions, app rebuilding, explicit moves, category updates, device/module/override interactions, preview invalidation, recovery guards, saved-but-failed reloads, runtime references, legacy CLI/MCP calls and exact helper-name matching. Offline route fixtures verify Claude and Google authentication domains use the proxy while ordinary Google traffic retains DIRECT; both real Chrome Helper names are compared against the embedded matcher, without launching Chrome login or Claude.

## Native validation boundary

An isolated Preview was launched with a temporary LINKER_HOME, separate OS home, free API/listen ports, stopped core, system proxy off and no TUN. Its daemon and native window were present. cua-driver could not read or operate the window because macOS reported `screen_locked`; native interaction acceptance is therefore incomplete. The isolated process was stopped, and a fresh final Preview bundle was built and launched again. Its API confirmed the current dirty build with stopped core and the isolated profile; that final test process was stopped as well. The final Preview bundle retains an isolated stopped-core sample through its local LSEnvironment and is signed again after that test-only packaging setting. The official app and personal configuration were not operated.

No real Claude process, Google login, personal override update, commit, push or worktree creation was performed.

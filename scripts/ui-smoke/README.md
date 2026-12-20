# UI smoke test

`smoke.cjs` runs the built UI (`internal/webui/dist`, the copy embedded in
the app) against a real daemon in Chromium, the way the desktop app does:
one origin serves the UI and forwards `/v1` to the daemon.

```bash
cd scripts/ui-smoke && npm ci && npx playwright install chromium   # once
make ui-smoke                                                       # builds bin/linker, then runs it
UI_SMOKE_DIR=/tmp/ui-smoke make ui-smoke                            # keep output in a known folder
UI_SMOKE_WEB=1 node scripts/ui-smoke/smoke.cjs                      # the LAN web UI (router), after make build
```

With `UI_SMOKE_WEB=1` the daemon also serves its LAN web UI
(`--web-addr`) with a test password, and the browser goes through it instead:
the sign-in page in both themes and widths (`web-login-*.png`), a wrong
password, signing in, every check below with that session, and **Sign out**
in Settings (`web-settings-signout.png`).

`UI_SMOKE_DNS=1` only opens Settings and checks named DNS: add and reference
a resolver, hide the URL path, prevent deleting a referenced resolver,
replace an existing policy without changing its position, require the
full URL to change the outbound, and display `SERVFAIL` from the running
core. It uses a unique Helper label, disables updates and does not turn
on enhanced mode or change the system proxy.

Accent colours (`accent-*` checks): a colour a browser chose before Linker kept it is handed to Linker once, and Linker's wins when it already has one; each colour is chosen in Settings in light and dark at both widths, checking `--accent` on `<html>`, Linker's setting, a second window following it and no sideways scroll; with the system theme the swatches follow a light/dark change; a failed save shows Linker's colour again; the Settings hint is checked in three languages.

Nothing leaves the machine: the daemon gets a temporary home and free
local ports, its nodes point at a local port nobody listens on (the core
starts, traffic goes nowhere), and the update check is pointed at a local
stand-in (`LINKER_UPDATE_API`). It does not touch your real profile.

## Checks

- Every page (Home, Locations, Rules, Requests, Devices, AI, Settings,
  Policies, Stats, Logs, Subscriptions, Diagnostics, Backups, Profile,
  Network audit), in light and dark at 1100 and 860 px wide: no console errors, no
  uncaught page errors, no failed or 5xx requests, no error screen, and
  nothing that scrolls sideways (the page or any scrolling element).
- Switching mode on Home (global, direct, rule), checked against
  `GET /v1/status`.
- Migration from a fake foreign application's home: unreadable entries remain
  visible, previews expose no credentials, checking again invalidates the preview,
  Home can apply a migration with a recovery point, and source bytes/mtime remain
  unchanged. Four `migration-*.png` screenshots are retained for review.
- Surge configuration file detection and dry-run preview in all four display
  combinations, including skipped options, preview invalidation and overflow.
  The four `surge-import-*.png` screenshots are always retained for review.
- Creating and editing generic and logical rules, raw-text outbound authority,
  stable insertion before MATCH, explicit moves, removals and guarded Undo.
- Concurrent insertion/removal during update, remove and move previews: a
  conflicted draft closes without a new preview or mutation; selecting again
  updates only the original condition at its refreshed index.
- Live selection preserves configured rule identity while invalidating a
  hypothetical rule-test result and retaining its input.
- Real wheel input reaches both ends of a 300-rule list while the rule
  tester stays visible. The focused `tailscale.cjs` suite covers the same
  regression at 1100×800 and 860×600.
- Built-in Tailscale controls: compact card with one primary action, one
  read-only device panel, copied-address feedback and local-only More actions.
  Login opens the native browser once, reuses its URL for QR and copy, shows
  failures, and transitions directly to devices. Machine approval does not
  trigger another login. Optional network functions replace inbound/outbound
  tabs: exit selection applies live and retains the old choice on failure;
  network drafts preserve hidden fields, reject stale revisions, retain
  explicit legacy restrictions and send one request only when applied.
  Cancellation, atomic external/built-in switching, explicit core start,
  accurate stopped state, repair during failed reads and build capability
  are covered. Device details restore list scroll and closing restores focus.
  All endpoints in `tailscale.cjs` are
  local fixtures; it never connects to a tailnet. It checks English,
  Simplified Chinese and Traditional Chinese in light and dark themes.
- Certain shadowing, effective numbering, inactive profile rows, source
  management and rule-list subscription removal. Legacy app/site commands
  remain covered through the API, and retired URLs redirect to Rules/Requests.
- The enhanced mode switch where the Linker Helper is not running and this
  Linker cannot install it (Linux CI): Settings shows the command that
  starts it, the switch cannot turn on, and Home points to Settings. (Where
  the app can install it but fails, a message says why and the switch
  settles off.)

Output: one `PASS`/`FAIL` line per check and `RESULT pass=N fail=M`; exit
code 1 on any failure, 2 when it cannot start. `UI_SMOKE_DIR` gets
`screenshots/` (failures only, or every page with `UI_SMOKE_SHOTS=all`),
`log.json` (each check, console errors and warnings) and `daemon.log`. CI
runs it in the `ui-smoke` job and uploads them when it fails.

Environment: `LINKER_BIN` (default `bin/linker`), `UI_SMOKE_DIR`,
`UI_SMOKE_SHOTS=all`, `UI_SMOKE_DIST` (another built UI, e.g. to check that
the test catches a broken one).

Run the focused suite separately with `node scripts/ui-smoke/tailscale.cjs`.
It defaults to Chromium. Set `UI_SMOKE_ENGINES=chromium,webkit` to run both
engines when their Playwright binaries are installed.

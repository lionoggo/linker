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

Accent colours (`accent-*` checks): a colour a browser chose before Linker kept it is handed to Linker once, and Linker's wins when it already has one; each colour is chosen in Settings in light and dark at both widths, checking `--accent` on `<html>`, Linker's setting, a second window following it and no sideways scroll; with the system theme the swatches follow a light/dark change; a failed save shows Linker's colour again; another setting changed right after the accent leaves it, and a setting changed elsewhere, as they are; the Settings hint is checked in three languages.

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
- Tailscale's devices in its card (`tailscale.cjs`): their order, five at most,
  1, 3, 5 and 12 devices, offline ones, long names, opening one from the
  keyboard, none after a dropped connection or an answer that stops coming,
  none in the other states, and no reads on another tab or in a hidden window.
- The Tailscale mode (`tailscale.cjs`): Off, External app and Built-in, each
  chosen from another; Cancel, Escape and a refused change leave it as it was;
  the keyboard changes it only through the confirmation; with the settings read
  late it shows no mode nobody chose; no account or devices in external mode; a
  search finds it in every mode; every state at 860 px in three languages.
- Built-in Tailscale controls: an Account row with one button, one
  read-only device panel, copied-address feedback and local-only More actions.
  Escape closes only the More menu, opened with the mouse or the keyboard
  (`UI_SMOKE_ENGINES=webkit` checks it as in the Mac app), then the panel.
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
- An encrypted backup download: credentials turn encryption on, different
  passphrases keep Download off, the file is a `.linker-backup.enc` without
  the node credential or the passphrase in it; importing it asks for the
  passphrase, a wrong one says so, the right one previews. The four
  `backup-encrypt-*.png` and `backup-unlock-*.png` screenshots are always
  retained for review.
- The Profile page's Check and Save result is pinned above the editor, not a
  toast: twelve override warnings show as one "12 override warnings" line
  that opens to the list, unknown keys as another, and no warning toasts
  appear (#293). `profile-result-check.png` and `profile-result-saved.png`
  are always kept.
- Home: a mode change waits with a spinner; the exit IP hides and stays hidden
  after a reload; long names lose their middle; the network's DNS server not
  answering; status chips open Settings at their row; a busy port names the
  program that uses it (`home-*.png`). Except for the chips, on made-up answers.
- Requests: every word of a search must match and `-word` excludes; Pause
  holds the list and Resume catches up. On made-up requests: of 1000 only the
  rows near the view are drawn and the ones being read stay put; repeats fold
  into one row that stays selected as it grows; **By app**; **Ask the
  assistant** only once a model is set.
- Lines: **Remove source**, deleting a line, the lines that failed their test
  and hand-added copies all ask first, and removals can be undone; Undo after
  a switch leaves a newer choice alone; the automatic group is added without
  being chosen; a subscription's QR code waits for a click; with Linker off
  the test buttons say why; with 500 lines the filter row stays at the top and
  the Via dialog draws its choices a page at a time.
- Line groups: create, rename (the rules that follow are listed) and delete
  (refused while a rule uses the group); groups inside groups, and folded
  cards kept after a reload; 300 members drawn a page at a time; service
  checks with Stop; the main group made automatic keeps its lines, and a
  profile left without a group to choose in gets one back.
- Subscriptions from their source card's menu: renaming lists what follows it,
  a User-Agent and Update via are saved and used by the next download, and
  Add tries other clients' User-Agents (`subscription-*.png`,
  `add-subscription-*.png`).
- A line its subscription dropped: the rule that used it stays on the Rules
  page, marked Line gone, and works again once the line is back
  (`line-gone-rules.png`).
- This build does not update itself: Settings' Version row says so, without a
  button, a reminder switch or a sidebar card. The rows of a build that does
  are checked against made-up answers.
- Sub-rule tables in the Rules page's source manager, extra listeners in
  Settings (their password is never shown), the LAN password on Settings and
  Devices, device names, and gateway mode on this computer.
- Notices above the home page's cards: traffic that goes around Linker, an
  outdated Linker Helper, a Helper that restarted, and enhanced mode that needs
  administrator rights. All are simulated.
- Toasts, popovers and menus stand out in light and dark (`toasts-*.png`,
  `float-*.png`); a slow first answer shows a skeleton, pages seen before none.
- The enhanced mode switch where the Linker Helper is not running and this
  Linker cannot install it (Linux CI): Settings shows the command that
  starts it, the switch cannot turn on, and Home points to Settings. (Where
  the app can install it but fails, a message says why and the switch
  settles off.)
- The dot on Lines in the sidebar, for subscriptions: data running low,
  expiring soon, three failed updates in a row, each with its reason, gone
  with the problem or the subscription (`subscription-dot-*.png`).
- Search in Settings by Ctrl+F: names, other words for them, which tab
  a result is in, no empty groups, nothing found (`settings-search-*.png`).
- Settings tabs: every setting appears exactly once, on a Mac, on Windows,
  without Tailscale and on a server's web page, and a tab without settings is
  not offered; links from Overview, the update card, a notification, Devices
  and Tailscale open the right tab and end on the right row at both widths,
  also when content above loads late; typed text survives a change of tab;
  the arrow keys; who can use the SOCKS and HTTP ports with LAN access off, on,
  with a password and with a missing one; the local network above Tailscale
  and no devices among search results; and no clipped text or sideways scroll in any tab, in three
  languages at both widths, with the Helper ready and missing.
- Checkboxes and drop-downs are drawn by the app, not the system: the line
  group dialog in light and dark at both widths, by label click, Space and
  focus ring (`group-dialog-<theme>-<width>.png`, always kept).
- The AI assistant against a stand-in model on a local port (OpenAI-compatible,
  so no key): the setup card until a model is set; in light and dark at both
  widths a question gives a tool step, a reply and a proposal card that
  changes no rule until applied, with a pasted key kept on this computer;
  once: Apply adds the rule, Undo removes it, History lists the chat without
  the key, and the settings open and close. With `UI_SMOKE_WEB=1` the page
  says the assistant is off on the router's web page. `assistant-setup-*.png`,
  `assistant-proposal-*.png` and `assistant-applied-*.png` are always kept.

Output: one `PASS`/`FAIL` line per check and `RESULT pass=N fail=M`; exit
code 1 on any failure, 2 when it cannot start. `UI_SMOKE_DIR` gets
`screenshots/` (failures only, or every page with `UI_SMOKE_SHOTS=all`),
`log.json` (each check, console errors and warnings) and `daemon.log`. CI
runs it in the `ui-smoke` job and uploads them when it fails.

Environment: `LINKER_BIN` (default `bin/linker`), `UI_SMOKE_DIR`,
`UI_SMOKE_SHOTS=all`, `UI_SMOKE_DIST` (another built UI, e.g. to check that
the test catches a broken one), `UI_SMOKE_ONLY=<text>` (only the steps whose
name contains it).

Run the focused suite separately with `node scripts/ui-smoke/tailscale.cjs`.
It defaults to Chromium. Set `UI_SMOKE_ENGINES=chromium,webkit` to run both
engines when their Playwright binaries are installed.

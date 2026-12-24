# Requests page: request details in a right-side panel

Date: 2026-12-22. Base commit: `fb68a727`. No independent review was run.

## Changes

- With nothing selected the request list is a full-width table: time, app or
  LAN device, target, line, traffic. A long host is cut off, its port is not.
  A failed row shows the line's name and, under it, why it failed.
- Selecting a request opens a right-side panel instead of the modal side
  sheet. From 1024 px of window width the list and the panel sit side by
  side, both full height. Below that the panel floats over the right of the
  list, with no scrim, and the strip left of it stays clickable.
- While the panel is open the list uses two-line rows: target with port and
  time; app or device, line, and traffic or why it failed. In the narrow
  strip a failed row leaves out the app so that the line and the reason fit;
  the full text is on hover.
- Another row swaps the content. Opening, closing and crossing the
  breakpoint keep the selected row in view. Up and Down move the selection;
  Escape or the close button closes the panel and focuses the row. Inside the
  panel's scrolling body the arrows scroll it.
- The panel is one column: failure reason, traffic and time, route, matched
  rule with its note, connection. The header and the actions stay while the
  body scrolls. LAN and tailnet device names come from the existing
  `GET /v1/devices`.
- The matched rule reads as the profile's line while `rule_revision` matches.
- The note shown when there is no rule to edit fits each case: the default
  route, a matched rule that cannot be edited from the request, and a request
  that cannot be tied to the current rules. It waits for the rules to load.
  The message on the Rules page after "View current rules" no longer says
  that the configuration changed.
- Duration units follow the app's language.
- No backend, API, `ui.tsx` or navigation change. `internal/webui/dist` is
  rebuilt.

A floating bottom drawer was built first and replaced by this panel before
any commit.

At 860×760 the panel's body scrolls: the last connection lines are below the
fold. At 1100×760 the examples in the screenshots fit.

## Verification

All on macOS (arm64), on the final source, with test data in temporary
folders and on temporary ports.

| Command | Result |
| --- | --- |
| `make web` | passed |
| `make ui-smoke` (Chromium) | 166 passed, 1 failed (below) |
| `node scripts/ui-smoke/tailscale.cjs` | 28 passed, 0 failed |
| `node ios/scripts/strings-from-i18n.mjs --check` | passed |
| `node android/scripts/strings-from-i18n.mjs --check` | passed |
| `GO111MODULE=on make vet` | passed |
| `GO111MODULE=on make test` | passed |

`make ui-smoke` stops before `tailscale.cjs` when `smoke.cjs` fails, so it was
run on its own.

### Known ui-smoke failure

`enhanced mode where the helper is not running: clear hint, switch stays off,
page responsive` fails with `no clear message; error toasts: []`.

Baseline: `fb68a727` was exported with `git archive` into an empty folder,
built there and tested with its own `smoke.cjs`: 164 passed, 1 failed, the
same check with the same error. The check was not changed.

### WebKit run

`make ui-smoke` runs Chromium only. A temporary copy of `smoke.cjs` was run
with Playwright's WebKit: 165 passed, 2 failed. The three Requests steps
passed. The copy differed from the committed script in three ways:

- it ignored the errors WebKit reports for polls cancelled by navigation;
- it did not pass Chromium's `--no-proxy-server` argument;
- it pressed Escape on a button inside the filters popover. WebKit does not
  focus a clicked button, so Escape pressed on the page does not reach the
  popover. The unmodified base fails at this step in WebKit too.

The two failures (focus not returning to Filters on the Lines page, and the
helper check above) also happen on the unmodified base in WebKit. The base
run had two more: the filters popover step, and an accent colour check.

### Data behind each state

| State | Data |
| --- | --- |
| Selection, arrows, focus, layout at both widths, search and filters, the profile's rule line | real requests through an isolated daemon to closed local ports |
| Open connection, closing it, default route note; `request-panel-open-*` screenshots | real connection through an isolated daemon to a local server |
| LAN device; long host, app and line names; the failed row and failed panel with a long line name | **mocked**: the page's `/v1/requests` and `/v1/devices` answers were replaced |
| `request-panel-{none,failed,long,lan}-*` screenshots, including en and zhTW | **mocked**, as above |
| Notes for changed rules and for a rule that is not a profile line | **mocked**, as above |

Screenshots are kept outside the repository.

### Not checked

- **The page was not checked inside the preview app's window.** `make
  preview-app` built and the app started with an isolated `LINKER_HOME`, but
  the Mac's screen was locked: the window captured black and had no
  accessibility tree. The official app, the system proxy and the
  `linker-preview` command link were left as they were. The WebKit run above
  is not the app's WKWebView.
- A real second device on the LAN.

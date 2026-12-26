# Overview page refresh (2026-12-26)

## Changes

- The default page is five cards: status (two thirds), line, mode, today, plan.
  Network check, fastest lines, countries, At a glance and Performance are
  under **Add a card**. A page someone arranged is left as saved.
- One function (`web/src/home/health.ts`) gives the status card's headline and
  the sidebar footer. One network check (`diagnosis.ts`) serves the status
  card, the sidebar and the Network check card, and is dropped and run again
  when the line changes.
- "Browsers skip Linker" can be dismissed on this device until the system proxy
  is on again. A server's web page never shows it.
- Light-mode `--good`, `--warn`, `--bad` reach 4.5:1 (`docs/appearance.md`).
  This affects every page that uses them.
- No backend, API or profile format change.

Also:

- When the line is down and its subscription's existing alert is `exhausted` or
  `expired`, the line under the headline says so (a fact about the plan, not a
  proven cause). Lines of such a subscription are never suggested.
- The line card names no limited or blocked service while the line is down or
  offline; the details still list them.
- The status card's button sits directly under the cause.

## Verification

Run on macOS.

| Check | Result |
| --- | --- |
| `make web` | passed |
| `npm test` (status, suggestions, spent plans, service notes, check store, dismissal, layouts) | 55 of 55 |
| `npm run typecheck` | passed |
| `make vet`, `make test` | passed |
| `make ui-smoke`, `smoke.cjs` | 168 passed, 1 failed (below) |
| `tailscale.cjs` | 28 of 28 |
| iOS and Android string scripts | no change to their files |
| Every state against a mocked API: light and dark, 1100 and 860 wide, zh, zh-TW, en, popovers by keyboard, switching and its failure, dismissal, arranging, spent plans, hidden notes, button position | 80 of 80 |
| `make preview-app`, the pages in Chromium against its daemon | 21 of 21 |

The smoke failure is "enhanced mode where the helper is not running": on a Mac
with the Linker Helper installed, the same step fails the same way on
`dea4ec88`, without these changes.

### Not verified

- The native WKWebView window: the checks above used Chromium.
- WebView2 (Windows), WebKitGTK (Linux) and the LAN web UI behind its sign-in.
- A real Wi-Fi fault, lost internet or system proxy switch: simulated only.
- Healthy real lines.
- An expired plan on real data: simulated only.
- A screen reader.

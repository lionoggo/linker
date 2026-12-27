# Page refresh checks (2026-12-26)

Scope: the
"local network" wording fix, and the visual refresh of the Lines, Requests,
Rules and Settings pages. No backend, API or profile format change (the health
check kind name `wifi` became `local` inside the web UI only).

## Results

| Check | Result |
|---|---|
| `make web` | pass |
| `npm test` (vitest) | 55/55 |
| `npm run typecheck` | pass |
| `make vet` | pass |
| `make test` | pass |
| `make ui-smoke` | **168 pass, 1 fail** (see below) |
| `node scripts/ui-smoke/tailscale.cjs` | 28/28 |
| iOS and Android string scripts | 603 keys, no change under `ios/` or `android/` |
| Overview behaviour checks (mocked daemon) | 80/80 |
| Interaction and state checks (mocked daemon) | 77/77 |
| 60 screenshots (5 pages, light/dark, 1100/860, zh/zh-TW/en) | no text below 4.5:1, no horizontal scroll, no page errors |

The interaction checks cover tab roles and arrow/Home/End keys, the "+N" service
list by keyboard (Esc, outside click, no line selected by accident), source rows
on one line at 1100 and 860 in three languages, the last sidebar item at
860x640, and the empty, loading and error states.

Long domain, application and line names are still cut with an ellipsis in the
fixed-height request list and the rules table, as before; the full text is in
the tooltip.

## The failing ui-smoke step

"enhanced mode where the helper is not running" fails on a Mac with the Linker
Helper installed. The step assumes no helper can be installed (Linux). With one
installed, enhanced mode can be turned on, so the preflight's warnings open
"Before you turn it on"; the test only looks for "Continue", never confirms,
and times out waiting for a toast. Nothing was turned on. The same step fails
on the base commit `dea4ec88`.

Risk: if the preflight had no warning, or the test were changed to confirm the
dialog, this step would turn enhanced mode on through the installed helper.
Neither the check nor the helper was changed.

## Native preview

`make preview-app` builds, and the app starts with a temporary `LINKER_HOME`
and test lines. The window was not inspected in this pass (see
[the glass sidebar checks](glass-sidebar-20261227.md) for the native window).

## Not verified

- The native window (WKWebView): rendering, title bar, dark mode, fonts.
- Windows and Linux rendering.
- Screen readers.

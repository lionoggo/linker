# Overview card fixes (2026-12-28)

Four visible problems on Overview, seen with a saved layout that has optional
cards. No change to the default layout, navigation, terminology, glass,
backend or API, and saved layouts are not rewritten.

## Changes

- **Cut-off text.** At a glance puts each name under its number (beside it,
  one per row, where the card is under 200 px wide inside) and lets it wrap.
  The status chips, Network check, Countries (every row now shows) and
  Fastest lines (place and delay under the name on a one-third card) wrap too.
  A line's long name in Fastest lines still loses its middle, with the whole
  name in its tooltip. The sidebar footer shows the state on one line and the
  mode on the next, in a place at least three lines high, so a change of state
  does not move Settings.
- **Card titles.** Every card except the status card uses `CardTitle` and the
  same padding. At a glance and Countries have a title now.
- **Dead space.** Rows start at the top with their normal spacing (Plan,
  Today and Line no longer spread them or push them to the bottom). Cards in a
  row are still as tall as the tallest, and order and widths are untouched. A
  wider Performance card puts the Linker / Helper split beside the numbers and
  the chart, which brings it close to the height of its neighbours.
- **Performance.** Go heap and goroutine counts are no longer on the card (the
  CLI and API still report them; no other page of the app shows them). Running
  time and core restarts open from **Core restarts**.

Blank space that remains: a shorter card in a row has it at its foot. With the
layout tried at 1100 px this is at most about 100 px (Plan beside At a glance),
at 860 px about 110–140 px (the same pair). Layouts that mix tall lists
(Fastest lines) with short cards at one-third width leave more.

## Verification

Fictional data throughout.

- Screenshots in Chromium: the arranged layout before and after; after in
  English, Simplified and Traditional Chinese, light and dark, 1100 and 860;
  the cards at one third, two thirds and full width; Performance's details
  open.
- `npm test` (94 passed), `npm run typecheck`, the web build.
- `make ui-smoke`: 269 passed, 0 failed, plus the Tailscale script (28
  passed). New checks: no text on a card or in the sidebar footer is clipped
  in two arranged layouts, three languages, both widths; the saved layout is
  unchanged afterwards. The step "enhanced mode where the helper is not
  running" was skipped: the test machine has the Helper installed.

Not checked: the native macOS app and its glass sidebar (screenshots are from
Chromium, which has no glass), WebKit and Windows rendering.

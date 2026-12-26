# iOS design system

The iPhone app looks like the desktop app: black, white and neutral greys
with one low-saturation accent colour, rounded cards on a quiet page, and the
desktop's words. It stays a native iOS app: SF Symbols, Dynamic Type, large
navigation titles, safe areas, haptics, VoiceOver labels.

The tokens are in `ios/App/Design/Theme.swift`, the shared components in
`ios/App/Design/Components.swift`. Screens use them instead of system colours
(`.red`, `.green`, `Color.accentColor`, `systemGroupedBackground`), so a
change to the desktop palette is one edit here.

## Colours

Each colour has a light and a dark value and follows the system appearance,
or Settings > Appearance (System, Light, Dark, kept on the phone as the
desktop keeps it per window). Values are RGB, from `web/src/index.css`.

| Desktop token | iOS | Light | Dark | Used for |
| --- | --- | --- | --- | --- |
| `--bg` | `Palette.bg` | 246 246 247 | 10 10 11 | the page behind cards and lists |
| `--panel` | `Palette.panel` | 255 255 255 | 22 22 24 | cards, list rows, toasts |
| `--sidebar` | `Palette.inset` | 239 239 241 | 15 15 17 | a pressed secondary button |
| `--line` | `Palette.line` | 226 226 230 | 40 40 44 | card borders, separators, idle chips |
| `--fg` | `Palette.fg` | 18 18 20 | 236 236 238 | text |
| `--muted` | `Palette.muted` | 113 113 122 | 142 142 150 | secondary text, labels |
| `--soft` | `Palette.soft` | 161 161 170 | 90 90 98 | chevrons, ended requests |
| `--good` | `Palette.good` | 92 150 112 | 132 186 150 | connected, fast lines, open requests |
| `--warn` | `Palette.warn` | 190 146 80 | 218 182 118 | direct mode, slower lines, warnings |
| `--bad` | `Palette.bad` | 192 98 88 | 222 136 124 | errors, failed, slow or down lines |

### Accent

The accent is Linker's setting (`accent` in `GET /v1/status`), the same one
the desktop app and the LAN web page use ([appearance.md](appearance.md)).
The app shows the status's accent, caches it only to paint the right colour
before the first status, and Settings > Appearance changes it with
`PATCH /v1/settings` (shown at once; if saving fails the previous colour
comes back). `AppModel.accent` holds it, `ContentView` puts it in the
environment (`\.linkerAccent`) and the SwiftUI tint.

| Accent | `color` (`--accent`) light / dark | `color2` (`--accent2`) light / dark |
| --- | --- | --- |
| `mist` (default) | 95 115 134 / 152 174 198 | 78 94 110 / 178 196 216 |
| `sage` | 94 118 101 / 150 182 158 | 77 97 83 / 176 204 182 |
| `mint` | 83 119 116 / 142 186 180 | 69 98 96 / 170 206 200 |
| `clay` | 138 105 88 / 212 170 148 | 113 86 72 / 226 192 174 |
| `mono` | the text colour | the text colour |

Derived, as on the desktop:

- `ink` (`--accent-ink`): text on an accent tint, such as a badge: `color2`
  in light mode, `color` in dark mode.
- `onAccent`: text and icons on a solid accent (primary button, current-line
  tag, Home's Turn on button) are `Palette.bg`, as the desktop's
  `btn-primary` (`text-bg`). White text on a dark-mode accent would be too
  faint, so the app does not use `.borderedProminent`.
- `solid`: the light-mode tone in both modes, for fills on which iOS draws
  white (swipe actions).

`Assets.xcassets/AccentColor` is mist blue (light and dark), for system
alerts and anything drawn before the accent is known.

## Type, spacing, shapes

- Text styles only, so Dynamic Type works: `lkTitle` (title2 semibold, the
  connection state), `lkHeadline`, `lkBody` / `lkBodyEmphasis`
  (subheadline, about the desktop's 13 px), `lkCaption`, `lkLabel`
  (footnote semibold, card and section labels), `lkBadge`.
- Figures that change (speeds, totals, latency, counts) use SF Mono
  (`Font.lkNumber`), as the desktop's `font-mono tabular-nums`.
- Spacing on a 4-point grid (`Space`), 16 points at the screen edges.
- Radii (`Radius`): cards 16 (the desktop's `rounded-2xl`), controls 10,
  badges 6; chips and the current-line tag are capsules.
- Cards: panel colour, a hairline border in `line`, a shadow of 4%.
- Flags are softened as the desktop's `.flag` filter (saturation 0.42), so
  they sit quietly in the grey interface.

## Components

| Component | Desktop | Notes |
| --- | --- | --- |
| `.card()` | `.card` | padding 16 by default, 0 for a card of rows |
| `.linkerList()`, `.panelRows()` | page and cards | for `List` and `Form`: page colour behind, rows on panels |
| `CardHeader` | Home's card headers | muted label, action in `ink` with a chevron |
| `SectionLabel` | group headings on Lines | optional flag and count |
| `Badge` | small tinted labels, `CurrentTag` | tones accent, neutral, good, warn, bad; `filled` is the current-line tag |
| `Chip`, `ChipFace` | filter chips (`filters.tsx`) | hairline capsule; chosen: accent border and 12% tint |
| `LatencyView` | `Latency`, `latencyTone` | under 200 ms good, under 500 warn, else bad; failures in bad; over a day old in muted; optional three bars |
| `StatusDot` | Home's status dot | good and breathing when on (steady with Reduce Motion), warn in direct mode, grey when off |
| `LinkerSegmented` | `Segmented` | grey track, raised panel thumb that slides, selection haptic |
| `PrimaryButtonStyle`, `SecondaryButtonStyle` | `btn-primary`, `btn-ghost` | 36 pt, as wide as the label, radius 10; `fullWidth` (44 pt) only for the single action of a sheet, an empty state or the guide |
| `PageLoad` | `PageLoad` | muted "Loading…", or a card with the reason and Try again |
| `SmallButtonStyle` | `btn` (h-8): `btn-primary` / `btn-ghost` | Home's Turn on (prominent) and Turn off (quiet) |
| `Sparkline` | `Spark` | download in the accent over a light fill, upload muted; dashed flat line when off |
| `FlagView` | `Flag` | |

## Screens

- **Titles:** every page has an inline navigation title (Home has none), with its toolbar buttons on the same row; no large titles, which looked out of place next to the compact Home ([ui-standard.md §5.2](design/ui-standard.md#52-what-adapts)).
- **Tab bar:** Home, Lines, Sites, Settings, the desktop's main pages and
  names (`nav.*`), tinted with the accent. Requests, Subscriptions, Policy
  groups, Rules and Modules are rows in Settings > Advanced
  ([ui-standard.md §5.2](design/ui-standard.md#52-what-adapts)).
- **Home:** as [ui-standard.md §5.4](design/ui-standard.md#54-phone-home)
  (the lower card is never empty: Fastest lines, else Sites online while
  connected, else the lines):
  no navigation title; a status card (dot, state, a small Turn on / Turn off
  button, one muted sentence or the start error with its hint, speeds and
  the total on one line, a 36 pt sparkline), the line card (bars and
  latency carry the quality; opens Lines), the mode card, and as many
  Fastest lines rows as fit (current row on a `soft` tint, neutral
  latency). It does not scroll at default text sizes; Sites is reached from
  Settings. Haptics on turning on or off and on mode changes.
- **Lines:** cards on the page colour; region chips in the desktop's chip
  style; the line in use with the accent bar, tint and filled tag; Auto and
  group choices as cards with a ring and a check; latency bars in the
  latency colours. A standard search field under the title; Test speed leading,
  ⋯ (Locate, filters) and Add trailing; pull to refresh tests
  the lines shown; one-line row details (place, then exit IP).
- **Requests:** a segmented All / Open / Ended / Failed control with
  counts, search, and Line and Rule in the toolbar's filter menu.
- **Sites:** every route menu has the same width, so they line up.
- **Policy group, Subscriptions, Rules, Modules, Requests, Settings,
  onboarding, sheets:** native lists on the page colour with panel rows and
  palette colours for states (good, warn, bad) and badges. Requests rows
  have the desktop's state dot. Subscriptions' plan bar is a thin bar in the
  accent (warn or bad on alerts).
- **Settings > Appearance:** System, Light or Dark (kept on this phone) and
  the accent colour as swatches (kept by Linker, shared with the desktop).
- **Sites & services** (the Sites tab): the
  desktop's Sites page with the same API (`GET /v1/sites`,
  `POST /v1/sites/route`, `/v1/rulelists`). Kinds of sites with SF Symbol
  tiles, Everything else, My sites (add, swipe to remove) and rule lists
  (add, swipe to update or remove). Each row's route is a native menu with
  the desktop route control's choices: Default (kinds and lists), Home
  choice, Fastest, Direct, a country, a line, Block; ads is Allow or Block.
  The menu's capsule is grey for Default, accent for a route, red for
  Block. A Packet Tunnel is not told which app made a connection, so on
  iPhone this page stands in for per-app choices, and says so. Temporary
  routes stay on the desktop.
- **Data usage** (Settings, and Home's total ›): the desktop's Data usage
  page with the same API (`GET /v1/stats`, `/v1/stats/series?by=line`):
  Today / 7 days / 30 days; three total tiles (the range, today or
  yesterday, this month); a bar chart per hour or day (download in the
  accent, upload `soft`, Swift Charts); the lines that used the most with
  their share; per month. By line only: iOS does not say which app made a
  connection.
- **Scan QR code** (Add subscription, and the guide's add-lines step): a
  full-screen camera with a dimmed surround and a rounded viewfinder. A
  subscription address is added as a subscription, share links are
  imported as lines (`AppModel.addText`, as pasted text); other codes say so
  and scanning goes on. Without camera access: a message with an Open
  Settings button; without a camera: a message.
- **Toasts:** a panel card above the tab bar (and in sheets): success with
  a tick, 2.5 s, success haptic; errors with a red title, a 3 pt `bad` edge
  and the next step below, 6 s, error haptic. No "Something went wrong"
  system alerts; alerts only to confirm destruction.
- **Lines > Add (+):** add a subscription, paste links or a config, or scan
  a QR code; the import box no longer sits in Settings.
- **Words:** every text comes from `web/src/i18n.tsx`; texts only the
  phones need are `phone.*` keys there, copied by
  `ios/scripts/strings-from-i18n.mjs`.

The widgets and the Control Center control are unchanged.

## Screenshots

`make ios-screenshots` (Mac) renders every screen from fixture data at
iPhone 16 size, light and dark, into `ios/build/screenshots`; the CI `ios`
job uploads them as the `ios-screenshots` artifact. Look at them before a
UI change goes in: `ios/Screenshots/Screenshots.swift` lists the screens
and states, `Fixtures.swift` the data.

The README's hero pictures are composed from them with the desktop
window (`scripts/readme-hero/`, see its README). The `31-zh-*` and
`32-zh-*` scenes render the phone screens in Simplified Chinese for the
Chinese READMEs (`Words.useLanguage`, Debug only). Fixture data only: no
real names, addresses or subscriptions.

The rules this system follows across the desktop and both phones are in
[design/ui-standard.md](design/ui-standard.md); this page is the iOS side.

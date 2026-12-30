# Linker UI standard

The one design standard for every Linker client: the desktop app (macOS,
Windows, Linux) and the LAN web UI (`web/`), the iPhone app (`ios/App`) and
the Android app (`android/app`). It is written from the desktop app on `main`
as of December 2026. It does not invent a new style: it writes down the
decisions the desktop already made, mostly in the redesign commits of
30 November to 8 December 2026, and says why. Where the desktop is
inconsistent, this document picks one way and says so (marked **Choice**).

- Colours and contrast: [../appearance.md](../appearance.md). This document
  points to those tokens and does not repeat their values.
- Words: [../terminology.md](../terminology.md) and `web/src/i18n.tsx`. The
  phone apps copy the shared strings from the desktop (see AGENTS.md, "Phone
  app words").
- Platform notes: [../ios-design.md](../ios-design.md) (iPhone tokens and
  screens) and [../android-plan.md](../android-plan.md) §5 (Android UI).
  Where they disagree with this standard, this standard wins.

The gap lists for the iPhone and Android apps are at the end
([Gaps](#gaps-against-this-standard)).

Contents: [Principles](#1-principles) ·
[Tokens](#2-tokens) · [Components](#3-components) ·
[Pages](#4-pages) · [Mobile adaptation](#5-mobile-adaptation) ·
[Review checklist](#6-review-checklist) · [Gaps](#gaps-against-this-standard)

---

## 1. Principles

![Desktop Home, light](img/desktop-home-light.png)

*Desktop Home at the default window size (1100 × 800, shown at 80%): no
scrolling, no big switch, the state is a line of text with a dot.*

### 1.1 What Linker should feel like

A quiet utility that is right. Black, white and neutral grey with one
low-saturation accent. Rounded panels on a slightly darker page. The content
(where you are online, how fast, which line) is what stands out, not the
chrome. Linker should never look like a game or a dashboard: no gradients
behind text, no glowing hero, no purple, no saturated flags (flags are
desaturated to 42%, `.flag` in `index.css`).

### 1.2 Density and restraint

- **Compact over roomy.** Body text is 13 px on desktop; most UI text is
  12 px; controls are 32 px tall. The owner asked for more room once
  ("pages felt cramped", `6011ce5`) and the answer was page margins and a
  capped content width (1040–1080 px), not bigger controls.
- **No oversized controls.** The desktop had one big round power button on
  Home and dropped it (`336cd6d`, "It took a lot of room for something people
  rarely need"; and `8d3d7c8`: it was easy to cut every app off by accident).
  There is no control on any page that is bigger than a 40 px button. A
  control's size says how often it is used, not how important the feature is.
- **One primary button per screen** (`cf3f1ff`). Everything else is a ghost
  (outlined) button, a link-style text button or an icon button.
- **Show facts, not decoration.** Every number on Home is live and clickable
  through to where it comes from. Empty space is filled with more useful
  facts (the fastest lines, apps online: `25c56d5`) or left empty, never
  with illustration.
- **Display before action.** Lists on Home are display-only: switching a line
  happens on Lines, so a stray click on Home cannot change the line
  (`Fastest` in `Home.tsx`).

### 1.3 Home fits one screen

Home never scrolls in the common state (`a016f64`: "so it fits the default
window without scrolling"). The window itself never scrolls either; only the
sidebar list and a page's content area do (`38bea06`). Cards that list things
on Home show as many rows as fit and no more (`useFit`), instead of growing
the page. On phones the same rule holds: see [§5.4](#54-phone-home).

### 1.4 How state and actions are expressed

- **State is a status line:** a small dot (10 px; green = on, amber = Direct
  mode, grey = off; a soft ping while on) and a short title ("Connected",
  "Direct mode", "Not connected"), with one sentence under it in muted text
  ("You're online through Japan · Tokyo (picked automatically)"), optionally
  followed by a coloured quality phrase ("· Connection is great 68 ms").
- **The action is a small button next to the status,** only when an action is
  needed: "Turn on" (primary, 32 px) when Linker is off. While Linker is on,
  desktop Home has no off button: Direct mode in the mode control pauses
  Linker without closing its port, and turning Linker off completely is in
  the menu bar / tray, with wording that says what it does. Phones have no
  menu bar, so they show a small ghost "Turn off" button in the same place
  ([§5.4](#54-phone-home)).
- **Problems are said in the status line or in a slim notice,** in plain
  words with the fix next to them ("Port 7890 is in use by … · Use 7891"),
  not in a modal.
- **Settings that change traffic** show as small chips on Home (Enhanced
  mode, DNS, IPv6, LAN access); each opens its row in Settings, which flashes.

![Desktop Home, off](img/desktop-home-off.png)

*Off: a primary "Turn on" button the size of any other button, next to the
title.*

### 1.5 Tone of copy

- Plain, second person, short full sentences, no exclamation marks, no
  jargon on everyday pages: "line", not "node"; "Direct", not "DIRECT".
  Technical words stay on Advanced pages ([terminology](../terminology.md)).
- Say what will happen, in the button: "Turn on", "Test speed", "Use 7891",
  "Preview restore". Not "OK", "Submit", "Confirm".
- Errors say what failed and what to do, from the reason codes
  (`errors.ts`): "Can't reach Linker", then the hint.
- Page subtitles are one sentence ending with a full stop. Chinese uses
  「」; English uses straight apostrophes (`cf3f1ff`).
- **Choice:** the desktop still says "Tap the button to connect" when off,
  from the time of the big button. The right sentence names the button:
  "Turn Linker on to connect" (follow-up for `i18n.tsx`, listed under
  [desktop follow-ups](#desktop-follow-ups)). Phones use the new sentence
  once it exists and never ship their own variant.

---

## 2. Tokens

### 2.1 Colour

All colours are the tokens in `web/src/index.css`, mirrored in
`ios/App/Design/Theme.swift` and `android/…/ui/Theme.kt` (checked by
`ThemeTest`). Values and contrast: [appearance.md](../appearance.md).

| Token | Use |
| --- | --- |
| `bg` | The page. |
| `panel` | Cards, dialogs, sheets, toasts, the selected segment. |
| `sidebar` | The sidebar; on phones the tab bar. |
| `line` | Borders and dividers (dividers at 60–70% opacity). |
| `fg` | Text; `fg` at 4–8% for quiet fills (segmented track, chips, stat tiles, hover). |
| `muted` | Secondary text, labels, icons at rest. |
| `soft` | Neutral highlight at low opacity (icon circles, the current row on Home). |
| `good` / `warn` / `bad` | State only: on/fast, Direct/slow, off/failed. Never decoration. |
| `accent` | Primary button, selected ring, current-item bar and tag, focus ring. |
| `accent2` | Links and text buttons ("Change ›", "All ›"), a switch that is on, active nav icon. |
| `accent-ink` | Text on an accent tint (badges). Never `accent` on a tint. |

Rules: one accent, no second brand colour. Latency colours: under 200 ms
good, under 500 warn, else bad (`latencyTone`). Errors in red text, notices
with a coloured left edge; never a whole card in red.

### 2.2 Type

System font everywhere (SF on Apple, Segoe UI on Windows, Roboto on Android;
PingFang/JhengHei/YaHei for Chinese). Numbers that change (speeds, ms,
bytes, IPs, ports) use the mono font with tabular figures.

| Role | Desktop (px, weight) | iPhone (text style) | Android (sp) |
| --- | --- | --- | --- |
| Page title | 24, semibold | inline navigation title (17, semibold) on every page; none on Home | 22–24, semibold |
| Home status title | 22, semibold | `title2` semibold | 22, semibold |
| Card main value (line, verdict) | 14–15, semibold | `headline` | 16, semibold |
| Row title | 13–14, medium | `subheadline` medium / `body` | 14–16, medium |
| Body | 13 | `subheadline` | 14 |
| Secondary, card labels | 12 | `footnote` | 13 |
| Meta, chips, captions | 11–11.5 | `caption` | 12 |
| Tiny (ages, totals) | 10–10.5 | `caption2` | 11 |
| Section label (uppercase) | 11, semibold, tracking | `footnote` semibold | 11, semibold |
| Live number | mono 18, semibold | mono `title3` semibold | mono 18–20, semibold |

Phones follow Dynamic Type / font scale; the steps above are the default
size. Nothing is bigger than the status title except a page title.

### 2.3 Spacing

A 4 px grid. Desktop values:

- Page: 40 px side padding, header 40 px top, 24 px under it. Home: 32 px
  sides, no page header.
- Between cards: 14 px on Home (`gap-3.5`), 16–20 px on list pages.
- Inside a card: 16 px (`p-4`), 20 px for the Home status card. Rows: 20 px
  sides, 14 px top and bottom (Settings), 8–12 px for dense lists.
- Inline gaps: 6–12 px between icon and text.

Phones: 16 pt/dp page gutter, 12 pt/dp between cards, 14–16 inside a card.

### 2.4 Radii

| Thing | Radius |
| --- | --- |
| Card, dialog, sheet, toast | 16 |
| Button, field, segmented track, selected row | 8 (desktop at 32 px); 10 on phones (36–44 pt controls) |
| Segment thumb, icon button | 6 (8 on phones) |
| Small badge | 4–6 |
| Chip, tag, pill, dot, switch | fully round |

Inline notes inside a card or dialog (a tinted block such as a warning in
the QR dialog) use 12 (`rounded-xl`). Nothing else uses 12: card-like is 16,
control-like is 8.

### 2.5 Elevation and borders

Flat. A card is `panel` with a 1 px `line` ring and an almost invisible
shadow (`shadow-card`). Only floating things have a real shadow: dialogs,
popovers and menus, toasts, hover notes. Everything floating but the dialogs
(they have a dimmed page behind them) uses the class `.floating`: a 1 px
`fg`/22% ring and a deep shadow on `panel`, in dark on `line`, with the lines
and quiet text on it a step stronger. Never `.card` with a bigger shadow: the
shadow replaces the card's ring. Selection is a ring (1.5 px accent), not a
shadow. The selected nav item is a panel-coloured pill that slides
(260 ms) between items.

### 2.6 Icons

[Lucide](https://lucide.dev) on desktop and Android (vector drawables named
`lc_*`), SF Symbols on iOS. Stroke icons only, no filled glyphs, no colour
icons except app icons and flags. Desktop sizes: 13–14 px in buttons and
rows, 16 px in the sidebar (stroke 1.7, 2.1 when active), 28 px in empty
states. Phones: 17–20 pt/dp in rows and buttons, the system size in the tab
bar.

| Meaning | Lucide | SF Symbol |
| --- | --- | --- |
| Home | `house` | `house` |
| Lines | `globe-2` | `globe` |
| Apps | `app-window` | `macwindow` |
| Devices | `monitor-smartphone` | `laptopcomputer.and.iphone` |
| Sites | `signpost` | `signpost.right.and.left` |
| AI assistant | `bot` | `sparkles` |
| Settings | `settings` | `gearshape` |
| Policy groups | `layers` | `square.3.layers.3d` |
| Requests | `radio` | `dot.radiowaves.left.and.right` |
| Data usage | `bar-chart-3` | `chart.bar` |
| Rules | `list-ordered` | `list.number` |
| Subscriptions | `rss` | `dot.radiowaves.up.forward` |
| Logs | `scroll-text` | `scroll` |
| Diagnostics | `activity` | `waveform.path.ecg` |
| Turn on / off | `power` | `power` |
| Test speed, update, retry | `refresh-cw` | `arrow.clockwise` |
| Automatic line | `sparkles` | `sparkles` |
| Locate current | `crosshair` | `scope` |
| Search / filters | `search` / `filter` | `magnifyingglass` / `line.3.horizontal.decrease` |
| Network check | `stethoscope` | `stethoscope` |
| Show / hide IP | `eye` / `eye-off` | `eye` / `eye.slash` |
| Paste / add | `clipboard-paste` / `plus` | `doc.on.clipboard` / `plus` |
| QR code, link, edit, remove | `qr-code`, `link`, `pencil`, `trash-2` | `qrcode`, `link`, `pencil`, `trash` |
| Upload / download | `arrow-up` / `arrow-down` | `arrow.up` / `arrow.down` |
| Chevron, close, check | `chevron-right`, `x`, `check` | `chevron.right`, `xmark`, `checkmark` |

### 2.7 Motion

Short and functional: colour transitions on hover/press, the sidebar
selection slide (260 ms, `cubic-bezier(0.22, 1, 0.36, 1)`), a soft ping on
the "on" dot, a spinner while busy, an accent flash (1.8 s) on a row reached
from a link. Desktop: a page fades in over 120 ms when opened (nothing moves),
and a skeleton has a soft light running down it. No bounces, no scale-up on press beyond the platform default, no
animated numbers. Honour reduced motion (`prefers-reduced-motion`, iOS
Reduce Motion, Android animator scale): no slide, no ping, no
fade, and skeletons stay still.

---

## 3. Components

Desktop source: `web/src/components/ui.tsx`, `filters.tsx`, the `@layer
components` block in `index.css`.

### Card

`panel`, radius 16, 1 px `line` ring, 16 px padding. A card holds one topic.
Its header is a 12 px muted label on the left and at most one link-style
action on the right ("Change ›", "All ›", "Check again").
Do: group related rows in one card with dividers. Don't: nest cards, put a
title bar with a background on a card, or colour a whole card.

### Row

A list row: optional leading icon/flag/app icon, a title (13–14 medium) with
one muted line under it, then trailing facts (bars, latency, a control).
Rows in a card are separated by `line`/60–70% dividers. The current item
has a 3 px accent bar on the left, an 8% accent tint and an accent
**CurrentTag** pill ("Auto is using"). Settings rows: title + hint on the
left, the control on the right (`Row` in `Settings.tsx`).
Don't: put two controls in a row, or a full-width button inside a row.

### Chip, badge, tag

- **Chip** (filters, status chips on Home): fully round, `fg`/4% fill,
  12 px text, optional flag and count; selected = accent tint and ring.
- **Badge** (state on a row: "Failed", a count): radius 4, 10.5–11 px, a
  15% tint of its colour with its colour as text (`accent-ink` for accent).
- **CurrentTag**: accent pill with `bg`-coloured text.

### Latency

A latency is "68 ms" in mono tabular figures, or why the test failed
("Timed out", "Not reachable · Connection refused"), with when it was
measured in tiny muted text ("just now"); older than a day it is greyed out
but still shown (`DelayCell`, `STALE_MS`). Lines also show three signal bars
(4 px wide, 9/13/17 px tall).
**Choice:** the desktop colours latency text in some places and not in
others. The rule: when bars are shown, the bars carry the colour and the
number stays neutral (`muted`); when a latency stands alone in a sentence
(Home's quality phrase), the text takes the latency colour. Untested is "—"
in muted, never "0 ms".

### Status line

Dot + title + one muted sentence (+ coloured quality phrase), with an
optional small button. See [§1.4](#14-how-state-and-actions-are-expressed).
The sidebar repeats it at 6 px dot / 11.5 px text under the logo; phones
need no repeat outside Home.

### Sidebar dot

A 6 px `warn` dot on a sidebar entry (on Advanced while it is folded) says
that something behind it needs a look. The reason is its tooltip and read by
screen readers. Only for problems that last and that the person can act on;
today: a subscription expired or expiring, out of or low on data, or failing
to update three times in a row. It goes away with the problem. It is not an
unread count, and there is nothing to dismiss.

### Buttons

| Kind | Desktop | Phones | Use |
| --- | --- | --- | --- |
| Primary | 32 px, accent fill, `bg` text, 13 px medium, radius 8 | 36–44 pt/dp visual, same style | The one main action on a screen |
| Ghost | 32 px, `panel` fill, `line` border | same | Every other action |
| Text / link | `accent2` text, hover underline | same | "Change ›", "All ›", inline fixes |
| Icon | 28 px square, muted, radius 6 | 44 pt/dp hit area, 20 pt icon | Toolbar actions with a tooltip / label |

A 40 px button appears only in the welcome screen with no lines (two
actions, centred). No button is full width on desktop. On phones a full-width
button is allowed only as the single primary action of a sheet or an empty
state, never on Home.

A button that is off for a reason people can't see, such as Test speed while
Linker is off, says why: `ReasonButton` from `components/ui.tsx` with `off`.
It looks disabled (50%) and does nothing, but takes the focus, and shows the
reason in a floating note on hover, focus or tap. One sentence that starts
with what to do: "Turn Linker on to test speed."

### Switch

38 × 22 px, `accent2` track when on. Only for a setting that is on or off
(Enhanced mode, Open at login). **Never** as the control that turns Linker
on or off, and never bigger than the platform's standard switch.

### Checkbox, radio and drop-down

`Checkbox` and `Radio` from `components/ui.tsx`, never a bare `<input>`: 16 px,
radius 4 (radio: round), `panel` fill with a `muted` border; checked = accent
fill with a `bg` mark, the usual focus ring, 50% when disabled. They sit in a
`<label>`, so the words are part of the target. A checkbox picks items in a
list or an option of a form; a setting that applies at once is a switch. A
drop-down is `<select className="field">`: our field and arrow, the system's
list.

### Segmented control

A `fg`/6% track with 2 px padding, segments 28 px tall (13 px medium); the
chosen one is a `panel` pill with a small shadow. For 2–4 mutually exclusive
choices that apply at once: the mode (Rule / Global / Direct), theme,
language, a route on Apps and Sites. More than 4, or choices that need
explaining: a menu.

### Lists

One card per group, rows separated by dividers, group headers outside the
card (13 px medium muted, with a flag and a count, foldable). Filters live in
one toolbar row above the list (chips, then search, then a Filters popover,
then view toggles), and a "Shown n of N · Clear" line when filtered. On a
long list the toolbar row stays at the top while the list scrolls under it: on
the page colour, with a `line` hairline below it only then. Long
lists render lazily.

### Empty, loading and error states

- **Loading (desktop):** a page opened again shows its last data at once and
  reads anew behind it (`usePoll`, `useKept`). Without any yet it shows
  nothing for 250 ms, then a skeleton of its cards (`PageLoad`, with a
  `shape`), so quick answers never flash a loader. Screen readers get
  "Loading…". No full-screen spinner.
- **Loading (phones):** one muted line "Loading…" where the content goes.
- **Failed to load:** a card with the reason and a "Try again" ghost button.
- **Empty:** a card with a 28 px muted icon, a 14 px semibold title, one
  muted sentence and at most two buttons (`Empty`). Show it only once data
  says there is nothing.
- **No match:** "No lines match" with a "Clear" ghost button.

### Notices

A card with a 3 px left edge in `warn` (something limits the page: "Mode is
Global, so these choices wait"), `accent` (information: "Direct for now") or
`bad` (failed). One line of title, one muted line, at most one button.
**Choice:** the desktop uses both 2 px and 3 px edges; use 3 px.

### Toasts

Bottom right, 320 px wide, a floating box (see 2.5). Success:
one line, 2.5 s. Error: a red alert icon, the title in `fg`, a 3 px `bad` left
edge, the hint below, 6 s.
With an action (Undo): 12 s. Warning: a 3 px `warn` left edge and an ×,
8 s; warnings of one kind are one toast ("12 override warnings") that opens
to the list and then stays until closed. At most four show at once; older
ones fold into a "N more" line. Toasts confirm what just happened; they are
not used for state that lasts (that belongs in the status line or a notice).
The result of saving or checking a whole file (the Profile page) is not a
toast: it stays above the editor, with its warnings grouped the same way.

### Dialogs and sheets

Desktop dialog: a card at most 512 px wide (672 wide), a title bar with
14 px semibold title and an × button, scrolling content, a footer with
buttons on the right (primary last). Esc closes; Enter in a one-line field
presses the primary button; focus is trapped and returned. Dialogs are for
a task (add a subscription, edit a rule, preview a restore), never for a
message that could be a toast or a notice. Destructive actions ask with a
dialog whose primary button names the action in red ("Remove").

---

## 4. Pages

The desktop sidebar has the **main** pages (Home, Lines, Apps, Devices,
Sites, AI assistant, Settings, reachable with ⌘/Ctrl+1–7) and a folded
**Advanced** section in three groups: Routing (Policy groups, Rules,
Subscriptions), Monitoring (Requests, Data usage, Logs, Diagnostics, Tunnel
audit) and Configuration (Backup & restore, Profile). Everyday pages speak
plainly; Advanced pages may use technical words.

Every page except Home has a page header: a 24 px title, a one-sentence
muted subtitle, and the page's buttons on the right (ghost, at most one
primary).

### 4.1 Home

![Desktop Home, dark](img/desktop-home-dark.png)

Exact composition, top to bottom (desktop):

1. **Status card** (the page's header; no page title above it):
   - left: the status line ([§1.4](#14-how-state-and-actions-are-expressed)),
     with "Turn on" only when off, and when off with an error, the error,
     its hint, the port's holder and a one-click fix;
   - right: upload and download speed (mono 18 semibold) with session totals
     (mono 10.5 muted) under each;
   - a 56 px traffic sparkline;
   - a footer row: status chips (Enhanced mode, DNS, IPv6, LAN access, each
     opening its setting) and, right, "N open connections" and "Data
     usage ›".
2. **Three cards side by side:**
   - **Line:** label "Line" + "Change ›"; flag (30 px), the place or
     "Automatic (fastest)" (15 semibold) and the line's name (11.5 muted);
     under a divider, the exit IP in mono with an eye button that masks it
     for screenshots (the mask has the same shape for every address). The
     whole card opens Lines.
   - **Mode:** label "How should Linker work?"; a segmented Rule / Global /
     Direct; one muted sentence on what the chosen mode does; "Following
     the rule for network X" when a network policy chose it; Enhanced mode
     with its switch under a divider.
   - **Network check:** a verdict with a dot ("All good", "Your Wi-Fi is
     unstable", "The line is unstable") and Wi-Fi vs line latency, jitter
     and loss; "Check again". It runs every 90 s while connected.
3. **At a glance:** four tiles (subscriptions, lines, countries, apps
   online), the subscription plan bar when a plan is close to its limit,
   and country chips with counts.
4. **Two cards filling the rest:** Fastest lines (display only) and Apps
   online (where each goes), each showing as many 42 px rows as fit.

Not on Home: a big power button, a page title, a "disconnect" button while
on, the list of all lines, rules, logs, anything that scrolls.

Connect and disconnect: "Turn on" starts Linker and restores the last mode.
Direct mode in the mode control is the pause (Linker stays on, its port
answers, the title says "Direct mode", the dot turns amber). Turning Linker
off is in the menu bar / tray. With no lines yet, Home is the welcome screen
(Paste a share link, Add subscription, import a Clash config, migrate from
another app); with the first-run guide active, the guide.

Alerts on Home are in-place: a start error in the status line, an outdated
Helper or elevation notice as a slim banner above the status card, a line
that is down as "· Try another line" in the status sentence, a plan close
to its limit in At a glance.

### 4.2 Lines

![Desktop Lines](img/desktop-lines-light.png)

Header: "Lines" with Test speed, Check services and Add (ghost). Then:
one card with a row per choice that is not a line, as tall as a line row:
"Automatic (fastest)" first (sparkles in a soft circle, or an Add button when
there is no automatic group yet), then policy groups; the chosen one has the
tint, bar and check of a chosen line;
the filter toolbar (region chips with flags and counts, "N more", search,
Filters popover with source, works-with, grouping and sort, locate current,
list/cards toggle); then lines grouped by country (or subscription, or
none), each group a card of rows: flag, name (or nickname, editable),
current tag, "place · exit IP · measured/guessed · source", service tags,
signal bars, latency with age, a check when chosen. Clicking a row chooses
it. Choosing never needs a confirmation.

### 4.3 Sites and Apps

![Desktop Apps](img/desktop-apps-light.png)

Both pages are one card of rows: an icon (app icon, or a lucide icon in a
`fg`/6% tile for kinds of sites), a name and one muted line ("Now: 🇯🇵
Japan · Tokyo", or what the kind includes), and on the right a segmented
route: Default (Sites) / Home choice / Fastest / Country or line ▾ / Direct.
Ads and trackers is Allow / Block. When the mode is not Rule, a warn notice
says these choices wait, with a "Back to Rule" button. Sites adds My sites
and rule lists below; Apps adds an explanation under the card.
On iPhone, Sites stands in for Apps (a Packet Tunnel does not know the app);
on Android, Apps is per-app routing, as on the desktop.

### 4.4 Subscriptions

Header with Update all (ghost) and Add (primary). One card per subscription:
an RSS icon tile, the name, "host/… · N lines · updated 5 min ago · every
12h", Overrides, the plan bar (accent; warn/bad when close or over) with
"145 GB left of 186 GB", a failure in red with its hint; trailing icon
buttons (update, copy link, QR code, overrides, remove). Empty: the Empty
component with Add.

### 4.5 Requests

Header with Group repeats, Pause and Close all. Filter chips (All, Open,
Ended, Failed with counts), search and Filters. One card of dense rows:
app icon, host (13 medium), a state dot or "Failed" badge, "app · line ·
rule" in 11 px muted, bytes and time in mono on the right; a click opens a
detail panel (a side panel at ≥1000 px, floating below). Live, every 2 s,
pausable.

### 4.6 Settings

![Desktop Settings](img/desktop-settings-light.png)

Header "Settings" with a subtitle. Cards of `Row`s: title + hint, control on
the right (ghost button, switch, segmented, swatches). An uppercase section
label may sit above a card (Global shortcuts, …).

The settings are split over seven tabs, a `Segmented` under the header:
**General · Desktop · Connection · DNS · Sharing · Ports · Notifications**.

- Each setting is in one tab only. Nothing is folded, and no tab is called
  Advanced. A tab without a setting on this computer is not shown (Desktop on
  a server's web page, for example).
- A tab whose changes make the core reload says so in one line under the
  tabs. Connection, DNS and Ports add that a wrong value can cut the network.
- Every row has an anchor (`data-anchor`). A link from another page calls
  `showAnchor`: it opens the row's tab, scrolls to the row and marks it, and
  keeps it in place while content above it loads.
- All tabs stay mounted, so text typed in a field is still there after a
  change of tab. Settings opens on General after a start; until Linker's
  window is closed or reloaded it comes back to the last tab.
- A part that grows by itself (Tailscale's devices, in Sharing) comes last in
  its tab, so it moves nothing.
- Search covers all tabs: the tab bar gives way to the results, grouped under
  each tab's name. Clearing the search returns to the tab from before.
- Left and Right change tabs, Tab enters the tab's content.

---

## 5. Mobile adaptation

### 5.1 What stays identical

Colours and their meaning, words (shared strings), the order of things on
each page, what each page shows and does not show, the status line, the
mode control, latency display, the current-item treatment, one primary
action per screen, the absence of big switches, the tone.

### 5.2 What adapts

| Desktop | iPhone | Android |
| --- | --- | --- |
| Sidebar (main pages) | Tab bar, at most 5 tabs | Bottom navigation bar, at most 5 |
| Advanced section | Rows in Settings that push pages | Same |
| Page header (title + subtitle + buttons) | Inline navigation title on every page (none on Home), no large titles: compact like the desktop's header and Home; buttons in the toolbar on the same row; subtitle as the first muted line of the list | Header row: title + icon actions; subtitle under it |
| Dialog | Sheet (medium/large detents); alert only to confirm destruction | Modal bottom sheet; AlertDialog only to confirm destruction |
| Popover / menu | `Menu` | Dropdown menu |
| Hover reveals (edit pencil, row actions) | Swipe actions and context menu | Long press / overflow |
| Toast bottom right | Toast above the tab bar | Same (not system Toasts, which cannot be styled) |
| Tooltips | Accessibility labels | `contentDescription` / tooltips on long press |
| ⌘/Ctrl shortcuts | — | — |
| Side-by-side cards | Stacked, in the same order | Same |

**Tabs** follow the desktop's main pages in the desktop's order, and only
main pages are tabs: **Home, Lines, Sites (iPhone) / Apps (Android),
Settings**, plus at most one more main page a platform supports. Requests,
Subscriptions, Rules, Policy groups and Logs are Advanced on the desktop, so
on phones they are rows in Settings (Subscriptions may also be reached from
the Lines toolbar).

### 5.3 Touch targets without big controls

Hit areas are at least 44 × 44 pt (iOS) and 48 × 48 dp (Android). Reach that
with padding and `contentShape` / `minimumInteractiveComponentSize`, not by
drawing the control bigger. Visual sizes on phones:

- Buttons: 32–36 pt/dp tall in rows and on Home, 44–48 only as the single
  primary action of a sheet or empty state.
- Segmented: 32–36 tall, full card width.
- Rows: 44–56 tall (dense lists 44; rows with two lines 56–64).
- Icon buttons: 20–22 icon in a 44/48 hit area.
- Switch: the platform's standard switch, tinted `accent2`.
- No control on any screen is larger than 48 pt/dp in its smaller dimension.

### 5.4 Phone Home

<p>
<img src="img/phone-home-light.png" width="300" alt="Phone Home, connected, light">
<img src="img/phone-home-dark.png" width="300" alt="Phone Home, connected, dark">
<img src="img/phone-home-off.png" width="300" alt="Phone Home, off">
</p>

*Mock-ups at iPhone 15/16 size (393 × 852 pt), built from the desktop's
tokens and strings: connected (light, dark) and off. The content ends about
80 pt above the tab bar.*

The phone Home is the desktop Home with the desktop-only parts left out and
the rest stacked. It fits a 393 × 852 pt screen (iPhone 15/16; also a
360 × 780 dp Android phone at default font size) without scrolling in the
common state (connected or off, no alert). Budget: 852 − 59 status bar −
83 tab bar = 710 pt; the layout uses about 630.

No navigation title (the status title is the header; hide the navigation
bar or use an inline title without a large title). 16 pt gutter, 12 pt
between cards.

1. **Status card** (≈ 150 pt): dot + "Connected" / "Direct mode" / "Not
   connected" (title2/22, semibold) and on the right a 32 pt button:
   **"Turn on"** (primary) when off, **"Turn off"** (ghost) when on. Under it
   one muted line, truncated: "You're online through Japan · Tokyo", or the
   start error with its hint (2 lines max). Then ↑ and ↓ speed in mono
   17 semibold on one line with today's total on the right, and a 36 pt
   sparkline (flat dashed line when off). Turning off follows the platform:
   it stops the VPN (iOS `NEVPNManager`, Android `VpnService`); "Direct
   mode" stays the pause, as on desktop.
2. **Line card** (≈ 76 pt): "Line" + "Change ›"; flag (28), the place or
   "Automatic (fastest)" (headline/16 semibold), the line's name in muted;
   signal bars and latency on the right. The quality colour lives in the
   bars here, so the status line does not repeat it. Tap opens Lines.
3. **Mode card** (≈ 110 pt): "How should Linker work?"; segmented Rule /
   Global / Direct across the card (32–36 pt); the chosen mode's sentence
   (2 lines max).
4. **Fastest lines** (fills the rest, ≈ 200 pt): "Fastest lines" + "All ›";
   rows of 40 pt (flag, name, place, latency), as many as fit, the current
   one on a `soft` tint; display only, "All ›" or the card opens Lines.
   **Phones:** the card always takes
   the rest of the screen and is never empty. A phone tests speed only
   while its VPN is on, so "no line tested yet" is common there, and an
   empty lower half read as unfinished in testing. Before any test it shows
   **Sites online** while connected (the sites in use now and the line each
   goes through: the phone's "Apps online", since iOS does not say which
   app) or, when off or before the first request, the lines with their
   places and "Test speeds on the Lines page…".

**Not on phone Home:** a big round or full-width connect button, a brand
header or logo row, a large navigation title, status chips (IPv6, DNS, LAN
access, Enhanced mode, system proxy are desktop settings), At a glance
tiles and country chips, the network check, Apps online, the exit IP, a
Sites card or other shortcut cards. They are on their pages.

**Alerts** take one slim notice card (≤ 64 pt) at the top, above the status
card, and the Fastest lines card gives up rows to make room, so Home still
does not scroll: a failed start (in the status line itself), VPN permission
refused, a subscription plan expired or used up, an update needed by the
VPN extension. One notice at a time, the most urgent.

**No lines yet:** Home is the welcome state (the desktop's welcome text,
"Paste a share link" primary, "Add subscription" and "Scan QR code" ghost),
centred, no status card. **Guide active:** the guide.

**Large text:** at accessibility sizes Home may scroll; the order stays the
same and nothing is hidden except Fastest lines rows.

### 5.5 Other pages on phones

- **Lines:** same order as desktop: Automatic row (or Add, without one), group choices, region
  chips (scrolling sideways), "Shown n of N", grouped rows. Toolbar: Test
  speed, locate, search, filters. Tap a row to choose; rename by context
  menu / long press. Cards view is optional on phones. **iPhone:**
  the platform's search field under the title; Test speed on the leading
  side, and a ⋯ menu (Locate, filters) and Add on the trailing side, so the
  inline title stays centred: five
  floating buttons above a large title looked heavy. Pull to refresh tests
  the lines shown. Row details stay on one line: the place, then the exit
  IP (or "Guessed from the name").
- **Sites / Apps:** rows with the current route as a small capsule menu on
  the right (the segmented route does not fit), the same choices in the same
  order as the desktop's segmented control.
- **Subscriptions:** rows (name, "N lines · updated … · every 12h", plan
  bar, failure); swipe for update and remove; Add (+) and Update all in the
  toolbar; add in a sheet.
- **Requests:** rows as on desktop, filters as a segmented All / Open /
  Ended / Failed plus search; details in a sheet.
- **Settings:** grouped rows, same groups and order as desktop where the
  setting exists on the phone, then an Advanced group with Subscriptions,
  Requests, Policy groups, Rules, Modules.

---

## 6. Review checklist

Use this for every UI change, on every platform. A "no" needs a reason in
the PR.

**Layout**
- [ ] Home still fits the screen without scrolling (desktop 1100 × 800;
      iPhone 393 × 852; Android 360 × 780 dp) in the connected, off and
      one-alert states.
- [ ] No control is bigger than a 40 px desktop button / 48 pt/dp phone
      control; touch targets are still ≥ 44 pt / 48 dp.
- [ ] At most one primary button on the screen.
- [ ] Nothing scrolls sideways at the narrowest supported width (desktop
      860 px; phones 320 pt / 360 dp).
- [ ] Order and content match the page spec in §4/§5; nothing from the
      "not on Home" lists was added.

**Tokens and components**
- [ ] Colours are tokens only; `good`/`warn`/`bad` only for state; no
      `text-accent` on an accent tint.
- [ ] Type sizes, radii and spacing come from §2; numbers that change are
      mono with tabular figures.
- [ ] Existing components are used (card, row, segmented, latency, notice,
      toast, dialog/sheet) instead of new look-alikes.
- [ ] Icons from Lucide (desktop, Android) or the SF Symbol in §2.6 (iOS),
      stroke style.
- [ ] Light and dark both checked, with at least two accents (mist and
      mono).

**States**
- [ ] Loading, failed-to-load (with Try again), empty and no-match states
      exist and say what to do.
- [ ] Errors are in plain words with the fix next to them; no raw error
      text without a reason code mapping.
- [ ] Reduced motion respected.

**Words**
- [ ] Every string comes from the shared dictionary (`i18n.tsx`, copied by
      the phone scripts) in all three languages; no hard-coded English.
- [ ] "Line" on everyday pages, "node" only on technical ones; buttons say
      what they do.

**Accessibility**
- [ ] Every icon-only button has a label; focus is visible (desktop) and
      VoiceOver/TalkBack read the status line as one sentence.
- [ ] Dynamic Type / font scale up to the largest default size keeps the
      layout readable (Home may scroll only at accessibility sizes).

**Evidence**
- [ ] Screenshots of the changed screens in light and dark are in the PR
      (desktop: `make ui-smoke`; phones: simulator/emulator at the sizes
      above).

---

## Gaps against this standard

Audited on `main` at `7ba5341`. Ordered by impact. Each item names the file
and what to change; the platform owners turn them into tasks.

### iPhone (`ios/App`)

**Status:** all twelve items are done (#258, #262, #265); kept for the record.

1. **Big round connect button on Home.** `ConnectButton`
   (`Design/Components.swift`, 116 pt circle in a 144 pt frame with a halo,
   40 pt symbol) takes about 60% of the visible Home. Replace it with the
   status line's small button: "Turn on" (primary, 32 pt) when off, "Turn
   off" (ghost) when on, on the right of the status title
   ([§5.4](#54-phone-home)). Remove `ConnectButton`.
2. **Home scrolls.** Content is about 990 pt in a `ScrollView` against
   about 610 pt visible. After item 1, also: drop the large navigation
   title "Linker" (hide the bar), drop the Sites card from Home (Sites is a
   tab or a Settings row), let Fastest lines show only the rows that fit
   (`GeometryReader`), and keep the status card to dot/title/button, one
   sentence, speeds on one line and a 36 pt sparkline.
3. **Status card centred and stacked.** The status sentences are centred
   under the button and the quality line is a separate line. Left-align as
   on desktop; one muted sentence; the quality colour moves into the line
   card's bars.
4. **Tabs.** Requests is a tab, but it is an Advanced page; Sites (a main
   page, and on iPhone the stand-in for Apps) is not. Tabs: Home, Lines,
   Sites, Settings; move Requests to Settings → Advanced (with
   Subscriptions, Rules, Modules, Policy groups). Requests' tab icon
   `list.bullet.rectangle` becomes `dot.radiowaves.left.and.right` where it
   appears as a row.
5. **Errors as system alerts.** Every failure shows an `.alert` "Something
   went wrong". Use the toast's error form (red title, hint, 6 s) for
   failed actions and the status line / a notice for lasting problems; keep
   alerts for confirming destruction.
6. **Hard-coded English** in Settings ("Import nodes", "Paste", "Import",
   "About"), Subscriptions ("Remove") and Sites (the iPhone note). Add keys
   to `web/src/i18n.tsx` and copy them with
   `ios/scripts/strings-from-i18n.mjs`. "Import nodes" should say "lines".
7. **Primary button 48 pt full width** (`PrimaryButtonStyle`) is used
   outside sheets and empty states. Default to a 36 pt, content-width
   button; keep full width only for a sheet's or empty state's single
   action. Control radius 10, not 12.
8. **Fastest lines latency** is in `fg`; Lines latency uses bars. Follow the
   latency rule (neutral number next to bars; Fastest shows no bars, so the
   number is neutral mono). Mark the current row with the `soft` tint, not a
   filled badge.
9. **Lines spacing** uses literal 16/4/12 instead of `Space` tokens
   (`LinesPage.swift`); sort is a `Toggle` on the group page but a menu
   picker on Lines. Use tokens; use the same sort menu on both.
10. **Import box inline in Settings** (a `TextEditor` section titled
    "Import nodes" in `SettingsView.swift`): move import to a sheet from
    Lines → Add, as on desktop.
11. **Loading** shows a bare `ProgressView` on Sites and Subscriptions; use
    the muted "Loading…" line and the load-failed card with Try again.
12. **docs/ios-design.md** describes the big connect control and "Tap the
    button to connect"; update it to point here when the items above land.

### Android (`android/app`)

1. **Full-width 52 dp Connect / Disconnect button on Home**
   (`HomeScreen.kt`, `ConnectionCard`). Replace it with the status line's
   small button on the right of the title: "Turn on" (primary) when off,
   "Turn off" (ghost) when on, 32–36 dp visual in a 48 dp hit area. The
   labels become the desktop's "Turn on" / "Turn off" (not "Connect" /
   "Disconnect").
2. **Brand header on Home** (30 dp logo + "Linker", about 50 dp). Remove
   it: the status card is Home's header.
3. **Home only just fits.** About 650–680 dp of content against about
   660 dp visible, in a `verticalScroll`; the welcome card or an error makes
   it scroll. With items 1–2 and speeds on one line plus a sparkline, add
   Fastest lines (rows that fit) and show errors in the status line or one
   notice that takes room from Fastest lines.
4. **Speeds as two big columns** (22 sp each, with 20 dp gaps around).
   Use one line of mono speeds and a 36 dp sparkline, as in §5.4.
5. **Tabs.** Requests is a tab but is Advanced on desktop. Tabs: Home,
   Lines, Apps, Settings; Requests joins Rules, Modules and Overrides under
   Settings → Advanced. Update `docs/android-plan.md` §5, which still lists
   four tabs without Apps and Navigation Compose.
6. **Confirmations.** Apps uses system `Toast`s; other screens confirm
   nothing; errors are `ErrorNote` cards. Add the shared toast (panel card
   above the bottom bar: success 2.5 s, error with hint 6 s, Undo 12 s) and
   use it everywhere for action results.
7. **Primary/ghost buttons are 44 dp (52 large)** with 18 dp icons. Default
   visual height 36 dp (48 dp hit area), icon 16–18 dp; "large" only for a
   sheet's or empty state's single action.
8. **Page headers.** `PageHeader` title is 28 sp; Settings has no subtitle
   while Lines, Apps and Requests have one. Use 22–24 sp and give every
   page header its desktop subtitle.
9. **Requests loading** shows nothing while the list is null; use the
   "Loading…" line and the load-failed card.
10. **Actions in headers** mix icon-only (Lines) and text ("Close all" on
    Requests). Icon buttons with labels for frequent actions; a text button
    only for a destructive or rare one, and the same choice on every page.
11. **Apostrophes:** Android-only strings use curly apostrophes in Android-only strings; the
    desktop's English uses straight ones (`cf3f1ff`). Match the shared
    strings.

### Desktop follow-ups

Small inconsistencies the desktop should fix so the phones copy the right
thing:

1. "Tap the button to connect" (`home.tapToConnect`) refers to the removed
   big button; change it to "Turn Linker on to connect" in all three
   languages.
2. Latency colour: `DelayCell` is neutral and `Latency` is coloured; apply
   the rule in [Latency](#latency) and use one component.
3. Notice edges are 2 px on Sites/Apps and 3 px on Lines; use 3 px.
4. Add `home.turnOff` ("Turn off", 关闭, 關閉) to `i18n.tsx` and to the
   phone copy scripts, for the phones' status-line button (the desktop
   does not show it on Home).
5. Below 860 px the desktop layout breaks (Home's three-column grid does not
   stack). The LAN web UI can be opened on a phone; it should stack like
   §5.4 below about 640 px.

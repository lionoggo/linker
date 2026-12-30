# Appearance

The colour tokens below are one part of the design standard for every
Linker client; type, spacing, components, page layouts and the rules the
phone apps follow are in [design/ui-standard.md](design/ui-standard.md).

Settings → General → **Appearance** sets light, dark or the computer's choice, and the
**Accent colour**: the one colour on top of black, white and grey. It colours
primary buttons, links, switches, the current item and the keyboard focus
ring.

## Accent colours

| Accent | Light mode (RGB) | Dark mode (RGB) |
| --- | --- | --- |
| Mist blue (`mist`, default) | 95 115 134 | 152 174 198 |
| Sage (`sage`) | 94 118 101 | 150 182 158 |
| Mint (`mint`) | 83 119 116 | 142 186 180 |
| Clay (`clay`) | 138 105 88 | 212 170 148 |
| Black and white only (`mono`) | the text colour, 18 18 20 | the text colour, 236 236 238 |

Each accent also has a second tone, `--accent2`: darker than the accent in
light mode, lighter in dark mode. Two more tokens are built from them:

- `--accent-ink` (`text-accent-ink`) is text on an accent tint (a badge or
  chip with `bg-accent/10`, `/15` or `/20`): `--accent2` in light mode,
  where the accent itself falls just short of 4.5:1 on a tint, and the
  accent in dark mode, as before.
- `--accent-hover` at `--accent-hover-alpha` is a primary button under the
  pointer: `--accent2` in light mode (it used to be the accent at 90%,
  which left button text at about 3.7:1), the accent at 90% in dark mode,
  as before.

Before LNK-84 the light accents were lighter (mist 116 140 164, sage 118 148
126, mint 104 148 144, clay 182 138 116) and light text on an accent button
reached only about 3:1. Dark mode looked as before at that change, checked by
comparing screenshots of both versions pixel by pixel; only Settings →
Appearance differs, where the swatches now show each colour's dark tone and
the hint is new. Mono is unchanged too, except that a primary button under
the pointer in light mode is now solid instead of 90%.

## Contrast

WCAG 2 contrast ratios, rounded down. Normal text needs 4.5:1 (AA), the focus
ring 3:1 against what is around it. The page is `--bg` and cards are `--panel` (both
light 255 255 255, dark 26 26 28), set apart by a hairline edge; dialogs,
menus and popovers use `--raised` (light 255 255 255, dark 36 36 40). Button text is `--bg` on the accent; under the pointer, `--bg` on
`--accent-hover` at its opacity over the panel or the page, whichever is
lower. Ink is `--accent-ink`. The tint is the accent at 15% over the panel
(selected states such as the Logs page's level badge). The focus ring is the
accent at 85% opacity over the panel or the page. The column in brackets is
for reference only: the UI does not put `text-accent` on a tint.

| Accent | Theme | Button text | Button text, hover | Accent text on panel | Accent text on page | Ink on panel | Ink on page | Ink on tint | accent2 on panel | accent2 on page | (accent text on tint) | Focus ring vs panel | Focus ring vs page |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| mist | light | 4.90 | 6.66 | 4.90 | 4.90 | 6.66 | 6.66 | 5.51 | 6.66 | 6.66 | 4.05 | 3.64 | 3.64 |
| mist | dark | 7.61 | 6.40 | 7.61 | 7.61 | 7.61 | 7.61 | 5.79 | 9.74 | 9.74 | 5.79 | 5.85 | 5.85 |
| sage | light | 4.93 | 6.66 | 4.93 | 4.93 | 6.66 | 6.66 | 5.51 | 6.66 | 6.66 | 4.08 | 3.66 | 3.66 |
| sage | dark | 7.84 | 6.59 | 7.84 | 7.84 | 7.84 | 7.84 | 5.93 | 10.06 | 10.06 | 5.93 | 6.01 | 6.01 |
| mint | light | 4.93 | 6.62 | 4.93 | 4.93 | 6.62 | 6.62 | 5.47 | 6.62 | 6.62 | 4.07 | 3.66 | 3.66 |
| mint | dark | 8.13 | 6.82 | 8.13 | 8.13 | 8.13 | 8.13 | 6.11 | 10.23 | 10.23 | 6.11 | 6.22 | 6.22 |
| clay | light | 4.95 | 6.71 | 4.95 | 4.95 | 6.71 | 6.71 | 5.55 | 6.71 | 6.71 | 4.09 | 3.68 | 3.68 |
| clay | dark | 8.25 | 6.91 | 8.25 | 8.25 | 8.25 | 8.25 | 6.18 | 10.24 | 10.24 | 6.18 | 6.30 | 6.30 |
| mono | light | 18.71 | 18.71 | 18.71 | 18.71 | 18.71 | 18.71 | 13.57 | 18.71 | 18.71 | 13.57 | 12.14 | 12.14 |
| mono | dark | 14.72 | 12.09 | 14.72 | 14.72 | 14.72 | 14.72 | 9.69 | 14.72 | 14.72 | 9.69 | 10.89 | 10.89 |

`internal/webui/contrast_test.go` reads the colours from `web/src/index.css`,
fails when a pair drops below its threshold and prints this table with
`go test -v -run TestAccentContrast ./internal/webui`. It also fails when a
component puts `text-accent` on an accent tint (use `text-accent-ink`), and
checks that the dark ink and hover are the dark accent as before.

## Page and text greys

| Token | Light mode (RGB) | Dark mode (RGB) |
| --- | --- | --- |
| `--bg`, `--panel` | 255 255 255 | 26 26 28 |
| `--raised` | 255 255 255 | 36 36 40 |
| `--sidebar` | 238 238 240 | 17 17 19 |
| `--line` | 229 229 233 | 50 50 55 |
| `--muted` (secondary text) | 92 92 100 | 164 164 172 |

Secondary text keeps 4.5:1 on the page, cards, the sidebar and what floats
over the page (`TestMutedContrast`): at least 5.72:1 in light mode and 6.25:1
in dark mode.

## Status colours

Green, amber and red say how things are, often as text, so they are not part
of the accent choice and keep 4.5:1 on the panel, the page, the sidebar and
their own tint at 15%.

| Token | Light mode (RGB) | Dark mode (RGB) |
| --- | --- | --- |
| `--good` | 45 112 73 | 132 186 150 |
| `--warn` | 135 91 18 | 218 182 118 |
| `--bad` | 166 62 52 | 222 136 124 |

The light tones were lighter before (good 92 150 112, warn 190 146 80, bad
192 98 88), which fell below 4.5:1 on white. The dark tones are unchanged.
`TestStatusContrast` in the same test file checks them.

## Where the choice is kept

The accent colour is a preference of this computer, so Linker keeps it in its
state (`state.json` in Linker's folder, mode 0600), not in the profile: a
profile shared or restored on another computer does not change it. The
desktop app's window and the LAN web UI (a router's web page) read it from
Linker, so they show the same colour. A change made in one window shows in
every other open window on its next status poll, within about 2 seconds (a
hidden browser tab may wait until it is shown again).

Each browser or window also caches the colour, only to paint it before
Linker first answers, so the page does not flash the default.

The first time a window of this version starts, a colour chosen earlier in
that browser (older versions kept it only there) is handed to Linker once,
if Linker has none yet. If Linker already has one, Linker's wins and the
browser's old choice is dropped.

Not affected: the tray or menu-bar icon and menu, and the native parts of the
window (title bar, system dialogs) follow the operating system, not the
accent colour. The iPhone app reads the accent from its Linker the same
way and can change it in Settings > Appearance
([ios-design.md](ios-design.md)); light or dark is its own choice there,
as in each browser or window.

The Android app uses the same colours (`android/app/src/main/java/dev/linker/android/ui/Theme.kt`,
checked against `index.css` by `ThemeTest`) and follows the accent its
Linker keeps, as the desktop app does; Settings → Appearance there sets it
and chooses light, dark or the phone's setting. Its home screen widget
uses the accent last seen.

Light, dark or system stays a choice of each browser or window: a phone
using the LAN web UI can follow its own dark mode while the computer stays
light.

From the command line and for AI agents:

```bash
linker settings show                 # "accent": "mist", "accent_chosen": false
linker settings set --accent sage --dry-run
linker settings set --accent sage    # mist, sage, mint, clay or mono
```

MCP: `get_settings` and `set_settings` with `accent`. API: `accent` in
`GET /v1/status` and GET/PUT/PATCH `/v1/settings` ([api.md](api.md)).

## Glass sidebar (macOS)

Settings → General → **Glass sidebar**, next to Appearance: the sidebar and the title
bar strip above it show Liquid Glass, so the desktop's colours come through.
It is off by default, takes effect at once, and off is the ordinary opaque
window. The content to the right is always solid.

The switch is shown only in the macOS app on macOS 26 or later. Older macOS,
Windows, Linux, the LAN web UI and a browser have no switch and a solid
sidebar.

The choice is kept in the app window's web storage (`linker.glass`), like
light, dark or system: it is not in the profile, the daemon's state or the
API. The page asks the app over the webview's message handler and the app
answers whether it offers glass and whether it shows
(`web/src/glass.ts`, `cmd/linker-app/glass_darwin.go`, `internal/glass`).

The sidebar stays solid, and the line under the switch says why, while:

- **Reduce transparency** or **Increase contrast** is on (also when changed
  while Linker runs);
- the web view refuses to be made clear, or the glass view cannot be made.

If a future WebKit accepts the private key below and ignores it, the app
cannot tell: the switch stays on and the sidebar is its tint over the web
view's own background, solid and readable.

In full screen there is nothing behind the window, so the glass looks flat
grey. At launch in dark mode the sidebar may be a plain dark grey for under a
tenth of a second before the glass is there.

### Sidebar contrast on glass

The sidebar is `--sidebar` at 45% (light) or 68% (dark) over the glass, and
its secondary text is darker or lighter than usual: `--muted` 50 50 56 (light)
and 208 208 214 (dark). These were set from captures on macOS 26, not
computed: they depend on what the system material does with what is behind
it. Measurements are in
[testing/glass-sidebar-20261227.md](testing/glass-sidebar-20261227.md).

### Private API and the App Store

A `WKWebView` can only be made clear through its private `drawsBackground`
key. Linker compiles that only with `-tags private_mac_apis`, which
`make app` adds through `MAC_APP_TAGS` (so local, preview, CI and release
builds of the macOS app have it; the CLI and other platforms do not).

The Mac App Store allows only public API (guideline 2.5.1). A build for it
must use `make app MAC_APP_TAGS=`, which leaves the key out and offers no
switch. That alone does not make Linker acceptable there: it also needs the
sandbox (guideline 2.4.5), and it already calls another private method
(`-[WKWebView _close]`). Notarisation of the direct download is not App
Review; that the key does not affect it is expected but has not been tried
with this build.

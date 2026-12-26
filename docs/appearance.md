# Appearance

The colour tokens below are one part of the design standard for every
Linker client; type, spacing, components, page layouts and the rules the
phone apps follow are in [design/ui-standard.md](design/ui-standard.md).

Settings → **Appearance** sets light, dark or the computer's choice, and the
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
reached only about 3:1. Dark mode looks exactly as before, checked by
comparing screenshots of both versions pixel by pixel; only Settings →
Appearance differs, where the swatches now show each colour's dark tone and
the hint is new. Mono is unchanged too, except that a primary button under
the pointer in light mode is now solid instead of 90%.

## Contrast

WCAG 2 contrast ratios, rounded down. Normal text needs 4.5:1 (AA), the focus
ring 3:1 against what is around it. The page is `--bg` (light 246 246 247,
dark 10 10 11), the panel (cards, dialogs) `--panel` (light 255 255 255, dark
22 22 24). Button text is `--bg` on the accent; under the pointer, `--bg` on
`--accent-hover` at its opacity over the panel or the page, whichever is
lower. Ink is `--accent-ink`. The tint is the accent at 15% over the panel
(selected states such as the Logs page's level badge). The focus ring is the
accent at 85% opacity over the panel or the page. The column in brackets is
for reference only: the UI does not put `text-accent` on a tint.

| Accent | Theme | Button text | Button text, hover | Accent text on panel | Accent text on page | Ink on panel | Ink on page | Ink on tint | accent2 on panel | accent2 on page | (accent text on tint) | Focus ring vs panel | Focus ring vs page |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| mist | light | 4.53 | 6.17 | 4.90 | 4.53 | 6.66 | 6.17 | 5.51 | 6.66 | 6.17 | 4.05 | 3.64 | 3.43 |
| mist | dark | 8.67 | 7.15 | 7.92 | 8.67 | 7.92 | 8.67 | 6.07 | 10.13 | 11.10 | 6.07 | 6.04 | 6.46 |
| sage | light | 4.56 | 6.17 | 4.93 | 4.56 | 6.66 | 6.17 | 5.51 | 6.66 | 6.17 | 4.08 | 3.66 | 3.45 |
| sage | dark | 8.93 | 7.36 | 8.15 | 8.93 | 8.15 | 8.93 | 6.22 | 10.46 | 11.45 | 6.22 | 6.21 | 6.65 |
| mint | light | 4.56 | 6.13 | 4.93 | 4.56 | 6.62 | 6.13 | 5.47 | 6.62 | 6.13 | 4.07 | 3.66 | 3.45 |
| mint | dark | 9.26 | 7.62 | 8.46 | 9.26 | 8.46 | 9.26 | 6.41 | 10.64 | 11.65 | 6.41 | 6.42 | 6.88 |
| clay | light | 4.58 | 6.21 | 4.95 | 4.58 | 6.71 | 6.21 | 5.55 | 6.71 | 6.21 | 4.09 | 3.68 | 3.47 |
| clay | dark | 9.40 | 7.73 | 8.58 | 9.40 | 8.58 | 9.40 | 6.49 | 10.65 | 11.67 | 6.49 | 6.51 | 6.97 |
| mono | light | 17.32 | 17.32 | 18.71 | 17.32 | 18.71 | 17.32 | 13.57 | 18.71 | 17.32 | 13.57 | 12.14 | 11.46 |
| mono | dark | 16.77 | 13.55 | 15.31 | 16.77 | 15.31 | 16.77 | 10.20 | 15.31 | 16.77 | 10.20 | 11.25 | 12.10 |

`internal/webui/contrast_test.go` reads the colours from `web/src/index.css`,
fails when a pair drops below its threshold and prints this table with
`go test -v -run TestAccentContrast ./internal/webui`. It also fails when a
component puts `text-accent` on an accent tint (use `text-accent-ink`), and
checks that the dark ink and hover are the dark accent as before.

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

# Tailscale as one setting

Date: 2026-12-30. Branch `lionoggo/tailscale-choice`, from `main` d91293cf.
Reviewer: none (checked by the author only).

## Changes

- The Tailscale card in Settings › Sharing starts with an ordinary row: a hint
  and one control, Off / External app / Built-in. The primary button, the
  status line and the "..." menu are gone.
- Choosing a value opens the same confirmation as before, with the same
  request, blocks and texts. The control keeps the current mode until the
  change is saved. The mode is read in two places (the tailnet's status and
  the settings); between the two answers the saved mode is shown, so
  switching between External app and Built-in does not pass through Off.
- Only with Built-in, an Account row opens below, with one button: Log in
  while logged out, Manage otherwise. When connected, the devices follow in
  the same order, five at most. Manage opens the full list, so "Open the
  device list" is gone; "View all N devices" stays when there are more.
- The state "Not logged in" of a computer that had joined before (its login
  expired) now has Log in too; it starts the login at once, as for a new one.
- A read that failed is said in the row, with a link that tries again.
- Search in Settings also finds the card by "External app", "Built-in" and
  "Account".

Where the old menu's actions went:

| Before | Now |
| --- | --- |
| Off: button "Log in to Tailscale" | Built-in |
| Off: menu, Switch to external client | External app |
| External: button and menu, Enable built-in Tailscale | Built-in |
| External: menu, Stop keeping the external client | Off |
| Built-in: menu, Switch to external client | External app |
| Built-in: menu, Disable built-in Tailscale | Off |
| Built-in: button, Log in to Tailscale | Account, Log in |
| Built-in: button, View devices or Open the device list | Account, Manage |

## Verification

| Check | Result |
| --- | --- |
| `npm run typecheck`, `npm test` | pass, 94 tests |
| `scripts/ui-smoke/smoke.cjs` | 300 pass, 0 fail, 1 left out |
| the same with `UI_SMOKE_WEB=1` | 306 pass, 0 fail, 1 left out |
| `scripts/ui-smoke/tailscale.cjs` | 40 pass, 0 fail |
| `make web`, `make vet` | pass |
| `make test` | 59 packages pass, 2 fail in the sandbox and pass outside it |
| phone string scripts, `--check` | pass, no copied text changed |

`smoke.cjs` ran in three parts side by side, each on a daemon of its own; the
checks every part repeats are counted once. The two packages are
`internal/instance` and `internal/appicon` (`TestRealIconOnMac`). `make` stops
there, so its two XHTTP runs were started by hand: both pass.

WebKit runs `tailscale.cjs` up to "a row opens its device from the keyboard",
where it stops on `main` as well: a click does not focus the panel's More
button there, so Escape closes the panel instead of the menu. The steps
before it pass, those for choosing a mode among them; the ones after it, such
as every state at 860 px, ran in Chromium only.

The new steps cover each mode chosen from each other one, Cancel, Escape, a
refused change, the keyboard, the search in every mode, external mode without
account or devices, late settings, and every state at 860 px in three languages
(clipped text, font sizes, the control on one row, sideways scroll). With the
mode not held between the two reads, the step for late settings fails, as it
should.

All answers about Tailscale were made up; no tailnet was joined. The test
daemon had a home and a Helper label of its own, and a sandbox kept it from
`networksetup`, `scutil`, `osascript`, `launchctl` and the real Helper's
socket. The step "enhanced mode where the helper is not running" was left out:
on a Mac it can turn enhanced mode on for real. CI runs it on Linux.

Not checked: a real tailnet, the desktop app's own window, a real Windows
computer, a screen reader.

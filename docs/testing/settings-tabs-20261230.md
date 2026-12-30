# Settings in tabs

Date: 2026-12-30. Branch `lionoggo/settings-tabs`, from `main` c464b748.
Reviewer: none (checked by the author only).

## Changes

- Settings has seven tabs: General, Desktop, Connection, DNS, Sharing, Ports,
  Notifications. Nothing is folded and nothing is called Advanced. A tab with
  no setting on this computer is not shown.
- Installing or upgrading the Linker Helper is in Connection, under Enhanced
  mode, with the same confirmation and password step. The Tailscale card, its
  panel and Devices name that place; the card and the panel link to it.
- The Backup & restore and Tunnel audit rows are gone. The sidebar shows both
  pages at every width, in the app and on the web page. (Tunnel audit is
  missing from the sidebar only where the daemon has no audit, and there the
  Settings row had nothing to open either.)
- Connection, DNS, Sharing and Ports say that most changes briefly interrupt
  connections while Linker is on. In the daemon, a changed profile setting
  goes through `setSettings` and `apply`, which starts the core again when it
  runs. A few things there do not (looking up a name, choosing an exit node),
  hence "most".
- A link to a row opens its tab, scrolls to the row and marks it. For six
  seconds it keeps the row in place while content above loads, until the
  person scrolls, clicks or types.
- All tabs stay mounted, so typed text is kept. The last tab is remembered in
  the window only: a new window or a new start opens General.
- Search covers all tabs, under each tab's name, and goes back to the tab
  from before when cleared.

`linker://open?page=settings` and the notification of a network policy name
only the page, not a row: they open Settings on its current tab, as the
backend sends no row.

## Verification

| Check | Result |
| --- | --- |
| `npm run typecheck`, `npm test` | pass, 94 tests |
| `scripts/ui-smoke/smoke.cjs` | 296 pass, 0 fail |
| the same with `UI_SMOKE_WEB=1` | 301 pass, 1 fail, see below |
| `scripts/ui-smoke/tailscale.cjs` | 28 pass, 0 fail |
| `make vet` | pass |
| `make test` | 59 packages pass, 2 fail in the sandbox and pass outside it |
| phone string scripts, `--check` | pass, no copied text changed |

The failure in the web run was a step still looking for the IPv6 switch in the
old folded section ("accent: stays when another setting is changed right
after it"). It now opens Connection; the accent steps were run again on the
web page (109 pass, 0 fail), not the whole web run.

The Go tests ran in the sandbox described below. There
`internal/instance` (it starts `ps`) and `TestRealIconOnMac` fail; both
packages pass when run alone without it. `make` stops at that point, so its
two XHTTP runs were started by hand: both pass.

The new steps, "Settings tabs: ...", check that every setting is there once
(Mac, Windows without administrator rights, no Tailscale, a server's web
page), every link from another page at 1100 and 860, typed text across tabs,
the keys, and clipped text, font sizes and sideways scroll in every tab in
three languages at both widths.

A preview app with a home of its own was looked at on macOS in dark with the
glass sidebar on: General, Connection, Sharing, and the link from Tailscale
to the Helper. It was not turned on.

Nothing here ran against the real Helper, system proxy or profile: the test
daemon had a Helper label of its own, and a sandbox kept it from
`networksetup`, `scutil`, `osascript`, `launchctl` and the real Helper's
socket. So turning enhanced mode on for real, and the real password step of
installing the Helper, were not run; the install flow was checked against a
simulated answer.

Not checked: a real Windows computer (its state is simulated), a screen
reader, Safari as the browser of the web page.

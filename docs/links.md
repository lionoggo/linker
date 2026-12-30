# linker:// links

The Linker app opens `linker://` links, so launchers, shortcuts and scripts can
switch the mode, choose a line or show a page with one click.

| Link | Does |
| --- | --- |
| `linker://mode/rule`, `linker://mode/global`, `linker://mode/direct` | Switches the mode |
| `linker://select?group=Proxy&member=Japan%2001` | Chooses a line in a policy group (names are URL-encoded) |
| `linker://open` or `linker://open?page=rules` | Shows the window, on a page: `home` or `overview` (Overview), `locations`, `rules`, `devices`, `requests`, `stats`, `diagnostics`, `audit`, `agents`, `profile`, `backups`, `settings`; the older `apps`, `sites`, `policies` and `subscriptions` open the pages that took them over |
| `linker://route?site=example.com&via=US&for=1h` | Sends a site through a line for a while, without changing your rules: a [temporary rule](profile.md) that ends by itself. `for` is `1h`, `4h` or `tonight` (until 23:59 local time); `via` is `proxy` (the line chosen on Overview), `auto` (the fastest), `direct`, a country code such as `US`, or `node:<line>`. Links cannot remove rules or block sites (`off` and `reject` are not accepted) |
| `linker://install-config?url=<subscription address>&name=<name>` | Adds a subscription: the "one-click import" button of a provider's website (the same form as `clash://install-config`). The address should be URL-encoded; an unencoded one works too (its own `?…&…` parameters after `url` stay part of it). `name` is optional: without it, the address's `#name` or `name=`, else its host. An address you already added is updated instead; a name in use gets a number; it is read every 12 hours. `http` addresses are accepted with a warning that they are not encrypted. The dialog shows the domain as punycode (`xn--…`) when it has non-Latin letters, so a look-alike domain does not pass for a familiar one. An unencoded address cannot carry its own `url=` or `name=` parameter: those are read as the link's (as in Clash Verge Rev) |

## Safety

Any program or web page can open a link, and the system does not say which one
did. So:

- **Only the actions above.** A link with another action, a parameter missing,
  repeated or unknown, or a value too long or malformed does nothing but bring
  the window up. A link may be up to 4096 characters (a subscription address
  in it up to 2048), each other value up to 200. Nothing from the link is written to logs.
- **Changes ask first.** Before a link switches the mode, chooses a line or
  routes a site, the window shows what it wants ("A link from another program
  or web page wants to: Send chat.openai.com through United States until
  21:30") with **Allow** and **Cancel**. The end of a temporary route is fixed
  when the link arrives, so it ends when the dialog said. The dialog
  does not name the sender because Linker cannot know it. Esc cancels; Enter
  does not allow. A pending link expires after two minutes, and a newer one
  replaces it.
- **Don't ask again** is per kind of action, each on its own: mode changes,
  line choices (any group and line, not just the one in that link), or
  temporary routes. **Settings → Desktop → Links that run
  without asking** lists them, and **Ask again** undoes it.
- **Adding a subscription always asks**, with no **Don't ask again**. The
  dialog shows the subscription's name and the provider's domain, never the
  whole address: it carries the provider's token. The address stays in the
  app (it is not shown in the window, logs or events) and is read only once
  you allow it. Only `http` and `https` addresses up to 2048 characters are
  accepted, without a user name or password in them; names and addresses
  with control or invisible characters (such as U+202E, which reverses the
  text after it) are refused. **Allow** waits a second after the dialog
  changes, so a newer link that replaces the pending one is not approved by
  a click meant for the old one.
- `linker://open` changes nothing and never asks.

## Where it works

- **macOS**: the app registers the scheme in its `Info.plist`. Linker Preview
  uses `linker-preview://` so links never reach the wrong app.
- **Windows**: the app registers `linker://` for the current user each time it
  starts (`HKEY_CURRENT_USER\Software\Classes\linker`). Linker Preview does not.
- **Linux**: the `.deb`, `.rpm` and AppImage desktop entries register
  `x-scheme-handler/linker`. Opening a link while Linker runs hands it to the
  running app; this needs a D-Bus session (any desktop session has one).

### clash:// links

Providers' "one-click import" buttons open `clash://install-config?url=…`.
**Settings → Desktop → Open clash:// links** (off by default) makes
Linker take them: they work exactly like `linker://install-config` (the
same checks, always asking first), and every other `clash://` action only
brings the window up. Linker never claims `clash://` when it is installed,
so a client already set up keeps its links until you turn this on.

- **Desktop app only.** It changes this computer's link handlers, so it is
  in the app's Settings (`GET`/`PUT /v1/app/clash-links` on the app's own
  backend) and not in the CLI, MCP or the daemon API.
- **The switch shows the system, not a saved flag.** When you start Linker
  or open Settings, it asks the system who handles `clash://` now. If you
  later choose another client for these links, the switch turns off by
  itself and Linker forgets what it saved.
- **Turning it off** puts back the handler from before, but only while
  Linker is still the handler: a newer choice is never overwritten. If the
  previous app cannot be put back (it was uninstalled, or there was none on
  macOS), Linker stays registered but treats the links as off and only
  brings its window up for them.
- **Windows**: the whole `HKEY_CURRENT_USER\Software\Classes\clash` key is
  saved, then pointed at Linker, and the saved key is put back when it is
  turned off (with no per-user key before, the key is removed and a
  machine-wide handler applies again). If the app moved, the key is
  updated at the next start. When an app was chosen for `clash` in
  **Settings → Apps → Default apps** (a `UserChoice` under
  `…\Shell\Associations\UrlAssociations\clash`), Windows uses that one
  and apps cannot change it: Linker says so instead of turning on; choose
  Linker there.
- **Linux**: while it is on, Linker writes
  `~/.local/share/applications/dev.linker.app-clash.desktop` (hidden,
  declaring `x-scheme-handler/clash`, pointing at this executable or
  AppImage) and runs `xdg-mime default` with it. The packaged
  `dev.linker.app.desktop` does not list `clash`, so Linker is not offered
  for these links while it is off. Turning it off makes the previous default
  the default again, removes only Linker's entry from the `clash` lines of
  `~/.config/mimeapps.list` and `~/.local/share/applications/mimeapps.list`
  (other apps stay), and deletes that file. Needs `xdg-mime`.
- **macOS**: not offered yet. The code asks Launch Services to make Linker
  the handler (macOS may confirm this a moment later) and puts the previous
  app back when it is turned off, with `clash` not declared in `Info.plist`;
  the switch appears once that has been checked on a Mac.
- Linker Preview does not offer it.
- **Before uninstalling**, turn it off so the previous client gets its links
  back. If Linker was removed with it on: on Windows delete
  `HKEY_CURRENT_USER\Software\Classes\clash` (or reinstall your client); on
  Linux delete `dev.linker.app-clash.desktop` and run `xdg-mime default
  <client>.desktop x-scheme-handler/clash`. Linker's saved state is
  `clash-links.json` in its data folder.

The CLI daemon (`linker daemon run`) does not open links; use the CLI there
(`linker mode set --mode global`).

## Examples

### Terminal

```sh
open "linker://mode/global"            # macOS
xdg-open "linker://mode/rule"          # Linux
start "" "linker://open?page=requests" # Windows (cmd)
```

### macOS Shortcuts and AppleScript

Linker takes these links rather than its own Shortcuts actions or an AppleScript
dictionary: the same short list of actions, the same confirmation, on every
supported macOS version.

- **Shortcuts**: add **Open URLs** with `linker://mode/global`. Pin the shortcut
  to the menu bar or give it a keyboard shortcut.
- **AppleScript**:

  ```applescript
  open location "linker://select?group=Proxy&member=Japan%2001"
  ```

A temporary route for the next hour, from a terminal or a launcher:

```sh
open "linker://route?site=chat.openai.com&via=US&for=1h"
```

### Raycast

Create a **Quicklink** (Raycast → Create Quicklink): name it "Linker: Global",
link `linker://mode/global`. With a query, one Quicklink chooses any line:
`linker://select?group=Proxy&member={Query}`.

### Alfred

Create a **Web Search** (Alfred Preferences → Features → Web Search → Add Custom
Search) with the URL `linker://select?group=Proxy&member={query}` and a keyword
such as `line`, or a workflow with a keyword input connected to **Open URL**
`linker://mode/{query}`.

The first time, Linker asks before the change; tick **Don't ask again** if you
use the shortcut often.

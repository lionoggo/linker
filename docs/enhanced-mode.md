# Enhanced mode

Normally Linker sets itself as the system proxy. Apps that honour the system proxy (browsers, most desktop apps) go through it; apps that ignore it (games, many command-line tools, Docker, some chat apps) go straight out and never see Linker's rules.

Enhanced mode adds a virtual network interface (TUN) that takes every app's traffic. Linker then routes all of it with the same rules, groups and per-app choices, and names the app behind each connection.

Turn it on in the app (Overview or Settings), or with the CLI and MCP:

```bash
linker tun on
```

```bash
linker tun off
```

## Windows: the app runs elevated

Windows uses a different model from macOS and Linux. The first time enhanced
mode is turned on, Linker asks for administrator rights once (UAC) and restarts
itself elevated; the proxy core then creates the TUN interface in that same
elevated app process. There is no Linker Helper service. This is the same model
as v2rayN or Clash Verge Rev without service mode.

- An administrator account is needed for that one UAC prompt; a standard
  account cannot use enhanced mode.
- While enhanced mode is on, the **whole app** runs elevated, not only the
  core: the UI, the profile and the agent API are in the same administrator
  process. That isolates less than the macOS/Linux Helper. Quit Linker when
  enhanced mode is not needed if that matters.
- Turning enhanced mode off keeps the elevated process until the next start;
  the next normal launch is not elevated.
- Started at login with enhanced mode saved on, Linker starts in normal mode
  and Overview/tray offer **Restart as administrator**; it never prompts for UAC at
  login by itself. Dismissing UAC leaves everything as it was.
- DNS follows the TUN interface (`auto_route` + `strict_route`), as on other
  platforms. Quitting, killing the process or a crash removes the interface
  and restores the system DNS. A killed process can leave the system proxy
  pointing at Linker's stopped port; the next start repairs that before
  anything else.
- Linker Preview has its own data directory and API port; use it to test this.
  The SYSTEM-service Helper design for Windows is paused; see
  [windows-enhanced-mode.md](windows-enhanced-mode.md).

## The Linker Helper (macOS and Linux)

On macOS and Linux, creating a network interface needs administrator rights while Linker itself runs as you. A small service, the Linker Helper, runs the proxy core as root, and Linker drives it over a local socket. Everything else (profile, rules, the app, the API) stays in your user account.

The first time you turn enhanced mode on, the app installs the helper; macOS asks for your administrator password once. Installing again replaces it. On macOS the helper is a launchd service:

| | |
|---|---|
| Binary | `/Library/PrivilegedHelperTools/dev.linker.helper` (root-owned, so other programs cannot replace it) |
| Service | `/Library/LaunchDaemons/dev.linker.helper.plist` (starts at boot, restarts if it exits) |
| Socket | `/var/run/dev.linker.helper.sock` |
| Folder and log | `/Library/Application Support/dev.linker.helper/` |

The preview app and its bundled `linker-preview` CLI use `dev.linker.helper.preview` instead, with a separate `linker-preview` data directory and API port 9098. Explicit `--home`, `LINKER_HOME`, and daemon/helper flags still override these defaults for isolated tests. A renamed symlink to an official CLI is not a preview build.

### The Helper in the app bundle (macOS 13 and later)

This applies to apps signed with a Developer ID. macOS ties the approval
to the signature, and the ad hoc signature of a local build changes with
every build, so such an app installs and updates its Helper with the
administrator password.

On macOS 13 and later, turning enhanced mode on registers the Linker
Helper that comes inside the app (SMAppService) instead of installing one
with the administrator password:

1. The first time, macOS asks you to allow it: the app opens **System
   Settings › General › Login Items & Extensions**, where you switch on
   Linker (under "Allow in the Background"). Settings › Connection
   › Enhanced mode says the Helper waits for approval and has an **Open
   System Settings** button; `linker status` says `helper_registration: requires_approval`, and
   `linker helper approve` opens the page. Then turn enhanced mode on again.
2. From then on launchd runs the Helper from the app. Updating Linker
   updates it: when the new version's Helper differs (see below), the app
   asks the running Helper to restart into the new build, with no password,
   and connects again by itself. A start (or a config check) made while the
   Helper is between processes waits up to 20 seconds for it to answer
   instead of failing at once with "connection refused" (Linker's log says
   it is waiting); if it does not come back, the error says the Linker
   Helper is restarting: try again in a moment.
3. If macOS will not register it (the app is not signed with a Developer
   ID, as in a local build, or the plist is missing), or on macOS 12, the
   app installs the Helper with the administrator password as before; the
   app's log says why.

To remove it, switch Linker off in System Settings › General › Login Items
& Extensions, or move the app to the Trash. A Helper installed the old way
is removed with `sudo linker helper uninstall`.

How it works: the app also carries its Helper: `Contents/Library/LaunchDaemons/<label>.daemon.plist`
runs the bundled `linker` CLI as `helper run --label <label> --managed`
(`dev.linker.helper.daemon`; the preview's is `dev.linker.helper.preview.daemon`,
so the two never meet). Registered with SMAppService, it is approved once in
System Settings › General › Login Items & Extensions, and from then on it is
the Helper in the app: replacing the app replaces it, without the
administrator password. The plist is the same for every user, so this Helper
finds its owner (the only user it serves) itself:

- a Helper installed the old way names its owner (`--owner-uid` in
  `/Library/LaunchDaemons/<label>.plist`): that owner is kept;
- otherwise the owner kept in its folder (`owner`, root's);
- otherwise, on its very first start, the user logged in at the screen. The
  helper log says which uid it took. `sudo linker helper set-owner` gives it
  to another user (it restarts).

On its first start it also replaces a Helper installed the old way: it stops
that service (which puts DNS and forwarding back as it stops), removes its
plist and binary, and keeps the folder with its recovery records, which it
finishes itself. Its owner can ask it to restart into the build now in the
app (after an update), at most once a minute. The socket, the folder and the
checks on what it runs are the same as before.

#### Checking on a real Mac

The bundled Helper records its PID and Helper revision at startup in
`helper.log`, and logs returned errors before exiting. Unrecovered Go panics
and fatal runtime errors are saved separately in `crash.log` in the same
Helper folder (both files are private, mode `0600`). `helper.log` is capped:
at 10 MB it becomes `helper.log.1` (replacing the one before) and a new one
starts, and a larger log left by an earlier Helper is cut to its last 10 MB
when the Helper starts. These runtime messages
would otherwise go to launchd's unrecorded stderr, rather than through Go's
ordinary logger. When investigating an unexpected restart, keep these files
and the PID/timestamps from `launchctl print system/<label>.daemon` and the
launchd unified log. A missing crash log does not rule out a crash in an
older Helper that did not capture runtime output.

Both files are root's, but the Helper hands their ends to its owner, over
the same owner-only socket as everything else, so no `sudo` is needed:
`linker helper log` prints the end of `crash.log` (64 KB at most, with
when it was last written, about when the last crash happened: the stacks
carry no time) and the last 200 lines of `helper.log`. Diagnostics reports
(`linker diag export`) carry them too, as
`helper_crash` and `helper_log` (and `helper-crash.txt`, `helper-log.txt` in
the zip), masked like the rest of the report. These files hold the Helper's
own messages and Go stacks, never node data. A Helper from Linker 0.5.1 or
older cannot hand them over: `linker helper log` and the report say to
update Linker (Overview's **Update now**, or `linker helper update`). While the
Helper does not run at all, an administrator can still read them:
`sudo tail -c 65536 "/Library/Application Support/dev.linker.helper/crash.log"`.

With the Linker Preview from the **Signed Mac preview** workflow (Developer
ID signed and notarized; a local `make preview-app` is signed ad hoc, which
macOS may refuse to register):

1. **First approval.** A Mac with no Linker Helper: turn enhanced mode on.
   System Settings opens at Login Items & Extensions; Settings ›
   Connection › Enhanced mode says it waits for approval. Allow Linker, turn enhanced mode on
   again: it works, without a password prompt. `sudo launchctl print
   system/dev.linker.helper.preview.daemon` shows it running from the app;
   `/Library/Application Support/dev.linker.helper.preview/helper.log` says
   which uid claimed it, and `owner` holds that uid.
2. **Update without a password.** Replace the app with a build whose
   Helper revision differs, connected in enhanced mode. Overview shows Update
   now; press it: no password, the Helper restarts (its log says so) and
   Linker connects again. A second press within a minute is refused.
3. **Migration from the old Helper.** On a Mac with a Helper installed the
   old way (`/Library/LaunchDaemons/dev.linker.helper.preview.plist`), with
   enhanced mode on: update and approve as in 1. The old plist and
   `/Library/PrivilegedHelperTools/dev.linker.helper.preview` are gone, the
   folder stays, the owner is the old `--owner-uid`, DNS settings are
   normal after stopping, and `dns-backup.json`/`forwarding-backup.json`
   are not left behind.
4. **Preview beside the official app.** Both installed, each with its own
   Helper (`dev.linker.helper.daemon`, `dev.linker.helper.preview.daemon`):
   approving or updating one does not touch the other.
5. **Declined.** Switch Linker off in Login Items & Extensions: enhanced
   mode says it waits for approval again; nothing else changes.
6. **Removal.** Move the Preview app to the Trash: its Helper stops;
   enhanced mode in the official app keeps working.
7. **macOS 12** (if available): the password install, as before.

### When the Helper needs an update

A Linker update does not always need a new Helper. The Helper carries a
revision: a fingerprint of the code that runs in it (the Helper, the
embedded proxy core and sing-box, the packages they use, and the Go
release they are built with). The app
compares that revision, not its version number, so a release that changes
only the app, the web UI or the docs keeps the installed Helper, and asks
for no password. When the code that runs in the Helper changed, an update is
due: `GET /v1/status` has `helper_update`, and while enhanced mode runs in that
Helper also `helper_stale`; Overview then shows **Update now** and the tray menu
**Update Linker Helper**. A Helper from before revisions needs an update once.

Such a Helper stays `ready` and keeps working while it speaks this Linker's
protocol and runs the same core. When it does not, `helper` is `outdated` and
turning enhanced mode on updates it first.

Updating replaces the Helper process, which stops the core running in it.
Linker connects again in the new Helper by itself when it was connected
before (in enhanced or normal mode); when it was off, it stays off. If it
cannot connect again, it says so (a notification, and the error in
`linker event list`); press Connect on Overview.

For developers: `internal/helperrev/revision.txt` is the revision. After
changing code that runs in the Helper, run `make helper-revision` and
commit the file; a test (`internal/helperrev/revgen`) fails while it is
stale.

From a terminal:

```bash
sudo linker helper install
```

```bash
linker helper status
```

```bash
sudo linker helper uninstall
```

### When the Helper restarts by itself

The Helper can exit without Linker asking (on macOS this has happened right
after the computer woke from sleep), and the system starts it again with no
core running. Linker notices within about 5 seconds, and at once after a
wake: while it is on with its core in the Helper (you started it and have
not stopped it), it starts the core again in the new Helper, as **Turn on**
does. While the Helper is away it waits for it to answer. Overview says
**Reconnecting…** meanwhile, Linker's log says "Linker Helper restarted
unexpectedly; reconnecting" and then "reconnected", and the notification
`helper.recovered` says it is back. A start that fails is tried again after
5, 10, 20 and 40 seconds; after 5 failed tries Linker gives up, Overview and
the notification `helper.recover_failed` say why, and **Turn on** starts it
again (so does the next wake). It never undoes a stop, a switch out of
enhanced mode, or a start of your own that failed: each try is checked
again under the same lock as turning Linker on and off.

### Linux

On Linux with systemd the helper is a system service, installed the same way (`sudo linker helper install`, or by Linker itself in a desktop session: polkit asks for your password once):

| | |
|---|---|
| Binary | `/usr/local/lib/dev.linker.helper/linker` (root-owned) |
| Service | `/etc/systemd/system/dev.linker.helper.service` (starts at boot, restarts if it exits; the owner's home is read-only to it) |
| Socket | `/run/dev.linker.helper.sock` |
| Folder | `/var/lib/dev.linker.helper/`; the log is in the journal: `journalctl -u dev.linker.helper` |

Without systemd (or to try it out), run it as root yourself: `sudo linker helper run` (with `sudo`, `--owner-uid` defaults to your user). It runs in the foreground until stopped.

Where Linker cannot install the helper itself (the CLI daemon on macOS; Linux without systemd, or without polkit in a desktop session), Settings says so up front and shows the command to run (`sudo linker helper install`, or `sudo linker helper run` on Linux without systemd, with `--label` for a non-default helper); the switch turns on once the helper answers. `GET /v1/status` reports the same in `helper_setup`.

#### DNS on Linux: nothing to change, nothing to restore

On Linux the helper does not touch the system's DNS settings (`/etc/resolv.conf`, NetworkManager, systemd-resolved's global settings):

- With **systemd-resolved** (Ubuntu, Fedora and most current desktops), the core sets DNS on its own interface only (`resolvectl dns`/`domain ~.` for that link), so resolved sends every query there. That setting belongs to the interface: when enhanced mode stops, or the helper is killed and the interface disappears, it goes with it.
- **Without systemd-resolved**, whatever resolver `/etc/resolv.conf` names (a public server, the router, or a local forwarder such as dnsmasq or unbound on `127.0.0.1`) sends its queries out over the network, and every outgoing packet now goes through the interface, where the core answers DNS.

Either way there is no saved state that a crash could leave behind, unlike macOS, whose resolver bypasses the virtual interface and so has to be pointed at Linker.

The routing rules enhanced mode adds (`ip rule`) are in a range of the helper's own (table `24000`+ and priorities `20000`+, different for the preview helper, away from sing-box's defaults that other tools use). The core removes them when it stops; if the helper is killed before that, they are harmless (their table is empty once the interface is gone) and the helper removes exactly those when it starts again. `scripts/tun-e2e` tests both, including a `kill -9`.

### What the helper accepts

The helper runs as root, so it trusts nothing it is sent:

- **Who may connect.** The socket belongs to the user who installed the helper (mode `0600`), and each connection's peer is checked by the kernel (`LOCAL_PEERCRED` on macOS, `SO_PEERCRED` on Linux): only that user and root are served.
- **What it runs.** Every config is filtered before the core sees it. Logs never go to a file. The cache file lives in the helper's own folder. The controller listens on loopback only. The checked file inputs (local rule sets and `*_path` fields such as certificates and keys) are restricted to the installed user's home, as described below.

On macOS and Linux, file inputs checked by the helper (local rule sets and
`*_path` fields, including arrays) must be existing regular files owned by the
installed user, with owner-read permission. Symlinks below home, hard links,
missing files and special files are rejected. A symlinked home itself is
resolved before anchoring the home directory.

The helper opens each component with `openat` and `O_NOFOLLOW`, then copies
from that file handle into a helper-owned 0700 directory with 0600 files. The
core receives only those private copies, retained until it stops or is
replaced. Each rule set has a copy in a folder of its own, never shared with
a certificate read from the same file. Editing an original certificate or
local rule set requires applying the configuration again. Each preparation
permits at most 64 files, 32 MiB per file and 128 MiB total. Temporary
Check inputs and failed reloads are removed, and so are the
`config-inputs-*` directories a helper that crashed left behind, when it
starts again. Other sing-box filesystem
features require a separate policy review; these checks are not a general
filesystem sandbox. Windows core activation remains disabled.

### Rule lists change without a restart

When a rule list or geo data Linker downloads has new contents, Linker sends
them to the helper (`POST /ruleset/update?tag=…&format=…`, the contents as the
body), which replaces its private copy. The core notices the new file and loads
it, usually within 0.2 seconds, without touching open connections.

- The request carries bytes and the rule set's tag, never a path, and the
  helper opens no file of the user's for it. Only a rule set of the running
  configuration can be replaced, with the format it has, within the size
  limits above. At most four updates hold a temporary file at once, and a
  client has 10 seconds to send one.
- The new file is checked in the running core before it replaces the copy, and
  the helper answers once the core says it loaded it. When the core cannot take
  it (IP ranges that are new in a list a DNS rule uses, the first rule about a
  Wi-Fi name, a file it cannot read) or does not confirm it within 3 seconds,
  Linker restarts the core once, as it does for a list's first copy, a list
  that a named DNS policy uses, or a rule that changed. `reload_reason` in
  [`POST /v1/rulesets/update`](api.md) and the events say why. Geo data from a
  background update never restarts the core: what the core cannot take waits
  for the next reload, and after a helper that did not answer the next update
  tries again.
- The system's DNS cache is flushed once after a batch of updates.
- A helper from before this keeps working: Linker restarts the core for a
  changed list, and new geo data waits for the next reload. `linker ruleset
  list` and the Rules page say that updating the helper avoids it.

## How it behaves

- The interface gets `172.19.0.1/30` and `fdfe:dcba:9876::1/126` (IPv4 only where the system has no IPv6), with automatic and strict routes, so traffic cannot slip around it. When the system refuses the interface its IPv6 address (Windows with IPv6 switched off by the `DisabledComponents` registry value or unbound from adapters, which answers "set ipv6 address: Element not found"), Linker starts it again with IPv4 only, notes so in the events, and keeps to IPv4 until it restarts.
- With IPv6 turned off (Settings, or `ipv6: false`), the interface still takes IPv6, so it cannot leave around the proxy, but connections to public IPv6 addresses are refused as they start: the app's attempt is reset at once and it falls back to IPv4 (apps with their own DNS, such as WeChat, try IPv6 addresses even when Linker answers names with IPv4 only). The Requests page lists each refusal as rejected, "IPv6 is off". Private and ULA IPv6 (the LAN, a tailnet) work as before. Linker's own connections (a subscription, an update, a rule list; the CLI is the same program) are not refused: IPv6 off is for the apps. One limit remains: names still resolve to IPv4 only, so a provider reachable only over IPv6 by name, going direct, cannot be fetched while IPv6 is off in enhanced mode; turn IPv6 on for it. If an app still misbehaves, turning IPv6 on is the way out.
- With `ipv6: false` and `ipv6_allow_ula: true`, non-public IPv6 (ULA `fc00::/7`, link-local, loopback) resolves and follows the rules, while public IPv6 stays filtered from DNS answers and refused by the route rule; public IPv6 entries in `dns.hosts` are ignored with a warning, the TUN still keeps its IPv6 address, Fake IPv6 is off (in rule mode AAAA queries go to the direct resolver only, and just its ULA addresses are kept; in global mode nobody is asked and AAAA is empty, except for `dns.policy`, `fake_ip_filter` and local names), and where the system has no IPv6 the setting has no effect: Linker warns and runs as with plain `ipv6: false`. Enhanced mode also requires a Linker Helper that advertises the IPv6 ULA filter capability; an older Helper is refused with an update prompt.
- Linker's own outgoing connections are bound to the real network interface, so they do not loop back in.
- DNS queries are answered by Linker's DNS settings. macOS's resolver sends its queries out of the real network interface, never into the virtual one, so on macOS the core also answers DNS on `127.0.0.1:53`, and while enhanced mode runs the helper points every network service's DNS server there (and flushes the DNS cache, so answers cached before, poisoned ones on a censored network, are not reused). The previous DNS settings are saved in the helper's folder. The updated helper restores them only while the current value still matches Linker's installed value, verifies the result, preserves external changes and keeps failed recovery records for retry. See [network audit](network-audit.md). A "system" DNS server in your DNS settings means the network's own server (DHCP) in enhanced mode, since the system's resolver now points at Linker. Because a router's DNS server can stop answering while the rest of the network works, that server has public fallbacks: when it has not answered a lookup within 400 ms (or fails), Linker also asks 223.5.5.5 and 1.1.1.1 and takes the first answer. When it keeps not answering (three lookups in a row), lookups go to the fallbacks at once, without waiting the 400 ms, and the network's server is checked in the background (at most every 5 seconds) and used again as soon as it answers; Overview's network check and `linker status` say so meanwhile (`direct_dns` in `GET /v1/status`); check the router, or set a DNS server explicitly (`linker settings set --dns-direct 223.5.5.5`), which is then used as given, without fallbacks.
- **Fake IP** (on by default; `fake_ip: false` in the profile turns it off): apps' DNS queries are answered with addresses from `198.18.0.0/15` (and `fc00::/18` where the system has IPv6, except with `ipv6: false`, including `ipv6_allow_ula: true`, where Fake IPv6 is off and AAAA answers stay real), which Linker maps back to the names. A line then receives the name, not an address, and resolves it at its end, so poisoned answers no longer matter and apps do not wait for a real lookup. Names in `dns.hosts` get their mapped addresses and names in `dns.policy` their server's real answer (see [DNS](profile.md#dns)); names that rules send direct, and local names (`.lan`, `.local`, `.localdomain`, `.home.arpa`, Tailscale's `.ts.net`), still get real addresses. `linker dns query --name <domain>` shows which applies and what an app gets. Fake answers live 30 seconds, and the mappings are kept across reloads (in the helper's cache file), so apps holding one keep working while Linker reloads and stale ones are gone soon after enhanced mode stops.
- Updating Linker from inside the app keeps the proxy working when the Linker Helper is installed: the core moves into the helper (or is already there), keeps running while Linker is replaced, and the new Linker takes it over. Without the helper the proxy pauses for the few seconds Linker is away.
- Turning it off is quick: the core stays in the Linker Helper, without the virtual interface, and serves the proxy port as before. It moves back inside Linker the next time the core starts (Linker restarts, or `linker core stop` and `start`). Moving it at once would mean waiting about 30 seconds: macOS keeps a port that root's closed connections used from another user until they expire.
- If the core cannot start in the helper, Linker goes back to normal mode instead of leaving the computer offline, and says why (`linker event list`).
- Turning it off works even when the profile no longer builds (a hand edit, a rule set gone): the setting is saved, and the core, which cannot be reloaded without it, stops (system proxy off, DNS put back); fix the profile (`linker profile check`), then start Linker again. The same holds for turning IPv6 and LAN access off.
- The system proxy setting is independent: with both on, browsers use the proxy port and everything else goes through the interface.
- With the [built-in tailnet](profile.md#tailnet), the core in the Helper resolves a relay's host name itself when the coordination server's DERP map gives no address for it (a self-hosted relay such as Headscale's embedded one). Those lookups take the direct resolver and never a Fake IP, so the relay connection is made to its real address; see [the Helper's own name lookups](helper-config-policy.md#the-helpers-own-name-lookups). `/etc/hosts` still answers them; `dns.hosts` does not. A relay the map gives by address needs no lookup at all.

See [Tunnel and route audit](network-audit.md) for read-only inspection, planned changes, optional Tailscale bypass, recovery records and verification limits.

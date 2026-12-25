# Enhanced mode

Normally Linker sets itself as the system proxy. Apps that honour the system proxy (browsers, most desktop apps) go through it; apps that ignore it (games, many command-line tools, Docker, some chat apps) go straight out and never see Linker's rules.

Enhanced mode adds a virtual network interface (TUN) that takes every app's traffic. Linker then routes all of it with the same rules, groups and per-app choices, and names the app behind each connection.

Turn it on in the app (Home or Settings), or with the CLI and MCP:

```bash
linker tun on
```

```bash
linker tun off
```

## The Linker Helper

Creating a network interface needs administrator rights, while Linker itself runs as you. So a small service, the Linker Helper, runs the proxy core as root, and Linker drives it over a local socket. Everything else (profile, rules, the app, the API) stays in your user account.

The first time you turn enhanced mode on, the app installs the helper; macOS asks for your administrator password once. Installing again (after an update) replaces it. On macOS the helper is a launchd service:

| | |
|---|---|
| Binary | `/Library/PrivilegedHelperTools/dev.linker.helper` (root-owned, so other programs cannot replace it) |
| Service | `/Library/LaunchDaemons/dev.linker.helper.plist` (starts at boot, restarts if it exits) |
| Socket | `/var/run/dev.linker.helper.sock` |
| Folder and log | `/Library/Application Support/dev.linker.helper/` |

The preview app and its bundled `linker-preview` CLI use `dev.linker.helper.preview` instead, with a separate `linker-preview` data directory and API port 9098. Explicit `--home`, `LINKER_HOME`, and daemon/helper flags still override these defaults for isolated tests. A renamed symlink to an official CLI is not a preview build.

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
replaced. Editing an original certificate or local rule set requires applying
the configuration again. Each preparation permits at most 64 unique files,
32 MiB per file and 128 MiB total. Temporary Check inputs and failed reloads
are removed; a crash may leave private `config-inputs-*` directories for
administrator cleanup after the helper has stopped. Other sing-box filesystem
features require a separate policy review; these checks are not a general
filesystem sandbox. Windows core activation remains disabled.

## How it behaves

- The interface gets `172.19.0.1/30` and `fdfe:dcba:9876::1/126` (IPv4 only where the system has no IPv6), with automatic and strict routes, so traffic cannot slip around it.
- With `ipv6: false` and `ipv6_allow_ula: true`, non-public IPv6 (ULA `fc00::/7`, link-local, loopback) resolves and follows the rules, while public IPv6 stays filtered from DNS answers and refused by the route rule; public IPv6 entries in `dns.hosts` are ignored with a warning, the TUN still keeps its IPv6 address, Fake IPv6 is off (in rule mode AAAA queries go to the direct resolver only, and just its ULA addresses are kept; in global mode nobody is asked and AAAA is empty, except for `dns.policy`, `fake_ip_filter` and local names), and where the system has no IPv6 the setting has no effect: Linker warns and runs as with plain `ipv6: false`. Enhanced mode also requires a Linker Helper that advertises the IPv6 ULA filter capability; an older Helper is refused with an update prompt.
- Linker's own outgoing connections are bound to the real network interface, so they do not loop back in.
- DNS queries are answered by Linker's DNS settings. macOS's resolver sends its queries out of the real network interface, never into the virtual one, so on macOS the core also answers DNS on `127.0.0.1:53`, and while enhanced mode runs the helper points every network service's DNS server there (and flushes the DNS cache, so answers cached before, poisoned ones on a censored network, are not reused). The previous DNS settings are saved in the helper's folder. The updated helper restores them only while the current value still matches Linker's installed value, verifies the result, preserves external changes and keeps failed recovery records for retry. See [network audit](network-audit.md). A "system" DNS server in your DNS settings means the network's own server (DHCP) in enhanced mode, since the system's resolver now points at Linker.
- **Fake IP** (on by default; `fake_ip: false` in the profile turns it off): apps' DNS queries are answered with addresses from `198.18.0.0/15` (and `fc00::/18` where the system has IPv6, except with `ipv6: false`, including `ipv6_allow_ula: true`, where Fake IPv6 is off and AAAA answers stay real), which Linker maps back to the names. A line then receives the name, not an address, and resolves it at its end, so poisoned answers no longer matter and apps do not wait for a real lookup. Names in `dns.hosts` get their mapped addresses and names in `dns.policy` their server's real answer (see [DNS](profile.md#dns)); names that rules send direct, and local names (`.lan`, `.local`, `.localdomain`, `.home.arpa`, Tailscale's `.ts.net`), still get real addresses. `linker dns query --name <domain>` shows which applies and what an app gets. Fake answers live 30 seconds, and the mappings are kept across reloads (in the helper's cache file), so apps holding one keep working while Linker reloads and stale ones are gone soon after enhanced mode stops.
- Updating Linker from inside the app keeps the proxy working when the Linker Helper is installed: the core moves into the helper (or is already there), keeps running while Linker is replaced, and the new Linker takes it over. Without the helper the proxy pauses for the few seconds Linker is away.
- Turning it off is quick: the core stays in the Linker Helper, without the virtual interface, and serves the proxy port as before. It moves back inside Linker the next time the core starts (Linker restarts, or `linker core stop` and `start`). Moving it at once would mean waiting about 30 seconds: macOS keeps a port that root's closed connections used from another user until they expire.
- If the core cannot start in the helper, Linker goes back to normal mode instead of leaving the computer offline, and says why (`linker event list`).
- The system proxy setting is independent: with both on, browsers use the proxy port and everything else goes through the interface.
- With the [built-in tailnet](profile.md#tailnet), the core in the Helper resolves a relay's host name itself when the coordination server's DERP map gives no address for it (a self-hosted relay such as Headscale's embedded one). Those lookups take the direct resolver and never a Fake IP, so the relay connection is made to its real address; see [the Helper's own name lookups](helper-config-policy.md#the-helpers-own-name-lookups). `/etc/hosts` still answers them; `dns.hosts` does not. A relay the map gives by address needs no lookup at all.

See [Tunnel and route audit](network-audit.md) for read-only inspection, planned changes, optional Tailscale bypass, recovery records and verification limits.

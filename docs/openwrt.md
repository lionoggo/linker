# Linker on OpenWrt

Linker runs on OpenWrt routers as a package: a background service that routes the traffic of every device on the LAN by your rules, with nothing to install on the devices. Phones, TVs and consoles just join the Wi-Fi.

Manage it in a browser on the LAN (Linker's own pages, the same as in the desktop app: open them from LuCI's **Services › Linker**, or sign in with a password) or over SSH with the `linker` command, the same CLI as on a computer. See [the research](research-openwrt.md) for the design and measurements.

## Requirements

- OpenWrt 23.05 or 24.10 (`.ipk`, for opkg), or OpenWrt 25.12 and later (`.apk`, for apk).
- 256 MB of RAM or more. 128 MB works with small rule lists.
- About 45 MB of free flash (the package is 15 MB; the program 43–45 MB once installed). Most routers with 128 MB or more of NAND flash have room; 16/32 MB NOR flash routers do not.
- arm64 (aarch64), armv7 or x86-64.
- Kernel modules `kmod-tun`, `kmod-nft-core` and `kmod-nft-nat`, which opkg or apk installs with the package from OpenWrt's feed.

## Install

Each release has two packages per CPU: `linker_<version>_openwrt_<arch>.ipk` for OpenWrt 24.10 and older (opkg), and `linker_<version>_openwrt_<arch>.apk` for OpenWrt 25.12 and later (apk). Both hold the same files. Pick the file for your router's CPU (`arm64` for aarch64 routers such as MediaTek Filogic or Qualcomm IPQ60xx, `armv7` for older ARM routers, `amd64` for x86 boxes), copy it to the router's `/tmp` and check it against `SHA256SUMS`.

On OpenWrt 24.10 and older, upload the `.ipk` in LuCI (System, Software, Upload Package), or over SSH:

```bash
opkg update
opkg install /tmp/linker_<version>_openwrt_arm64.ipk
```

On OpenWrt 25.12 and later, over SSH:

```bash
apk update
apk add --allow-untrusted /tmp/linker_<version>_openwrt_arm64.apk
```

`--allow-untrusted` is needed because the package is not signed with an OpenWrt feed key: check the file against `SHA256SUMS` first. `apk update` fetches the feed index, so apk can install the kernel modules the package depends on.

The package installs on any CPU, so pick the right file: if it is for another CPU, the install stops with a message saying which file this router needs (remove it with `opkg remove linker` or `apk del linker`, and install that one).

The service starts at once and at every boot. Its data, including the profile, is in `/etc/linker`; it is kept across package upgrades and sysupgrade.

## The web page

### From LuCI

With LuCI (the router's own web admin), the package adds **Services › Linker** (服务 › Linker). Signed in to LuCI, click it: Linker's web page opens, signed in, with no Linker password to set or type.

- The page opens on the address you opened LuCI with and the port from `/etc/config/linker` (`web_port`, or the port of `option web address:port`), always over `http://`, since Linker's page is plain HTTP even when LuCI uses HTTPS.
- If you opened LuCI on an address the page is not served on (the WAN address, or a VPN's), the entry says so instead, with a button for each address it is served on (the LAN's, for a device on the LAN) and a setting for where to serve it: **LAN only**, **Every address (also the WAN)**, **Off**, or an `interface:port` or `address:port` (`option web`, below). **Save & Apply** restarts Linker with it. The same shows when the page is served nowhere (no LAN found, an interface that is not there) and with `option web off`. When Linker is not running it says so.
- How it works: LuCI asks the router (an rpcd call, `luci.linker` `login_link`, allowed by the `luci-app-linker` ACL; LuCI's `root` has it) for a one-time sign-in code, which the router gets from `linker web login-link` over Linker's local API token. The code is random (256 bits), works once, within 60 seconds, and travels in the link's `#fragment`, so it never reaches a server log or another site. Nothing logs it. A browser on the LAN cannot make one: only root on the router can, through LuCI or SSH.
- It works before any Linker password is set. Such a session lasts until you set one (then sign in again, from LuCI or with the password); **Settings** has **Sign out**.
- Opening Linker gives full control of it, so it needs `write` on `luci-app-linker`. LuCI users with only read access see the entry and the setting, read-only, but cannot open Linker from it.
- Over SSH, `linker web login-link` prints a code and a path; open `http://<router>:9099/login#code=<code>` within 60 seconds.

The files (inert without LuCI): `/usr/share/luci/menu.d/luci-app-linker.json`, `/usr/share/rpcd/acl.d/luci-app-linker.json`, `/www/luci-static/resources/view/linker.js` and `/usr/libexec/rpcd/luci.linker`. Installing or removing the package reloads rpcd and LuCI's menu cache; if the entry does not show at once, sign out of LuCI and in again.

### With a password

To open the page without LuCI (from any device on the LAN, by its address), set a password once, over SSH:

```bash
linker web password        # asks twice; or: printf '%s\n' "$PW" | linker web password
```

On packages before v0.3.31 the command needs the service's data folder: `linker --home /etc/linker web password` (without it the password went to `/root/.config/linker` and the page kept asking for one). The sign-in page shows the exact command for your router.

Then open `http://<router address>:9099` (for example `http://192.168.1.1:9099`) on a computer or phone on the LAN and sign in. The pages are the desktop app's; **Settings** has **Sign out**.

- The page is served on the LAN network's addresses only (its device: `br-lan`, or `eth0` on a one-port box), not on the WAN: every address the LAN has (a second address, its IPv6 address), and it follows them when they change (a new LAN address set in LuCI, the LAN coming up after Linker). `option web` changes that (below).
- A router with no network named `lan` (some ImmortalWrt or custom setups): the LAN is the first network of the firewall zone named `lan` that has a device, else the device with one of the router's private IPv4 addresses that is not the WAN's (the `wan` zone's networks, the default route), a VPN's or a container network's. The log says which (`logread -e linker`). When none is found, the page is off and the log says how to serve it: `uci set linker.main.web='eth1:9099'` (your LAN's device), `'192.168.1.1:9099'`, or `all`, then `uci commit linker; /etc/init.d/linker restart`.
- It is plain HTTP, like LuCI without HTTPS: the password and the pages cross the LAN unencrypted. Use it only on a LAN you trust, and **do not forward port 9099 to the WAN** (no port forward, no firewall rule opening it): from the internet, use a VPN into your network instead.
- A wrong password is slowed down: after 5 from one address each try waits longer (2 s, 4 s, ... up to 5 minutes), one address can have only one try checked at a time, and at most 30 tries a minute are taken from all addresses together.
- A session ends after 12 hours without use, after 7 days in any case, when you sign out, or when the password changes (`linker web password` again, or the first password is set). `linker web password --clear` removes the password: nobody can sign in with one, only from LuCI (above).
- The password is stored as a bcrypt hash in `/etc/linker/web-password` (mode 600). The API token in `/etc/linker/daemon.json` stays on the router's loopback for `linker` and agents; it does not work on the web address.

## Set it up

In the web page, or over SSH with `linker` as on a computer (`linker --help`):

```bash
linker sub add --name my-subscription --url "https://..." --group Proxy
linker status
```

Then turn on router mode: on the web page's **Devices** page (Router mode), with `linker gateway on`, or in `/etc/linker/profile.yaml` (`linker profile get` / `linker profile set`, see [Router mode](profile.md#router-mode-gateway)):

```yaml
gateway:
  enabled: true
  interfaces: [br-lan]
```

and let OpenWrt's DNS server forward the LAN's lookups to Linker while it runs:

```bash
uci set linker.main.lan_dns=1
uci commit linker
/etc/init.d/linker restart
```

From then on, every device on `br-lan` goes through Linker's rules. The **Devices** page lists the LAN's devices, named from the router's DHCP leases with their MAC addresses, with their traffic and recent requests, and lets you pick how each one connects (follow the rules, the Overview page's line, a country, direct or blocked). A choice goes by IP address, so give a device a fixed address (LuCI: Network, DHCP and DNS, Static Leases) to keep it. The page warns when router mode is on but the LAN's DNS does not go to Linker yet. On the console: `linker device list`, `linker device route --ip … --via …`, `linker request list`.

## Settings (/etc/config/linker)

| Option | Default | |
|---|---|---|
| `enabled` | `1` | start at boot |
| `lan_dns` | `0` | dnsmasq forwards the LAN's DNS to Linker while it runs (a file in `/tmp`). When the daemon exits for any reason (stopped, crashed, or procd gave up restarting it) the file is removed and dnsmasq answers from its usual upstream again, so the LAN keeps DNS |
| `dns_server` | `127.0.0.1#1053` | where dnsmasq forwards; matches `gateway.dns_listen` |
| `memlimit` | empty | the daemon's `GOMEMLIMIT`; empty is a quarter of the RAM, between 32 and 256 MiB |
| `web` | `lan` | where the web page is served: `lan` (the LAN's addresses, as they come and change: the `lan` network's, else the `lan` firewall zone's, see above), `all` (every address of the router, the WAN's too: only when the WAN is on a private network), `off`, `interface:port` (`eth1:9099`: each of its addresses, also once it appears later), or `address:port` |
| `web_port` | `9099` | the web page's port with `web lan` and `web all` |

## Service

```bash
/etc/init.d/linker restart     # or stop, start
logread -e linker              # the daemon's log
```

If the daemon exits, procd starts it again and it resumes the core. Stopping the service removes the DNS forwarding, so the LAN falls back to plain DNS.

## Updates and removal

Install a newer `.ipk` or `.apk` the same way; the profile and your settings stay. If you edited `/etc/config/linker`, apk keeps your file and puts the new default beside it as `/etc/config/linker.apk-new` (opkg: `linker-opkg`). Linker does not update itself on a router and does not look for new releases (the service runs `linker daemon run --no-updates`). `opkg remove linker` or `apk del linker` stops it and removes the program; `/etc/linker` and an edited `/etc/config/linker` remain until you delete them.

# LAN proxy devices

The **Devices** page lets another device use this Mac's HTTP or SOCKS5
proxy and shows the clients that have used it. Sharing the proxy port
needs no enhanced mode. For devices that cannot use a proxy (consoles,
TVs, apps that ignore it, UDP), [gateway mode](#gateway-mode) makes this
computer their gateway.

## Connect a device

1. Connect the Mac and the other device to the same trusted network.
2. Open **Devices** and turn on **Allow LAN access**. Start Linker on the
   Overview page if the proxy is stopped.
3. Choose this Mac's IP address on that network. Enter that address and the
   displayed port in the other device's manual HTTP proxy settings, or
   SOCKS5 settings if supported. HTTP and SOCKS5 share the same port.
4. Keep the device's gateway and DNS settings unchanged.

The QR code contains only `IP:port` (IPv6 addresses are bracketed), or
`http://username:password@IP:port` with a [LAN password](#a-password-for-devices-on-the-network).
It helps copy the connection details; it is not an automatic configuration
profile. Setup details are hidden until
`allow_lan` is enabled. Addresses are interface candidates, not a test of
reachability. If a device cannot connect, check the Mac firewall and
router client isolation. The Mac must remain awake and connected.

Only traffic sent to this proxy uses Linker. Games, consoles, and apps
that ignore manual proxies need [gateway mode](#gateway-mode), especially
for UDP.

## Profile and rules

```yaml
listen: 127.0.0.1:7890
allow_lan: true
tun: false
rules:
  - SRC-IP-CIDR,192.168.1.50/32,Proxy
  - MATCH,Proxy
```

`allow_lan: true` makes the existing mixed proxy listen on `::` at the
configured port. Without a [LAN password](#a-password-for-devices-on-the-network)
the shared listener requires none; only enable sharing on networks you trust. It does not expose Linker's
control API or its local authenticated browser proxy. Disabling sharing
restores the profile's `listen` host. If that host is already a wildcard
or LAN address, adjust it to loopback in Settings to restrict access.

Without a password, LAN sharing only accepts connections from local
networks: loopback, the private IPv4 ranges (10/8, 172.16/12, 192.168/16),
IPv4 link-local, 100.64.0.0/10 (carrier-grade NAT and Tailscale), IPv6
unique-local (fc00::/7) and link-local addresses, and the subnets of this
computer's own networks, IPv4 and IPv6 (so a phone on the same Wi-Fi that
connects from its global IPv6 address is let in). Linker reads those
subnets when the core starts and reloads when they change (another
network, a new IPv6 prefix). Other connections to the shared ports are
refused, and the log says so at most once a minute. With a LAN password
the ports take any source that gives it, as before.

### A password for devices on the network

Settings → Sharing → **Allow devices on your network** → **Require a password** (or
`linker settings set --lan-user phone --lan-password -`) asks devices on the
network for a username and password on every proxy port opened to them: the
main port and the extra SOCKS and HTTP ports. The profile keeps it as
`lan_auth` (mode 0600, like the rest of the profile):

```yaml
allow_lan: true
lan_auth: {username: phone, password: "a long one"}
```

This computer needs no password: its apps and the system proxy keep using
`127.0.0.1` unchanged. Linker does this by listening on `127.0.0.1` without a
password and on each LAN IPv4 address with it, instead of on `::`. One listener
cannot ask some clients and not others, and a wildcard and a loopback listener
cannot be relied on to share one port: Linux refuses the second with "address
already in use" whichever comes first, and on macOS and Windows it depends on
socket options. Listeners on specific addresses (loopback and each LAN
address) share a port on all three. The addresses are the ones the Devices page
lists (tunnels and Linker's own enhanced-mode interface are left out); when
they change, joining another Wi-Fi for instance, the core reloads with the new
ones. IPv6 addresses are not opened while a password is on: devices connect
over IPv4.

On the device, set the HTTP proxy (or SOCKS5) to the address and port, turn on
its proxy authentication, and enter the username and password: on iPhone,
Wi-Fi → (i) → Configure Proxy → Manual, Authentication. Android's Wi-Fi proxy
settings have no password field: use an app that takes proxy links (it can
read the QR code). The Devices page shows the
username; the password and the QR code wait for **Show password**.

- Devices that use [gateway mode](#gateway-mode) or reach Linker through
  enhanced mode are not asked: they never connect to the proxy port.
- [Listeners](profile.md#listeners-and-sub-rules) keep their own `users`; the LAN password
  does not apply to them, and the browser listener stays on loopback.
- The API and CLI never show the password unless asked (`GET /v1/lan?secrets=true`,
  `linker device setup --secrets`), the log masks it, and failed logins in the
  log never show the password that was tried.
- A public backup leaves the password out. Restored on the same computer for
  the same username, it is kept; elsewhere it is missing, and then no port is
  opened to the network until one is set (Settings and the Devices page say so).

Turning **Require a password** off (`--clear-lan-password`) goes back to one
listener on `::`.

A device choice uses an ordinary `SRC-MAC` rule when Linker knows the
MAC from the operating system's neighbor cache. It follows the device across
address changes and combines its IPv4 and IPv6 traffic. Without a MAC, a
choice uses `SRC-IP-CIDR` (`/32` or `/128`). Device rules come before site,
app, category and subnet rules, including ad blocking. Global and Direct
modes set these rules aside. Choices affect new connections.

Existing IP rules keep their original meaning. The page offers **Tie rule to
this device** when that address currently has a known MAC. This explicit
conversion preserves the chosen policy; it refuses if the neighbor identity
has changed since the page was read. No existing rule is converted silently.
**Follow rules** removes that MAC's rules (or the exact IP rules when no MAC
is known), leaving subnet and compound rules intact.

Use the name button beside a device to save a personal label. A label follows
the MAC; without one, it belongs only to the IP address. Clearing the label
restores the name supplied by the core or DHCP, or the address. Naming does
not restart the core.

```sh
linker device setup
linker device list
linker device route --ip 192.168.1.50 --via direct --dry-run
linker device route --mac 02:00:00:00:00:01 --via direct
linker device route --ip 192.168.1.50 --mac 02:00:00:00:00:01 --bind --via direct
linker device route --mac 02:00:00:00:00:01 --via follow
linker device name --mac 02:00:00:00:00:01 --name TV --dry-run
linker device name --mac 02:00:00:00:00:01 --name TV
linker device name --mac 02:00:00:00:00:01 --name ""
```

Routes also accept `proxy` (the Overview page's proxy group), `auto`, `reject`, a country code, `node:<name>`
or `group:<name>`, as for `linker site route`. An explicit MAC works while offline.

## Identity and its limits

Linker reads existing neighbor entries on macOS, Windows and Linux. It sends
no discovery scans, ARP/NDP probes or reverse DNS queries. Only unambiguous
six-byte unicast MAC addresses are used. Snapshots are shared for about one second, with one OS reader at a time.
This computer’s own interface addresses (including TUN) skip client lookup.
A read failure clears identity instead of retaining an older success.
Another subnet, an expired or
incomplete entry, a conflicting address on overlapping networks, or an OS
read failure means **unknown**. A MAC rule then matches nobody; it never
falls back to that device's last IP address. The OS cache itself can lag
network changes, so this is convenient routing, not an authentication or
access-control boundary. A client can spoof a MAC.

Phones often use a private Wi-Fi MAC. It is normally stable per network on
iOS, but can rotate or change with privacy settings. A new MAC is a new
identity: rename it and choose its route again. Linker cannot safely infer
that two different MACs are the same physical device.

The core captures identity when routing a connection, including when it runs
in the Helper. Windows supplies its own passive lookup before sing-box's
native MAC matcher because sing-box's Windows neighbor resolver is a stub.
The Helper advertises passive MAC identity capture independently of its
revision. An older Helper remains usable: the daemon compiles MAC predicates
(including nested conditions and sub-rule tables) to that device's current
neighbor addresses, with a warning to update the Helper. With no known or
retained address, the MAC predicate matches nothing. The daemon checks
relevant bindings every second.
An entry merely expiring or temporarily becoming unreadable keeps its last
known binding on that network, so cache expiration does not cut connections.
New addresses are batched into at most one reload every 30 seconds; an
observed IP takeover by another MAC or a network change removes old bindings
immediately. Unrelated neighbor changes do not reload it. These old-Helper
reloads can briefly interrupt connections. An updated Helper matches MACs
directly and needs no such reload. Cached evidence can lag a change by about
a second (plus one refresh tick for the old Helper); a new address on an old
Helper may wait 30 seconds. Retained addresses rely on observing a takeover
or network change; neither mode is an authentication boundary.

Older Helpers omit MAC traffic metadata, so their statistics remain IP-based.
They may also omit source addresses if they predate the original Devices
feature. The Devices page shows an exact IP rule that currently decides for
a MAC's address as **Address rule**, with its policy and an explicit bind
action; choosing Follow on the MAC does not remove that address rule. If a
device's current addresses have different policies, the page shows Custom and
lists the address-specific choices.

## What the list measures

The list includes clients with traffic, saved names and device rules, plus
DHCP leases in router mode. It does not list every neighbor in the cache.
Local and loopback connections are excluded. IPv4-mapped IPv6 addresses are
normalized. A MAC entry shows its currently known addresses; an offline MAC
entry remains editable without claiming its previous address.

Traffic uses stable `mac:<address>` keys in the existing daily `stats.json`
**devices** dimension. Unknown identities and older usage keep their original
IP keys. Old IP-only totals stay readable as separate address history; they
are never retroactively attributed to today's owner of that address. Thus
new traffic follows one MAC across addresses, while legacy address history
can still appear beside it. An active connection's accounting identity does
not change midway through sampling.

Usage is retained for 90 days with the existing sampling, saving and pruning
schedule and survives app restarts. Old files remain readable. As with app
and line usage, overflowing the closed-history buffer between samples or
stopping abruptly can lose unsampled bytes; a crash can lose unsaved data.

Active counts, last seen and up to five recent connections use live
connections and the existing 1,000-closed-request ring. A device retained
only in usage has no known last-seen time and is marked outside that window.

## Gateway mode

Gateway mode makes this computer (macOS, Windows or a Linux desktop) the
gateway of other devices on the LAN. A device whose gateway and DNS are
this computer sends all its traffic, TCP and UDP, through Linker's
enhanced mode, with the same rules, per-device routes and statistics as
proxy clients. Nothing changes on the router: its DHCP keeps handing out
addresses, and only the devices you set up by hand use this computer.

**Only on a network you trust.** There is no password: once it is on,
any device on the same LAN that sets this computer as its gateway goes
through Linker, and through your lines. Turn it off on shared or public
networks.

Turn it on:

1. Turn on enhanced mode (Settings, or `linker tun on`).
2. `linker device gateway on` (`--dry-run` previews it), or the switch on
   the Devices page. `linker device gateway status` shows whether it works
   and the address devices set.
3. On the device, set the IP address manually (an unused address in the
   same subnet), the **router / gateway** and **DNS** to this computer's
   address shown by `status`, and the subnet mask it shows.

While it is on, Linker:

- turns IPv4 forwarding on (macOS `net.inet.ip.forwarding`, Linux
  `net.ipv4.ip_forward`, Windows forwarding on the LAN and Linker
  interfaces only), recording what it was before in
  `forwarding-backup.json`, and puts it back when gateway mode or enhanced
  mode turns off, the core stops or fails, or at the next start after a
  crash. A switch someone else turned off meanwhile is left as it is; a
  failed restore keeps the record so the next start tries again;
- listens for DNS on port 53 of this computer's LAN addresses only. When
  port 53 is taken (another DNS server, Internet Sharing), enhanced mode
  starts anyway, `status` says why DNS is not served, and devices can use
  another DNS server: their queries still pass through this computer;
- refuses traffic entering from non-private source addresses, so a
  computer with a public address never forwards for the internet; on a
  public network (this computer's address is not private) gateway mode
  does not start (`public_network`).

On macOS and Linux the Linker Helper turns forwarding on and off: it
accepts the request only together with a configuration that has a TUN
interface, and only changes the forwarding switch. On Windows the
elevated Linker app does it, per interface. On a Linux router use
[router mode](openwrt.md) (`linker gateway on`) instead; the two do not
mix.

Limits: IPv4 only (devices' IPv6 does not go through Linker; turn IPv6
off on the device or the router if it leaks). The computer must stay
awake and connected: when it sleeps, changes network or Linker stops,
the devices lose their internet until they get their router back. No
DHCP: devices keep their own settings until you change them back.

`status` reasons when it does not work: `needs_tun` (enhanced mode off),
`router_mode`, `offline`, `public_network`, `no_lan_address`,
`core_stopped`, `helper_outdated` (the Helper is too old to turn
forwarding on: `linker helper update`), `forwarding_failed`.

### Keeping the gateway awake

The gateway card has two independent settings, both **off by default**.
They are saved on this computer, outside imported profiles:

- **Keep this computer awake while it is the gateway** prevents idle system
  sleep only while the gateway status is active (core running, enhanced mode
  on, private LAN addresses and forwarding working). The display may sleep.
  macOS uses a process-bound `caffeinate -i -w` assertion, Windows a system
  power-request handle, Linux a logind `idle:sleep` inhibitor FD. Linux without
  logind reports unsupported; a denied inhibitor reports the error without
  stopping the gateway. This does not override an explicit user sleep request,
  the power button or a Mac's closed lid. OS policy, critical battery and
  thermal protection can still force sleep.
- **Keep this Mac awake with the lid closed while it is the gateway** is
  macOS-only and separate from idle sleep. It uses the system-wide
  `pmset disablesleep` switch, through a current Linker Helper. **It can make
  the Mac hotter and use more battery. Never put a running Mac in a bag.**
  The warning is shown next to the switch; enabling idle sleep prevention
  never enables closed-lid operation automatically.

The settings are preferences, not promises that an inhibitor was acquired:
`linker device gateway status` and the card show `enabled`, `held` and the
reason when not held. An older Helper reports `helper_outdated` for the
closed-lid feature; ordinary gateway and idle-sleep control keep working.

```sh
linker device gateway power --keep-awake true --dry-run
linker device gateway power --keep-awake true
linker device gateway power --keep-lid-awake true --dry-run # macOS warning
linker device gateway power --keep-lid-awake true
linker device gateway status
linker device gateway power --keep-lid-awake false --keep-awake false
```

Turning off the gateway or enhanced mode, stopping the core, or quitting
Linker releases the holds. The background watcher also releases a hold when
it notices a lost core or an inactive gateway (within five seconds, apart
from a bounded health check). Even the update handoff
that leaves the core running releases the quitting app's power holds.
Idle inhibitors are process/FD-owned, so a crash releases them as well.

Closed-lid control is an owner-only, connection-bound boolean Helper request.
The Helper checks that its TUN gateway is active; callers cannot supply a
command or a pmset setting. It records the original switch in private
`sleep-backup.json` **before** changing it, then restores it on disconnect,
turn-off, core/Helper stop, uninstall, or the next Helper start after a crash.
If another setting already disabled sleep, Linker leaves it alone and says
`already_disabled`; it does not claim to own that setting. An external change
back to normal sleep is preserved. A failed restore keeps the recovery record
and reports an error so it can be retried. As with any shared boolean system
setting, another program rewriting the same value while Linker owns it cannot
be distinguished from Linker's value. Do not operate competing sleep tools.

### Preview checks on a Mac

Use **Linker Preview and its Preview Helper only**; leave official Linker alone.

1. Record `pmset -g assertions` and `pmset -g | grep SleepDisabled`
   (an absent SleepDisabled key means the system default, 0).
2. With an active Preview gateway, enable only idle-sleep prevention.
   Check for a `caffeinate` **PreventUserIdleSystemSleep** assertion, then
   turn it off and check it disappears. Repeat by force-quitting Preview.
3. Reopen Preview and enable closed-lid control. If SleepDisabled was 0,
   check it becomes 1; disable it or force-quit Preview and check the
   original value returns. If it was already 1, Linker must say it left
   another setting alone. A killed Preview Helper must recover on its next start.
4. On a hard, ventilated surface, keep a phone browsing through Preview's
   gateway, close the Mac lid by hand and check connectivity. Reopen it,
   turn both switches off and confirm the original values. **Never put
   a running Mac in a bag.**

Power-control work runs outside the daemon mutex. Failed acquisition or
release backs off from 5 seconds to 5 minutes, reset by a preference,
gateway or Helper change. An outdated Helper is not asked to acquire again
until its identity changes. A hung sleep-control endpoint does not hold up
status requests or core stop. Sleep-recovery errors do not fail core start
or turn a successful core stop into an error; they remain visible in the
sleep hold's status.

An unreadable recovery record is set aside as `.bad-<time>`, logged and
reported as `recovery_unknown`, without guessing/changing the system setting.
It cannot permanently block the lid switch or uninstall. Check `pmset -g`:
if SleepDisabled is 1, confirm whether another program owns it before deciding
to restore normal sleep (`sudo pmset -a disablesleep 0`). A valid record whose
restore fails is retained for retry.

### Checking on a real device

macOS (Linker Preview) and Windows, with a phone on the same Wi-Fi:

1. Enhanced mode on, `linker device gateway on`; `status` shows active,
   the address and DNS served.
2. `sysctl net.inet.ip.forwarding` is 1 (macOS); `Get-NetIPInterface
   -AddressFamily IPv4 | ? Forwarding -eq Enabled` lists only the LAN and
   Linker interfaces (Windows).
3. Phone: manual IP, gateway and DNS = this computer. A site the rules
   proxy opens, `linker device list` shows the phone and its requests, and
   a per-device route (`linker device route`) takes effect.
4. A UDP app or game on the phone works (QUIC, voice).
5. `linker device gateway off`: forwarding is back to what it was, port 53
   is free (`lsof -i :53` / `netstat -ano | findstr :53`), the phone loses
   its internet until its settings are put back.
6. Gateway on, quit Linker by force (kill the process): at the next start
   forwarding is back to what it was.
7. Gateway on with port 53 taken: enhanced mode still starts and `status`
   gives the DNS error.


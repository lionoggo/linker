# LAN proxy devices

The **Devices** page lets another device use this Mac's HTTP or SOCKS5
proxy and shows the clients that have used it. This first stage shares a
proxy port; it does not make the Mac a router or take over every app's
traffic. Enhanced mode is not required.

## Connect a device

1. Connect the Mac and the other device to the same trusted network.
2. Open **Devices** and turn on **Allow LAN access**. Start Linker on the
   Overview page if the proxy is stopped.
3. Choose this Mac's IP address on that network. Enter that address and the
   displayed port in the other device's manual HTTP proxy settings, or
   SOCKS5 settings if supported. HTTP and SOCKS5 share the same port.
4. Keep the device's gateway and DNS settings unchanged.

The QR code contains only `IP:port` (IPv6 addresses are bracketed). It
helps copy the connection details; it is not an automatic configuration
profile and contains no credentials. Setup details are hidden until
`allow_lan` is enabled. Addresses are interface candidates, not a test of
reachability. If a device cannot connect, check the Mac firewall and
router client isolation. The Mac must remain awake and connected.

Only traffic sent to this proxy uses Linker. Games, consoles, and apps
that ignore manual proxies may need a future gateway mode, especially
for UDP. Do not change the device's router to the Mac for this stage.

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
configured port. The shared listener currently requires no password;
only enable sharing on networks you trust. It does not expose Linker's
control API or its local authenticated browser proxy. Disabling sharing
restores the profile's `listen` host. If that host is already a wildcard
or LAN address, adjust it to loopback in Settings to restrict access.

A device choice writes an ordinary `SRC-IP-CIDR` rule, `/32` for IPv4 or
`/128` for IPv6, at the top of the rule list. This device choice takes
precedence over existing site, app, category and subnet rules, including
ad-blocking rules. Global and Direct modes set these rules aside. Choices affect
new connections; they do not forcibly close existing connections.
**Follow rules** removes only that device's exact source-address rules;
it leaves broader subnet and compound rules intact. Rules can also be
edited on the Rules page or in the profile; the Rules page shows device rules
in their own section at the top, and other rules cannot be placed above them.

```sh
linker device setup
linker device list
linker device route --ip 192.168.1.50 --via direct --dry-run
linker device route --ip 192.168.1.50 --via direct
linker device route --ip 192.168.1.50 --via follow
```

Routes also accept `proxy` (the Overview page's proxy group), `auto`, `reject`,
a country code, or `node:<name>`, as on the Sites page.

## What the list measures

Clients are identified by their normalized source IP. IPv4-mapped IPv6
addresses are combined with their IPv4 address. Local, loopback, unknown,
and local enhanced-mode connections are excluded. This is a list of
proxy users and configured exact device rules, not a scan of the LAN.
If the core already supplies a device hostname, it is shown; otherwise
the IP is the name. Linker does not issue discovery scans or reverse DNS
queries to obtain names. When enhanced mode runs the core in the Helper,
source metadata requires a Helper built with this feature; an older Helper
may omit source addresses, in which case those clients cannot be listed.

Traffic is an additional **devices** dimension in the existing daily
`stats.json` usage, retained for 90 days with the same sampling, saving
and pruning schedule. Existing files without that dimension remain
readable. Data starts accumulating with this feature; older traffic has
no source attribution. Totals survive app restarts. As with app and line
usage, connections that overflow the core's closed-history buffer between
samples, or bytes after the last sample during an abrupt stop, may be
missed. Unsaved statistics can be lost after a crash.

Active counts, last seen, and up to five recent connections come from
live connections and the existing 1,000-closed-request ring. An inactive
device retained only by usage has no known last-seen time; it is marked
outside the recent request window. Device rules remain editable when
idle. DHCP address changes can split one physical device into multiple
entries, and a reused address can combine different physical devices.

## Future gateway stage

A real gateway needs a separate reviewed design for the privileged
Helper: forwarding into TUN, LAN DNS and fake-IP replies, return paths,
IPv4/IPv6 behavior, and any forwarding or pf changes. Before a Preview
experiment it must record the original state, scope changes to its own
interfaces/rules, and restore only settings it still owns after stop,
failure or crash. Recovery failures must preserve the recovery record.
This stage changes no forwarding, pf, DNS, DHCP or system proxy settings.

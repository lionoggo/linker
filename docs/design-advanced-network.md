# Design: advanced network settings (LNK-83)

Status: approved (with the additions under "Review decisions"); built in three PRs.
The collapsed section this page describes is gone since 2026-12-30: its
settings are in the Connection, DNS and Ports tabs of Settings
([design/ui-standard.md](design/ui-standard.md) §4.6).

Linker's everyday settings stay as they are. A collapsed **Advanced network**
section in Settings adds what Clash Verge Rev users look for:

- separate SOCKS and HTTP ports
- an IPv6 switch
- the enhanced-mode (TUN) stack, MTU and strict route
- a Fake IP filter list

**Compatibility.** Every new field is optional. When a field is absent the
compiled config is byte-for-byte what it is today, and a test pins this. A
profile written by an older Linker therefore behaves the same after an
upgrade. Every new field is a top-level profile key, so an older Linker
reading a newer profile ignores them and keeps them when it saves
(`Profile.Extra`). This is why the Fake IP filter sits beside `fake_ip`
rather than under `dns:`, whose unknown keys an older Linker would drop.
Going back to an older Linker (a downgrade) keeps these settings in the
profile but does not use them: the extra ports are closed, IPv6 is on, the
TUN uses its built-in settings, and the Fake IP filter is ignored. The
CHANGELOG says so.

## Fields

| Setting | Profile field | Default (absent) | Compiled to (sing-box) |
| --- | --- | --- | --- |
| SOCKS port | `socks_listen: 127.0.0.1:7892` | off | an extra inbound `{type: socks, tag: socks-in, listen, listen_port}` |
| HTTP port | `http_listen: 127.0.0.1:7893` | off | an extra inbound `{type: http, tag: http-in, listen, listen_port}` |
| IPv6 | `ipv6: false` | on, as today | `dns.strategy: ipv4_only` (today `prefer_ipv4`); the fake IP server gets no `inet6_range`; public IPv6 refused, private and ULA IPv6 by the rules; in enhanced mode still captured by the TUN (see below) |
| IPv6 ULA | `ipv6_allow_ula: true` | false | with `ipv6: false`: `dns.strategy: prefer_ipv4` and the core filters public AAAA answers from every DNS transport; public IPv6 entries in `dns.hosts` are ignored with a warning; the public IPv6 reject rule stays; Fake IPv6 is off so AAAA answers stay real; no effect while IPv6 is on |
| TUN stack | `tun_stack: system \| gvisor \| mixed` | `mixed`, as today | `inbounds[tun].stack` |
| TUN MTU | `tun_mtu: 1500` (1280–9000) | not set (sing-box's 9000), as today | `inbounds[tun].mtu` |
| Strict route | `tun_strict_route: false` | on, as today | `inbounds[tun].strict_route` |
| Fake IP filter | `fake_ip_filter: ["+.example.com", "time.apple.com", "geosite:apple", "rule-set:lan-names"]` | empty | DNS rules that send those names to the direct resolver (real answers), placed with today's built-in local-name rule, ahead of the fake IP rule |

Notes per item:

- **SOCKS/HTTP ports.**
  - `listen` (mixed, HTTP and SOCKS on one port) stays the main port. The
    system proxy keeps pointing at it, so a new port never changes what
    the system proxy uses.
  - **Allow LAN** applies to the new ports as well (they listen on `::`).
  - Routing is unchanged: sniffing and the rules apply to every inbound, as
    they do to the browser port.
  - Each address takes an IP host and a port; an empty host (`:7892`) is
    `127.0.0.1`, and `localhost` is refused. The SOCKS and HTTP ports must
    not share a port number with any other Linker port, whatever the hosts
    (`listen` and `browser_listen` may still differ by host alone).
  - With **Allow LAN** off they must be on loopback: `0.0.0.0` or a LAN
    address would open them to the network without a password while the
    switch says the network is shut out.
- **IPv6 off** is an explicit `false`. Absent or `true` keeps today's
  behaviour: on when the system has IPv6, and the TUN is IPv4-only on a
  Linux system without IPv6 (`hasIPv6`).
- **IPv6 ULA** is an opt-in `ipv6_allow_ula: true` that only applies with
  `ipv6: false`: it keeps non-public IPv6 (ULA `fc00::/7`, link-local,
  loopback) in DNS and rules while public IPv6 stays filtered in DNS and
  refused by the route rule. Fake IPv6 is off in this mode (AAAA answers stay
  real), public IPv6 in `dns.hosts` is ignored with a warning, and enhanced
  mode refuses an older Linker Helper that cannot filter public IPv6. It has
  no effect while IPv6 is on, nor in enhanced mode or for a gateway on a
  system without IPv6 (Linker warns and runs with IPv6 off).
- **TUN stack.** `gvisor` needs the `with_gvisor` build tag. Linker, the
  Helper and every release are built with it. `system` is what routers
  (gateway) already use.
- **MTU** is validated to the range 1280–9000; anything outside is refused.
- **Strict route.** Turning it off is a debugging aid; it can let DNS leak
  past the TUN. The UI and CLI say so.
- **Fake IP filter.** Entries use Clash's syntax, so imports map one to one:
  - `+.example.com`: the domain and its subdomains (`domain_suffix: example.com`)
  - `.example.com`: its subdomains only, not the domain (`domain_suffix: .example.com`)
  - `*.example.com`: one label below it (`domain_regex`)
  - `example.com`: the name only
  - `geosite:x`
  - `rule-set:name`, a list the profile already has. Only its domain
    entries apply: a DNS query has no IP address yet, so IP-CIDR entries
    never match here. The compile warns about it.

  Up to 500 entries; anything else is refused naming the entry. The
  built-in local names (`lan`, `local`, `localdomain`, `home.arpa`,
  `ts.net`) stay on regardless. **Clash import**: `dns.fake-ip-filter`
  becomes `fake_ip_filter`, and a pattern Linker can't express is
  skipped with a warning.

## When each applies

| Setting | Restart | Helper | Phones |
| --- | --- | --- | --- |
| SOCKS/HTTP ports | reload of the core (as for `listen`) | no | not shown, not compiled (a phone has no local ports) |
| IPv6 | reload | in enhanced mode, through the Helper as today (the Helper runs the core) | not compiled: the phone apps have no IPv6 switch |
| IPv6 ULA | reload | in enhanced mode, through the Helper as today | not compiled: the phone apps have no IPv6 switch |
| TUN stack / MTU / strict route | reload; applies only with enhanced mode on (the controls say so) | yes: enhanced mode is the Helper's; no new Helper rights or protocol | not shown, not compiled (the system VPN sets these) |
| Fake IP filter | reload | in enhanced mode, as today | compiled when Fake IP is on (the phones use it); not shown |

"Reload" means the existing path a profile change takes (`applyConfig`):
validate, compile, check with the embedded sing-box, then hot reload or
restart the core. Nothing here needs a new mechanism. The gateway (router)
TUN keeps its own fixed settings.

## Ports in use, and the system proxy

- **Busy port.** `portIssue` learns the new settings. A start failing on a
  busy `socks_listen` or `http_listen` gives `start_issue`:
  - `reason: port_in_use`
  - `setting: socks_listen | http_listen`
  - `free_listen`: a nearby free port

  The app offers it as for `listen`. `freeNear` skips every Linker port.
- **Main port changed.** The system proxy follows a changed `listen` as it
  does today: it is set again when it is on. A test covers this.
- **New ports.** They never touch the system proxy.

## API, CLI, MCP

`GET /v1/settings` gains these fields:

- `socks_listen`, `http_listen`
- `ipv6`, `ipv6_allow_ula`
- `tun_stack`, `tun_mtu`, `tun_strict_route`
- `fake_ip_filter`

`PATCH /v1/settings` takes the same fields, with `dry_run`.

**Old clients:** a `PUT /v1/settings` that leaves these fields out keeps
them, as it does for `dns_hosts` and `dns_policy`. An old app saving
settings therefore never resets them. An empty string, `0` or `[]` clears
one.

CLI: `linker settings set` gains these flags; all take `--dry-run`, and
unset flags keep their value:

- `--socks-listen`, `--http-listen`
- `--ipv6 on|off`, `--ipv6-allow-ula on|off`
- `--tun-stack`, `--tun-mtu`, `--tun-strict-route on|off`
- `--fake-ip-filter` (repeatable; `--fake-ip-filter ''` clears)

The new fields are declared in `commands.go`, so they show up in
`linker schema`. MCP's settings tools take the same keys. Documentation:
`docs/api.md`, `docs/profile.md`, SKILL.md.

## Tests

- **Compiler:**
  - An absent field compiles exactly as today (golden comparison of the
    default and rich profiles).
  - Each field compiles to its sing-box key.
  - Validation errors are refused.
  - The fake IP filter rules come in the right order (extend
    `TestDNSRuleOrder`).
- **`TestCheckDefaultAndRichProfiles`:**
  - The rich profile gains `socks_listen`, `http_listen`, `ipv6: false`,
    `tun_stack: gvisor`, `tun_mtu`, `tun_strict_route: false` and a fake IP
    filter with each pattern kind.
  - These run through the embedded sing-box.
- **Daemon:**
  - A busy port gives `start_issue` with the right setting and a free port.
  - A changed `listen` updates the system proxy; a fake system proxy is
    used, never the real one.
  - PUT without the new fields keeps them.
  - Dry run changes nothing.
- **Integration (CLI, API, MCP):** temporary homes and test ports only.
  Nothing touches Linker.app, port 10808 or the real system proxy.
- **ui-smoke:**
  - The advanced section opens, saves a SOCKS port and shows a busy port's
    error.
  - Screenshots in light and dark at 1100 and 860.

## PRs

1. **Ports**:
   - `socks_listen`, `http_listen` and the start issue for them
   - API, CLI and MCP, docs
   - the Settings **Advanced network** section with the two ports
2. **IPv6 and TUN**:
   - `ipv6`, `ipv6_allow_ula`, `tun_stack`, `tun_mtu`, `tun_strict_route`
   - their API, CLI and MCP fields, and their controls in the section
3. **Fake IP filter**:
   - `fake_ip_filter`, Clash import
   - API, CLI and MCP, and an editor in the section (one entry per line)

## Review decisions

1. **LAN exposure.** With **Allow devices on your network** on, the extra
   SOCKS and HTTP ports are open to the network exactly like the main port,
   and without a password. The LAN web UI password protects the web UI only,
   never a proxy port. The Settings page says so, both on the ports and on
   the LAN switch when an extra port is set, and so do `docs/api.md` and
   the CHANGELOG. There is no other new exposure.
2. **Golden configs.** `internal/compile/testdata/golden` pins the
   compiled config, recorded before any of this was built, for:
   - the desktop, with and without LAN access
   - enhanced mode, with and without IPv6
   - the router gateway
   - iOS and Android

   With no new field set, every byte must stay the same
   (`TestGoldenDefaults`).
3. **IPv6 off in enhanced mode.** The TUN keeps its IPv6 address and
   route. Without it, IPv6 traffic would leave through the real interface,
   around the proxy. A route rule refuses connections to public IPv6
   addresses: `and{ip_version: 6, ip_is_private: false}`, action `reject`,
   never for the gateway's `exclude_mac` devices. It comes first, before
   sniffing, for every port but 53 (left to DNS hijacking), and again
   after DNS hijacking and the `exclude_mac` devices, before any other
   rule. So public IPv6 is dropped, never sent direct, while private and
   ULA IPv6 (the LAN, a tailnet) go by the rules.
   First matters (#359): the TUN checks a new connection against the
   rules before its stack answers the handshake (sing-box's pre-match),
   but a sniff rule ends that check for TCP. A refusal behind it let the
   stack accept the connection and reset it on the first data, which apps
   do not treat as a reason to fall back to IPv4. Refused first, the SYN
   gets a reset (UDP an ICMP unreachable) and the app falls back at once.
   The alternatives were worse: leaving IPv6 out of the TUN
   (`inet6_address`, or `route_exclude_address` for public IPv6) sends
   public IPv6 around the proxy, the leak the refusal exists to prevent.
   The router gateway's TCP goes through nftables auto-redirect, whose
   pre-match needs nfqueue in the kernel; without it, sing-box logs
   "pre-match disabled" and refuses after the handshake as before. The
   core records each refusal as a refused request (`conn.ipv6_off`),
   since sing-box tracks only connections that reach an outbound. With strict route on, the system also cannot route IPv6 around
   the interface. Tailscale's own connections to public IPv6 are refused
   too, and it falls back to IPv4; the tailnet ranges are not affected.
   The phone apps have no IPv6 switch, so on iOS and Android `ipv6: false`
   (from a restored backup, say) is not compiled. Tests pin all of this.
4. **Refused values.** These are refused with `invalid` and a `reason_code`
   that the UI shows as readable text:
   - `tun_mtu` out of range
   - `tun_stack` not one of system, gvisor or mixed
   - more than 500 `fake_ip_filter` entries, or one that doesn't parse

   Ports that clash or are malformed are `bad_request` with
   `settings.listen_conflict` or `settings.listen_invalid`.
5. **Fake IP filter `rule-set:`** naming a list the profile doesn't have
   is refused, naming it. It is never silently ignored.
6. **Downgrade.** An older Linker keeps these settings in the profile and
   doesn't use them. The CHANGELOG says so for each PR.

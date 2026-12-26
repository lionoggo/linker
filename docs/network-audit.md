# Tunnel and route audit (macOS)

Open **Tunnel audit** in the sidebar (under Tools), or **Settings → Tunnel audit**.
The page runs a read-only check when opened; use **Check again** to refresh it. It does not stop another VPN, change routes,
change DNS, resolve names, ping devices, or certify that every app is conflict-free.
The page shows local addresses; use **Copy redacted report** before sharing it.

## Agent interfaces

```sh
linker net audit
linker net audit --target 100.100.100.100 --target 1.1.1.1
linker net audit --redact=false
```

The default JSON output removes IP addresses, local domains, network service names,
listener details, and raw finding evidence. `--redact=false` includes private local
network configuration. Targets must be IP literals (at most 16); they are passed
to the OS route lookup without sending packets.

API: authenticated `GET /v1/net/audit?redact=true&target=1.1.1.1`.
MCP: `audit_network {"targets": ["1.1.1.1"], "redact": true}` (read-only).
Non-macOS builds return `supported: false` with the platform limitation.

The report includes:

- Virtual interfaces and address-pattern attribution (`inferred` or `unknown`).
- IPv4/IPv6 routes, including default-like and scoped routes.
- Global, supplemental/domain and interface-scoped DNS resolvers, plus each
  network service's configured DNS (including automatic/DHCP).
- Visible users of TCP/UDP port 53. A missing result can mean permissions or no
  listener, not necessarily a broken resolver.
- System route queries for sample IPs, known networking software processes,
  potential issues, collection errors, and the updated Helper's session journal.

Multiple `utun` interfaces are informational. Prefix overlaps and multiple
large/default routes are potential issues, not conclusive conflicts. An address
pattern is not proof that an interface belongs to a particular process. A system
route lookup is not an end-to-end test: interface-bound sockets, Network Extension
policy, firewalls, app proxies, and app DNS may produce a different path.

## Optional Tailscale bypass

**Settings → Preserve Tailscale networking** is off by default. Agents can preview
and apply it without turning on enhanced mode:

```sh
linker settings set --tailscale-bypass true --dry-run
linker settings set --tailscale-bypass true
```

API: `tun_preserve_tailscale` in the existing GET/PUT `/v1/settings` contract.
Profile YAML: `tun_preserve_tailscale: true`.

When both this option and enhanced mode are enabled, Linker excludes
`100.64.0.0/10` and `fd7a:115c:a1e0::/48` from its automatic TUN routes. It also
routes TUN connections from `tailscaled`, `Tailscale`,
`io.tailscale.ipn.macsys.network-extension`, and `IPNExtension` directly before
ordinary app/domain rules. This also applies in Global mode. Process names are
matching rules, not authenticated identities. These ranges may serve other uses
(e.g. carrier-grade NAT), so the bypass is explicit, not silently enabled on
machines where a process or address merely resembles Tailscale.

This does not change Tailscale settings or guarantee that its connections remain
peer-to-peer. Ordinary tailnet, MagicDNS and subnet routes need integration tests
on the actual OS and client versions. Two simultaneous full-internet VPNs,
including a Tailscale exit node plus Linker enhanced mode, are not supported by
this first version. The audit does not have privileged access to Tailscale's
private configuration and cannot conclusively detect its exit-node selection;
check that setting explicitly. It reports routing clues and running processes.

On macOS, the same preserve setting also protects explicit UDP/TCP DNS servers
at `100.100.100.100` (Quad100), including when enhanced mode is off. Each exchange
uses a fresh socket bound to a tunnel interface validated against the current
route, tailnet addresses and available scoped resolver information. TCP retry
after a truncated UDP answer repeats discovery. A missing or conflicting path
fails instead of using a physical interface or public resolver. This is
conservative network-topology validation, not authenticated interface ownership.
Route lookups use read-only kernel routing messages, not subprocesses. Scoped
resolver observations are shared for at most 500 ms; an interface/address change
or a discovery/binding failure discards them. Route, flags and interface addresses
are checked at each socket creation, including after reconnection.

No new setting is needed. Existing DNS policies still choose which domains use
Quad100; loopback or `system` policies are not silently rewritten. Queries
selecting the protected Quad100 server bypass the core's answer cache, including
when a primary resolver is selected directly. Other DNS servers retain caching.
Application and OS caches are outside this transport's control.

This transport belongs to Linker's embedded core. Update the Helper along with
the application; an older Helper cannot run it and must not be substituted with
an ordinary unbound DNS transport. The initial implementation supports macOS;
Windows and Linux keep their existing Quad100 transport and routing, and mobile
configuration is unchanged. An external Tailscale client must remain connected
to use the macOS transport.

On macOS, the same underlying interface-selection issue can affect DIRECT TCP/UDP
connections to tailnet devices. With the preserve option, rules already
choosing DIRECT get a narrower tailnet-address route through a verified bound
outbound. Preceding REJECT/proxy rules keep their priority. Normal public and
corporate DIRECT connections and ICMP keep their existing behavior. Global mode
retains its existing private-address bypass. The bound outbound checks that the
device's route uses the same verified interface as Quad100; it does not use an
arbitrary VPN/physical route. UDP sockets restrict writes to the validated
destination address and discard replies from other source addresses, while
allowing replies from different ports on the same peer. Static DIRECT domain
rules resolve using the existing DNS policy before narrowing; earlier proxy
and reject rules retain priority. Domain aliases are rewritten first and are
not captured by a route based on the original name's address. Global mode
narrows only its existing private-address DIRECT rule: IPv4 CGNAT addresses
do not gain a new Global bypass. Windows, Linux and mobile retain their existing
DIRECT routes. Groups dynamically selecting DIRECT remain unchanged.
For a resolved static DIRECT rule with mixed tailnet and ordinary addresses,
each tailnet candidate uses verified binding; ordinary candidates retain the
existing DIRECT dialer and fallback order. A failed tailnet candidate never
retries that same address through the ordinary dialer. Address-dependent
static DIRECT rules choose an outbound before resolving any still-unresolved
TCP/UDP name. A `no-resolve` IP condition does not request DNS for matching;
when the selected connection needs an address, its DNS policy still applies.
The answer is used to dial and cannot change the selected rule.

This setting protects tailnet traffic, not the external client's coordination
or DERP relay connections. If enhanced-mode Fake IP interferes with those
connections, use `dns.policy` to return real answers for the affected names
via a resolver that works without the tailnet. The setting does not discover
or exempt public or custom DERP names automatically.

## Built-in tailnet

When the profile has a `tailscale` block (the [built-in tailnet](profile.md#tailnet)),
the audit adds findings about it. They carry no address, device name or login
page, so they stay in a redacted report:

| ID | Severity | What it says |
| --- | --- | --- |
| `tailnet_state` | info; warning while it waits for a login, or when the core cannot read it | The tailnet's state as Linker sees it: running, waiting for a login, or why it could not be read. |
| `tailnet_external_client` | warning in enhanced mode, info in normal mode | A Tailscale app is connected on this computer as well. The built-in tailnet and an external client cannot both be used in enhanced mode (disconnect the app in its menu; quitting it leaves the VPN connected); with a built-in tailnet this replaces the general `tailscale_coexistence` note. |
| `tailnet_exit_node` | warning | The chosen exit node is not in use (an unknown or offline peer). |
| `taildrop_pending` | warning | Received files wait in the Linker Helper (enhanced mode), or the Taildrop folder has no room for them. |
| `tailnet_inbound_protection` | info; warning when it is missing | Tailnet peers are kept out of this computer's own services: how many local ports they may reach, and whether this computer advertises routes or an exit node. |

The audit never logs in, switches an exit node or moves files.

## DIRECT through a VPN's routes

A VPN or other tunnel (Tunnelblick or another OpenVPN client, WireGuard,
a corporate client) adds routes for its networks, such as `10.16.0.0/16`
through a `utun` interface. DIRECT connections, and DNS servers dialled
directly (`dns.direct`, `dns.policy`), follow those routes (#445):

- **System-proxy mode** (enhanced mode and gateway mode off) binds no
  interface: the system's routes decide, as for any other app. Nothing can
  loop, because no traffic is captured.
- **Enhanced mode and gateway mode** bind connections to the real
  interface, so nothing loops back into Linker's TUN interface. For each
  destination the core asks the routing table which interface the system
  uses (macOS: the routing socket, `RTM_GET`; Windows:
  `GetBestInterfaceEx`; Linux: the main table's longest route, which leaves
  enhanced mode's own policy rules out). When that is another interface
  than the default one, the connection is bound to it. When it is Linker's
  own TUN interface (by name, or on Windows by its address), or unknown, the
  connection is bound to the default interface as before. Answers are kept
  for two seconds.

This applies to the DIRECT outbound, to `udp`, `tcp`, `tls` and `https`
DNS servers without a detour, and to the per-domain resolvers enhanced
mode's `system` resolver asks on macOS (see the DNS section of
[profile.md](profile.md#dns)): those it reads with `scutil --dns`, at most
every ten seconds, and it never asks one at Linker's own TUN addresses. Lines (proxy servers) on a VPN are unchanged:
in enhanced mode they stay bound to the default interface, except tailnet
lines (below). The phone apps are unchanged (their VPN is the only one).
In enhanced mode, connections an app makes to an address the VPN routes
reach the VPN's interface without entering Linker's TUN interface when the
VPN's route is the more specific one.

## Lines on the tailnet

A line whose server is a Tailscale address (`100.64.0.0/10` or
`fd7a:115c:a1e0::/48`, given as an IP address) connects through Tailscale, with
or without the bypass setting and in both system proxy and enhanced mode. In
enhanced mode the core binds its own connections to the physical interface,
where such a server cannot be reached, so these lines leave that binding out:

- On macOS the line dials through the same verified, interface-bound outbound
  as tailnet DIRECT connections (see above); if Tailscale's interface cannot be
  verified, the line fails rather than using the physical interface.
- On Windows and Linux the line binds no interface, and the system's routes
  (Tailscale's among them) decide. This needs a Linker Helper that accepts it
  (feature `unbound_dial`); with an older Helper the line stays bound, with a
  warning, until the Helper is updated.
- In enhanced mode the server's address is left out of the TUN routes, so the
  line's connection never comes back into Linker, even while Tailscale is down.

With the [built-in tailnet](profile.md#tailnet) on, these lines use it instead:
they dial through Linker's own tailnet node, need no Tailscale app, and their
servers are not left out of the TUN routes. While the tailnet is not connected
they fail; they never fall back to the physical interface.

Other lines are unchanged. A line dialled through another line (`via`) is
reached by that line and is left alone. A server given by name (MagicDNS,
`*.ts.net`) is not known to be on the tailnet before it is resolved and stays
bound to the physical interface: use its Tailscale IP address instead. The phone
apps are unchanged (their VPN is the only one).

## Recorded changes and DNS recovery

The updated Helper stores private, atomic records in its own data directory:

- `dns-backup.json`: pending original/installed per-service DNS values. It is
  written **before** any DNS change and kept when recovery fails.
- `dns-report.json`: the most recent per-service result, including restored,
  failed, pending, and external changes deliberately preserved.
- `network-session.json`: observations before start, while active, and after
  stop/restart recovery. Snapshots include concurrent changes by other software;
  they are observations, not a claim of ownership of every difference.

These files are mode `0600`. The owner-checked Helper socket exposes only these
fixed records; the audit cannot request arbitrary privileged file reads.

Before turning enhanced mode on in the app, a read-only preflight checks for
potential issues. Warnings or detected Tailscale show a confirmation dialog;
otherwise the requested operation proceeds. A failed preflight is advisory and
shown as such, not certified safe. Turning it off skips this preflight.

Recovery only considers services present in the original record. It reads the
current value first. If that value still equals what Linker installed, it restores
the original static DNS or automatic/DHCP policy and reads back to verify. An
already restored value is accepted. A different value is preserved as an external
change and is not reclaimed by retries. Read/write/verification failures are
reported, and the pending record remains for a later stop or Helper restart.
Value comparison is best effort; macOS does not offer an atomic DNS compare-and-set
against other applications changing the same service concurrently.

DNS errors propagate through the Helper, appear as a stop/start error and in the
change record, and are summarized in events. A failed stop may have stopped the
core while DNS recovery remains pending: inspect the audit and retry stop rather
than assuming no action happened. Corrupt recovery records are preserved and
reported instead of being treated as DHCP defaults. Old map-format backups migrate
using the previous Helper's installed value of `127.0.0.1`; other values are
preserved rather than guessed.

After stopping, remaining newly observed interfaces matching Linker's configured
addresses are reported as **candidates to inspect**. Linker does not delete unknown
interfaces or restore an entire old routing table. Normal route cleanup belongs
to the core that created the interface. Changing Wi-Fi or another VPN while Linker
runs must not cause an old default gateway to be blindly restored.

App and Helper must both be updated for new change records and DNS recovery.
Updating the privileged Helper uses the existing administrator authorization flow.

## Verification boundary

Automated coverage uses isolated homes, fake DNS operations, route/DNS fixtures,
compiler/core validation, and CLI/API/MCP integration. No test rewrites the user's
real DNS or route table. Live read-only inspection and production WebKit rendering
can be checked without changing the network.

The IPv6 policy has its own offline coverage: with `ipv6: false` and
`ipv6_allow_ula: true`, a local DNS upstream returns mixed public/ULA answers and
the core keeps only non-public IPv6, turns an all-public answer into NODATA with
a cacheable negative SOA, keeps the public IPv6 reject rule and leaves
`ipv6: true` untouched; the compiled config keeps the TUN's IPv6 address and
route exclusions, drops public IPv6 from `dns.hosts`, turns Fake IPv6 off, and
an older Linker Helper without the filter capability is refused in enhanced
mode. Diagnostics report `ipv6_allow_ula` alongside `ipv6`.

Before claiming Tailscale coexistence, run a separate two-device matrix: ordinary
tailnet, MagicDNS, accepted subnet routes and exit-node refusal/explicit warning;
both startup orders; Linker off/system-proxy/enhanced modes; IPv4/IPv6; sleep/wake;
Wi-Fi changes; Helper crash; recovery failures; and preservation of external DNS
changes. Check tailnet IP/name access and direct-vs-relayed peer connectivity, not
just a successful route-table lookup. Such a matrix is not implied by passing
configuration checks.

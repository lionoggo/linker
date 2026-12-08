# Named DNS resolvers: verification and bridge migration

Linker can replace a bridge that sends specific domains' DNS queries
through a dedicated proxy group **for lookups handled by Linker**. Use
[`dns.servers` and `dns.policy`](../profile.md#named-resolvers-with-an-outbound),
not a separately maintained sing-box configuration. This does not replace
a general-purpose DNS listener for programs that still address the bridge
directly, or a local port that also carries non-DNS traffic.

## Engine behavior

Linker embeds sing-box 1.14.6. The relevant upstream references are
[DNS servers](https://sing-box.sagernet.org/configuration/dns/server/),
[HTTPS](https://sing-box.sagernet.org/configuration/dns/server/https/),
[Dial Fields](https://sing-box.sagernet.org/configuration/shared/dial/),
[DNS rule actions](https://sing-box.sagernet.org/configuration/dns/rule_action/),
[routing options](https://sing-box.sagernet.org/configuration/route/),
[the connection `resolve` action](https://sing-box.sagernet.org/configuration/route/rule_action/#resolve),
[selectors](https://sing-box.sagernet.org/configuration/outbound/selector/),
and [Tailscale DNS](https://sing-box.sagernet.org/configuration/dns/server/tailscale/).
For version-specific behavior see `common/dialer/detour.go`, `dns/router.go`
and `route/route.go` in the pinned module.

- A native UDP, TCP, TLS, HTTPS, QUIC or HTTP/3 DNS server supports an
  outbound `detour`. This is an outbound tag, not a routing policy lookup
  on the upstream address. A selector or URL-test group is an outbound;
  Linker's fallback is also an outbound. The selected member must be able
  to dial the required network. The special Linker `REJECT` outbound
  refuses the dial. A group able to pick `DIRECT` could send packets
  directly; Linker rejects such a proxy detour, including indirect
  `DIRECT` paths. Explicit `via: DIRECT` compiles without `detour` (sing-box
  does not accept a detour to an empty direct outbound).
- `domain_resolver` is for resolving a dialer's upstream **hostname**.
  `route.default_domain_resolver` is the default for that class of
  lookups, not an alternative after a DNS rule fails. Named DNS servers
  use IP literals so they do not need that lookup. A proxy node itself
  can still need bootstrap DNS for its own server name; use an IP-based
  test node when proving that a service query never uses another DNS.
- An upstream `type: tailscale` server is tied to a Tailscale endpoint
  and does not carry ordinary Dial Fields. Its `accept_default_resolvers`
  is not Linker's failover mechanism. External Tailscale on macOS uses
  Linker's existing UDP/TCP Quad100 binding when preservation is enabled.
  It does not receive another resolver's detour.

The following is an excerpt for a profile with `anthropic.com` as the
only DNS policy. The connection lookup has guards for TCP/UDP and an
unresolved destination; additional earlier policies and hosts generate
additional guards. The JSON is a build result, **not** a configuration
file to install:

```json
{
  "dns": {
    "servers": [
      {
        "type": "https",
        "tag": "dns-resolver-claude-doh",
        "server": "1.1.1.1",
        "path": "/dns-query",
        "detour": "Claude"
      }
    ],
    "rules": [
      {
        "domain_suffix": "anthropic.com",
        "action": "route",
        "server": "dns-resolver-claude-doh",
        "disable_cache": true,
        "disable_optimistic_cache": true,
        "rewrite_ttl": 0
      }
    ]
  },
  "route": {
    "default_domain_resolver": {"server": "dns-direct"},
    "rules": [
      {
        "type": "logical",
        "mode": "and",
        "rules": [
          {"domain_suffix": "anthropic.com"},
          {"ip_cidr": ["0.0.0.0/0", "::/0"], "invert": true},
          {"network": ["tcp", "udp"]}
        ],
        "action": "resolve",
        "server": "dns-resolver-claude-doh",
        "disable_cache": true,
        "disable_optimistic_cache": true,
        "rewrite_ttl": 0
      },
      {"domain_suffix": "anthropic.com", "action": "route", "outbound": "Claude"}
    ],
    "final": "DIRECT"
  }
}
```

`linker profile compile` displays unredacted configuration. Use it **only
on a synthetic fixture** when collecting or sharing evidence. `dns query`
reports the configured `via`, the live response when available, and
whether it is a fake address. A configured tag is not a measurement of
egress. Correlate it with counted upstream connections and the business
connection's actual `chain` from the running core. The diagnostic bundle
lists named resolver names and `via`, not their URL.

## Entry points and failure behavior

| Entry | Where the lookup comes from | Limit |
| --- | --- | --- |
| Enhanced mode / TUN | The OS or app emits DNS; Linker handles DNS it captures. A matched named policy precedes Fake IP and returns its real answer or failure. Ordinary eligible names can still receive Fake IP. | For a later connection to a real IP, Linker needs usable reverse DNS metadata, a sniffable hostname, or an explicit business rule that matches the connection. IP-only traffic, shared IPs, encrypted SNI and app-controlled DoH are not safe bases for guaranteeing a domain rule. |
| System proxy | The system setting points apps to the mixed listener. Given a hostname in an HTTP request or CONNECT authority, Linker resolves it before forwarding; sniffing a different TLS name does not replace the bound authority. | The OS setting does not intercept unrelated lookups and does not make apps use the proxy. |
| Explicit HTTP proxy (normally 7890) | The same mixed listener uses the host in the HTTP request/CONNECT. A cache miss on the client is not required if the request carries a name. | An IP-only request is not resolved again. Test on a separate port if 7890 is in use. |

Domain policies do not distinguish the Claude application from a browser
querying the same name. DNS may come from the OS stub, a cache, a shared
resolver, proxy metadata, or an app's own resolver. Process attribution
available for some business connections is not reliable DNS ownership.

- Profile and core validation reject an invalid URL, missing resolver or
  outbound, unrepresentable group, or an ambiguous Hosts alias instead
  of installing a weaker policy. All rule sets before or in a named
  policy must be local and domain-only; both paths use the checked copy
  for that core run. Prefetch GeoSite with `linker ruleset update --name
  geosite-cn`. A rejected edit leaves the last **accepted** configuration
  in place; it does not apply the candidate.
- A matching DNS route is terminal. A thin wrapper on the native
  transport maps exchange errors (TLS, HTTP, dial, etc.) to `SERVFAIL`
  without adding alternate queries or exposing an endpoint's private
  path. A failed lookup for a proxy connection fails that connection.
- Hot selector switches interrupt old connections and reset bound DNS
  transports. Fallback changes drain pooled internal DNS connections;
  URL-test uses sing-box's group interrupts. Caches do not carry a
  proxy-bound answer across switching. New lookups and new business
  dials use the same configured group; they are not one atomic transaction
  with respect to automatic failover or a simultaneous group switch.
- Reload uses the normal Profile → Compiler → Core flow. Before an
  eligible DNS edit, Linker checkpoints the previous profile, then
  validates and starts the saved revision. An incompatible Helper is
  rejected; its group behavior is not approximated. If replacement of a
  saved named DNS configuration fails, Linker attempts to close stale
  listeners, reports any suspension error and does not query the old
  revision for diagnostics. The API includes `applied_revision` when the
  profile was saved. The Helper preserves an already installed
  macOS DNS takeover on failure; a later successful start or explicit
  stop owns network recovery. Brief unavailability is allowed. This is
  not an OS-wide kill switch for uncaptured traffic, an OS/client's retry
  policy, first-time TUN setup failure, or a Helper crash.

## Verification matrix

Run `make vet` and `make test` with the normal build tags, and use private
homes, loopback/test-network IPs and generated fixtures. Do not start a
real application or inspect private HTTP bodies. The automated tests and
remaining live gates are distinct:

The acceptance run used the pinned core, a local TLS DoH endpoint, counted
proxy hops and a mock HTTPS application. It ran cases 1–3 five times under
the race detector in a temporary home with network egress restricted to
loopback and ports 53, 10535 and 2336 blocked. All five domain/authority
cases used the selected hop, and all five returned `SERVFAIL` and refused
new business requests after selecting `REJECT`. The local Chromium DNS
smoke checks passed 6/6, and `make check` passed. No real TUN takeover,
production MagicDNS, bridge consumer, app or website was tested.

| Case | Evidence or gate |
| --- | --- |
| `api.anthropic.com`, `claude.ai`, `claude.com` | `TestNamedDNSPolicyCompilesIndependentOutbound` checks generated JSON. `TestNamedDNSDetour` uses a local TLS DoH server and counted HTTP CONNECT hops; the recorded business chain has the dedicated group and selected hop. |
| Group switched to `REJECT`, unreachable member, DoH error, saved member removed | `TestNamedDNSDetour`: DNS fails, the business connection fails, the earlier hop is not reused and the direct/default sentinels are silent. The selector can be recovered by picking a valid member. |
| Change final policy to `DIRECT` / another node; hot group switch | `TestNamedDNSDetour`: lookups still use the dedicated group. The next DNS and business connection move to the newly selected hop, not to the final policy. |
| Domestic and company DNS | `TestNamedDNSDetour`: an offline GeoSite fixture uses direct DoH; the earlier office policy still uses its own DNS. Fixed hosts remain ahead of both. |
| MagicDNS | Compiler and macOS interface-binding fixture tests (`TestTailscaleDNSPolicyCacheAndNoFallback`, `TestTailscaleDNSPolicyReturnsAAAA`). An actual tailnet is a separate live gate. |
| System proxy and explicit proxy | `TestNamedDNSOverSystemProxy` runs the listener and stubs the OS adapter. `TestNamedDNSDetour` sends HTTPS CONNECT to an isolated listener. Platform takeover and real applications are separate live gates. |
| DNS packet path, Fake IP and TUN | `TestNamedDNSDetour` uses the generated DNS inbound/hijack path without a TUN device. `make tun-e2e` in a disposable Linux environment checks actual capture, real vs. fake answers, `REJECT`, and recovery with a local Shadowsocks fixture. |
| Reload, revisions, API, imports and backup | `TestNamedDNSFailedReloadDoesNotQueryStaleCore`, `TestNamedDNSSettingsRevisionAndPartialCommit`, `TestNamedDNSGeoSitePrefetchAndRuleSetReload`, `TestNamedDNSHelperReloadAndExplicitTUNRecovery`, `TestNamedDNSFailedReplacementKeepsTakeover`, `TestNamedDNSProfileRedaction`, and the profile/backup tests. `UI_SMOKE_DNS=1` runs the named-resolver controls against a real isolated daemon in Chromium. |
| No alternate DNS | JSON has a terminal resolver action and no candidate server for it; local tests count the DNS/HTTP hops, office/direct/remote sentinels and unexpected destinations. On each target platform repeat with an isolated network and verify there is no protected query to UDP/TCP 53, the default line or the system resolver. Do not count the client-to-bridge stub packet or a separate node bootstrap as a DoH downgrade. |
| Every old bridge consumer has an equivalent native path | Live inventory and cutover gate, not proven by automated tests. Keep the bridge until that gate passes. |

## Phased migration and rollback

1. **Leave the old path intact.** Do not change the bridge on 10535, its
   service, or the fixed backend on 2336 to test this. Take a recovery
   point and document each approved test's listener and Linker home.
   Populate a separate profile with synthetic DNS and proxy fixtures.
2. **Prove behavior in isolation.** Check compiled tags, live lookup
   codes and counted destinations in normal, enhanced and explicit proxy
   modes. Exercise DoH failure, `REJECT`, a removed node, selector
   switching, `MATCH` changes, and failed reload. Verify independent
   office, direct and MagicDNS paths with consent on the target platform.
3. **Inventory and migrate one consumer at a time, with authorization.**
   Identify profiles, stubs, forwarding rules and other programs that
   still depend on 10535, as well as any separate 2336 consumers. Record
   each consumer's domain set, how names reach Linker and the expected
   business rule. Change that consumer to the equivalent native path,
   leaving the bridge available for consumers not yet migrated. Do not
   register the bridge as a fallback for a native protected rule.
4. **Observe and rehearse rollback.** Correlate outcomes and egress
   counters with redacted route metadata; don't record DNS URL paths,
   credentials or application bodies. Watch for traffic to 10535 over a
   representative period, including infrequent jobs and network changes.
   To roll back, pause the canary, preview its saved recovery point
   against the current revision, apply the reviewed preview, restore the
   consumer's previous 10535 setting and explicitly restart Linker if it
   was suspended. Recheck business and DNS paths. This is an explicit
   operator rollback, never an automatic fallback to the bridge.
5. **Retire only with separate approval.** Require evidence for **every**
   former consumer, zero unexplained uses, passing platform acceptance
   and a rehearsed rollback. First stop (do not delete) the bridge under
   observation, with its prior service configuration available for
   reinstatement. Remove it only after the stop-only observation window
   passes. The fixed backend has its own independent retirement decision.

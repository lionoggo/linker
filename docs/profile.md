# Profile reference

The profile is one YAML file (`profile.yaml` in the Linker home). Agents edit it with `linker profile get` / `linker profile set --revision <rev>`, or with the narrower commands (`node import`, `rule add`, `group select`, `sub add`, ...).

`linker profile get` (and the app's Profile page) hide node passwords, UUIDs, keys and subscription addresses as `***` unless you ask for them (`--secrets`, or "Show secrets" in the app). Saving the hidden form keeps the saved secrets; a new or renamed node or subscription needs its own.

Temporary rules (`linker site route --domain chatgpt.com --via US --for 2h`, `rule add --ttl`, or `app route --for`) are not written to the profile: they sit after device rules and before other rules until they expire. `linker temp list` and the Rules page show them. Open Manage rule lists, then Modules and temporary rules, to extend a temporary rule by an hour or end it.

```yaml
mode: rule                 # rule | global | direct
global: Proxy              # policy for global mode (default: first group)
listen: 127.0.0.1:7890     # local HTTP + SOCKS5 proxy
allow_lan: false           # share the HTTP/SOCKS5 port with LAN clients; see docs/lan-devices.md
tun: false               # enhanced mode: a virtual network interface takes every app's traffic (needs the Linker Helper, see docs/enhanced-mode.md)
# fake_ip: false         # enhanced mode answers DNS with fake IPs (on by default) so lines resolve names themselves
browser_listen: 127.0.0.1:7891   # authenticated proxy for IN-USER rules
socks_listen: 127.0.0.1:7892     # optional: an extra SOCKS5-only port (absent: none)
http_listen: 127.0.0.1:7893      # optional: an extra HTTP-only port (absent: none)
ipv6: false                      # optional: IPv4 only; public IPv6 refused (absent: on; desktop only)
ipv6_allow_ula: true             # optional: with ipv6 off, allow non-public IPv6 (ULA fc00::/7) in DNS and rules; public IPv6 stays filtered and refused
tun_stack: gvisor                # optional: enhanced mode's stack: system, gvisor, mixed (absent: mixed)
tun_mtu: 1500                    # optional: enhanced mode's MTU, 1280-9000 (absent: the core's default)
tun_strict_route: false          # optional: absent or true keeps strict routing (off only to debug)
fake_ip_filter: ["+.corp.example", "time.apple.com", "geosite:apple"]  # optional: real answers while Fake IP is on
test_url: https://www.gstatic.com/generate_204

dns:
  remote: [https://1.1.1.1/dns-query]   # used for proxied traffic, via the final policy
  direct: [system]                      # system | udp/tcp/tls/https/quic/h3 addresses
  hosts:                                # fixed answers, see DNS below
    router.lan: 192.168.1.1
  policy:                               # per-domain DNS servers, see DNS below
    - {match: corp.example.com, server: 10.0.0.53}

proxies:
  - uri: "vless://uuid@host:443?security=reality&pbk=...&sid=...&sni=www.apple.com#US"
  - name: HK
    type: shadowsocks      # see "Node types" below
    server: hk.example.com
    port: 8388
    method: 2022-blake3-aes-128-gcm
    password: "..."

subscriptions:
  - name: airport
    url: https://example.com/sub
    interval: 12h          # empty = update manually; new subscriptions default to the provider's suggestion, else 24h
    filter: "HK|JP|US"     # keep matching node names
    exclude: "剩余|到期"     # drop matching node names (the provider's notices)
    rename:                # regex replacements, in order ($1 for groups)
      - {pattern: "^【.*?】", replace: ""}
    flag: true             # put the country flag before names that have none

rule_sets:
  - name: OpenAI
    url: https://example.com/OpenAI.list
    format: list           # Linker downloads and converts it (to a binary .srs): Surge list, Clash rule-provider or sing-box rule set
    interval: 24h          # how often (default 24h)
  - name: ads
    url: https://example.com/ads.srs
    format: binary         # binary (.srs) | source (.json): sing-box rule sets the core may fetch itself

groups:
  - {name: Proxy, type: select, proxies: [Auto, US, HK, DIRECT]}
  - {name: Auto, type: url-test, use: [airport], interval: 5m, tolerance: 50}
  - {name: US only, type: select, use: [airport], filter: "US"}

rules:
  - DOMAIN-SUFFIX,openai.com,US only
  - PROCESS-NAME,Telegram,Proxy
  - IN-USER,work,US only
  - RULE-SET,ads,REJECT
  - GEOSITE,cn,DIRECT
  - GEOIP,cn,DIRECT
  - MATCH,Proxy
```

`ipv6_allow_ula: true` only has an effect with `ipv6: false`: DNS asks for both A and AAAA (strategy `prefer_ipv4`), public IPv6 answers are removed from DNS responses while non-public IPv6 (ULA `fc00::/7`, link-local, loopback) stays, and the route rule that refuses public IPv6 stays in place. Public IPv6 addresses in `dns.hosts` are ignored with a warning (a name left without addresses gets an empty answer and is not looked up elsewhere), and Fake IPv6 is off so AAAA answers stay real (an alias in `dns.hosts` gets an empty AAAA answer). It has no effect while IPv6 is on; in enhanced mode or for a gateway on a system without IPv6 it has no effect either (with a warning). Enhanced mode refuses it when the Linker Helper is too old to filter public IPv6. Phones have no IPv6 switch and ignore both fields.

Using internal IPv6 services with `ipv6_allow_ula`:

- Resolving is not routing. Send internal names direct with a domain rule (`DOMAIN-SUFFIX,corp.example,DIRECT`); add `IP-CIDR,fc00::/7,DIRECT` for connections made to the addresses themselves. In enhanced mode with Fake IP, Linker remembers which name an address was given for, so domain rules also apply to protocols that name no host, such as SSH. It keeps one name per address, the last one looked up, for as long as the DNS answer is valid. When several names share an address, such a connection can therefore follow the rule of another of these names; give them the same policy, or use separate addresses. Connections that name their host (HTTPS, HTTP) are not affected. This also applies to the real IPv4 answers given in this mode.
- In enhanced mode with Fake IP, AAAA queries in rule mode go to the direct resolver only: its ULA (`fc00::/7`) addresses are kept and anything else is answered empty (also `::` and `::1`, which blocking DNS servers give), without asking `dns.remote`. Privacy: that resolver (often the network's own) therefore sees the names of proxied sites too, as it already does when there are IP rules. An internal name that only another server knows needs a `dns.policy` entry.
- In global mode with Fake IP nobody is asked and AAAA is answered empty, except for `dns.policy`, `fake_ip_filter` and local names. Add internal IPv6 names to one of the first two.
- With Fake IP, a name with *only* an IPv6 address still gets a fake IPv4 answer for its A query, because the two queries are separate, and an app may prefer it; the connection then follows the rules by name, so an address rule alone does not match. Use a domain rule or `fake_ip_filter`.
- When Linker looks a name up itself and it has both a public IPv4 address and a non-public IPv6 one, the IPv6 one is ignored and the name goes by the rules as without `ipv6_allow_ula`; otherwise a rule for the internal network would send the public address direct, past the proxy.

## Node types

Nodes come from share links (`node import`, `uri:` entries), base64 subscription lists, Clash / mihomo YAML (subscriptions and `profile import-clash`) or explicit fields in `proxies:`. Linker never logs node secrets, and the API masks them (passwords, UUIDs, private keys, pre-shared keys) unless asked.

| Type | Share link | Clash `type` | Notes |
|---|---|---|---|
| `shadowsocks` | `ss://` (SIP002, legacy) | `ss` | all sing-box ciphers, including `2022-blake3-*` (multi-user keys `k1:k2`); plugins `obfs-local`, `v2ray-plugin`; ShadowTLS, see below |
| `vless` | `vless://` | `vless` | `flow: xtls-rprx-vision`, REALITY, transports `ws` `grpc` `http` (h2) `httpupgrade`; `xhttp` is not supported by the core and is skipped |
| `vmess` | `vmess://` (v2rayN JSON or URI) | `vmess` | `alter_id`, `global_padding`, `authenticated_length`, the same transports |
| `trojan` | `trojan://` | `trojan` | the same transports |
| `hysteria2` | `hysteria2://`, `hy2://` | `hysteria2` | `obfs: salamander`, bandwidth, port hopping (below) |
| `hysteria` | `hysteria://` | `hysteria` | Hysteria v1 over UDP (`faketcp` is not supported); `password` is the auth string, `obfs_password` the obfs key, `up_mbps`/`down_mbps` are required |
| `tuic` | `tuic://` | `tuic` | TUIC v5 (`uuid` + `password`); `zero_rtt`, `heartbeat`; TUIC v4 (token) is not supported |
| `anytls` | `anytls://` | `anytls` | idle-session settings |
| `wireguard` | `wireguard://`, `wg://` (v2rayN) | `wireguard` | several peers, `reserved` (e.g. Cloudflare WARP); AmneziaWG is not supported |
| `ssh` | `ssh://user:pass@host:port` | `ssh` | password or private key, `host_key` pinning |
| `snell` | — | `snell` | versions 4, 5 and 6; v5 connects with the v4 protocol (v5 servers accept it); `obfs: http`/`tls` with `obfs_host` (v4/v5) |
| `socks`, `http` | `socks5://`, `http(s)://` | `socks5`, `http` | |

Naive (`naive+https://`) is reported as not supported yet: the core needs an extra native library for it.

TLS options apply to every type that uses TLS:

```yaml
tls:
  enabled: true
  sni: www.example.com
  insecure: false
  alpn: [h2, http/1.1]
  fingerprint: chrome        # uTLS: chrome firefox edge safari 360 qq ios android random randomized
  reality: {public_key: ..., short_id: ...}
  ech: {enabled: true, config: <base64 ECHConfigList>}   # no config: looked up in DNS
```

An unknown fingerprint is replaced by `chrome`, with a warning. Share links carry ECH as `ech=<base64>` (or `ech=1` for a DNS lookup); Clash as `ech-opts: {enable, config}`.

**Port hopping** (Hysteria 2 and v1): `ports` lists extra ports or ranges and `hop_interval` how often to switch. Links may write them in the host part (`hysteria2://auth@host:443,20000-30000/?...`) or as `mport=20000-30000`; Clash as `ports: "20000-30000"` and `hop-interval: 30`.

```yaml
proxies:
  - {name: HY2, type: hysteria2, server: h.example.com, port: 443, password: "...", ports: ["20000-30000"], hop_interval: 30s}
```

**ShadowTLS** (v2, v3) wraps a shadowsocks node; Linker adds a ShadowTLS outbound named `<node>/shadow-tls` that the node dials through. From Clash: `plugin: shadow-tls` with `plugin-opts: {host, password, version}`; from Shadowrocket links: the `shadow-tls=` parameter.

```yaml
  - name: SS over ShadowTLS
    type: shadowsocks
    server: s.example.com
    port: 443
    method: 2022-blake3-aes-128-gcm
    password: "..."
    shadow_tls: {version: 3, password: "...", sni: www.apple.com, fingerprint: chrome}
```

**WireGuard** compiles to a sing-box endpoint named after the node; groups and rules use it like any node. A peer without `server` uses the node's server and port; `allowed_ips` defaults to everything.

```yaml
  - name: WARP
    type: wireguard
    server: 162.159.192.1
    port: 2408
    wireguard:
      private_key: "..."
      local_address: [172.16.0.2/32, "2606:4700:110::2/128"]
      mtu: 1280
      peers:
        - {public_key: "...", reserved: [1, 2, 3]}
```

## Sharing and exporting nodes

A node's share link (`linker node share --name <node>`, the share button on the Policies page, MCP `share_node`) is written the way the importer reads it, so importing the link gives the same node. Whole exports (`linker node export`, the Export button, MCP `export_nodes`) come as Clash YAML, sing-box outbounds (plus `endpoints` for WireGuard) or a base64 list of share links.

- **Secrets** (passwords, UUIDs, private and pre-shared keys) are placeholders such as `YOUR_PASSWORD` unless asked for (`--secrets`; in the app, "Include secrets" and a second confirmation). The result keeps its shape and still imports, ready to fill in. Files written with secrets get mode 0600. QR codes appear only with secrets, since a link with placeholders cannot be used.
- **Subscription nodes** are marked (a comment in Clash, a note in the app and the CLI): better to give the other person the subscription itself. Subscription URLs are never exported.
- **What a format cannot hold** is reported: Snell has no share-link format (export it as Clash); Clash has no Trojan without TLS; a WireGuard link holds one peer; custom WebSocket headers, early data, VMess padding options, TUIC heartbeat and AnyTLS idle settings have no link form and are left out with a note.

## DNS

For lookups not already decided by hosts or a DNS policy, `dns.remote` is the
usual final resolver (its queries travel through the final policy).
`dns.direct` normally resolves names that go direct, and is the default for
looking up proxy server addresses. Only the first server of each is used.

### Hosts

`dns.hosts` gives fixed answers, like Surge's `[Host]` section or a hosts file:

```yaml
dns:
  hosts:
    router.lan: 192.168.1.1               # one address
    nas.home: [10.0.0.2, "fd00::2"]       # several; A and AAAA queries get their own
    "*.dev.test": 127.0.0.1               # every subdomain (not dev.test itself)
    "+.internal.test": 10.0.0.9           # the domain and every subdomain
    api.staging.example.com: api.example.com   # another domain (an alias)
```

- A name mapped to addresses answers A and AAAA queries from the list (an empty answer when the list has no address of that family) and any other query type with an empty answer; it never reaches an upstream server. Exact names win over wildcards, and longer wildcards over shorter ones.
- Connections to the name go to the mapped addresses, including through a line: Linker looks the name up in the hosts list before the rules run. The rules still see the name (`DOMAIN` rules match it) and also the mapped addresses (`IP-CIDR` rules match them).
- A name mapped to another domain is an alias: connections to it go to that domain, whichever rule sends them; the rules decide by the name the app asked for. How: every routing rule gets a copy, placed just before it, that matches only alias names and sends the connection on to the target; aliases to the same target share one copy. Each distinct alias target therefore adds one copy of every rule (a profile with 300 rules and 3 alias targets compiles to about 1,200), and more than 10 targets gives a warning. Prefer mapping to addresses, or to few targets, when the profile has many rules. A DNS server cannot answer with another name's addresses, so in enhanced mode with Fake IP the alias gets a fake IP; otherwise the alias name must still resolve for apps that look it up themselves (the system proxy path does not need that). An alias to a name with addresses in `dns.hosts` takes those addresses.
- Names are case-insensitive. Clash `hosts` are imported.

### DNS by domain

`dns.policy` sends some names to their own DNS server, like Clash's `nameserver-policy` and Surge's `server:` option. Entries are checked in order; the first match wins.

```yaml
dns:
  policy:
    - {match: corp.example.com, server: 10.0.0.53}          # the domain and its subdomains
    - {match: "RULE-SET:corp", server: "tls://10.0.0.53"}   # a rule_sets entry
    - {match: "GEOSITE:cn", server: "https://223.5.5.5/dns-query"}
    - {match: home.arpa, server: direct}                    # the dns.direct resolver
    - {match: example.net, server: remote}                  # the dns.remote resolver
```

`match` also accepts Clash's spellings (`+.example.com`, `geosite:cn`, `rule-set:corp`); they are stored in the form above. Set exactly one of `server` (a legacy DNS address or `direct` / `remote`) and `resolver` (a named resolver below). A legacy address in `server` is contacted directly, not through a line. `remote` reuses `dns.remote`, so it does not pin the outbound independently of the final policy.

For a legacy address policy, a rule sending the name `DIRECT` also makes
Linker use that policy to resolve the name before connecting. This lets an
internal name work through the proxy port with only an office DNS server.
If that server cannot be reached, those connections fail. With ordinary
proxy routing, the line can receive the name and resolve it at its end. A
group currently selecting `DIRECT` does not act like a rule naming
`DIRECT` for this legacy connection lookup.

### Named resolvers with an outbound

Use `dns.servers` when both the DNS endpoint and how to reach it matter.
For example, given a node called `Claude Line`:

```yaml
mode: rule
dns:
  servers:
    - {name: claude-doh, url: "https://1.1.1.1/dns-query", via: Claude}
    - {name: domestic-doh, url: "https://223.5.5.5/dns-query", via: DIRECT}
  policy:
    - {match: corp.example.com, server: "10.0.0.53"}
    - {match: my-tailnet.ts.net, server: "udp://100.100.100.100"}
    - {match: anthropic.com, resolver: claude-doh}
    - {match: claude.ai, resolver: claude-doh}
    - {match: claude.com, resolver: claude-doh}
    - {match: "GEOSITE:cn", resolver: domestic-doh}
groups:
  - {name: Claude, type: select, proxies: ["Claude Line", REJECT]}
rules:
  - DOMAIN-SUFFIX,corp.example.com,DIRECT
  - DOMAIN-SUFFIX,my-tailnet.ts.net,DIRECT
  - DOMAIN-SUFFIX,anthropic.com,Claude
  - DOMAIN-SUFFIX,claude.ai,Claude
  - DOMAIN-SUFFIX,claude.com,Claude
  - GEOSITE,cn,DIRECT
  - MATCH,DIRECT
```

- `name` is a unique identifier (up to 64 ASCII letters, digits, hyphens or
  underscores, starting with a letter or digit; not `direct` or `remote`).
  `url` needs an IP literal, with optional port. Schemes: `https`, `tls`,
  `quic` (DoQ), `h3`, `udp` and `tcp`. An encrypted server must have a
  certificate valid for its IP. DoH can have a path (default `/dns-query`);
  hostname bootstrap, user info, query strings, fragments, `system`, and
  inline `via` on `dns.policy` are not supported. Choosing `udp` or `tcp`
  explicitly is plain DNS, not a fallback from an encrypted resolver.
- `via` is required: name a node, `select`, `fallback` or `url-test` group,
  or explicitly choose `DIRECT` (no proxy detour) or `REJECT`. A proxy
  detour cannot reach `DIRECT`, even through a nested group or node
  chain. `smart`, `load-balance` and `pick: speed` are not allowed in its
  path: they could choose a different member for DNS and traffic or undo
  a manual `REJECT`. Automatic groups can fail over **within that group**
  and can select different members by network protocol; use `select`
  for one fixed choice. A saved member that disappears blocks that
  selector until it is picked again; a `select` group with no saved
  choice uses its first member, like any other. The proxy must support the
  server's network (for example UDP for DoQ).
- A `dns.policy` `server` with a URL fragment (`https://1.1.1.1/dns-query#Proxy`,
  as mihomo writes it) is rejected: the fragment never chose an outbound.
  Profiles saved by older Linker imports are fixed when Linker starts: the
  fragment is removed (those servers always resolved directly) and the
  event log names the policies. Use a named resolver with `via` instead.
- Unknown keys directly under `dns:` are kept and do not stop Linker from
  starting, but the profile does not validate until they are fixed, since
  a typo such as `policys` would drop every policy. Unknown keys inside a
  `servers` or `policy` entry are rejected when the profile is read.
- A matched resolver has no backup DNS server. Transport errors return
  `SERVFAIL` or fail the connection. An unreachable member never turns
  its DNS query into `dns.direct`, `dns.remote`, system DNS or a query to
  another destination. Linker bypasses its DNS cache for named
  policies; proxy-bound answers have TTL zero. This does not invalidate
  addresses already held by an app.
- This binds **DNS**, not the business routing rule. Put the service
  domain rules ahead of any broader rules that would match them, and
  point them to the same group. Changing only `MATCH` does not affect the
  DNS detour; switching the whole app to global or direct mode still
  changes business routing. For a proxy request that provides a
  hostname, Linker uses the named resolver before forwarding the
  connection. An already-numeric connection is not resolved again.
- Keep company DNS and MagicDNS explicit and before broad rules.
  `tun_preserve_tailscale` keeps the existing interface-bound Quad100
  UDP/TCP handling on macOS. The MagicDNS addresses do not accept a proxy
  detour. A `RULE-SET` or `GEOSITE` match before or in a named policy
  needs a downloaded **domain-only** rule set, so DNS packets and
  connection lookups see the same matches. For the example, first run
  `linker ruleset update --name geosite-cn` against that Linker instance.
  For a custom list, register it, then use `linker rulelist update --name
  <name>`. Linker validates and holds the checked data fixed for each
  start; changed data is revalidated on reload.
- Fixed IP entries in `dns.hosts` still take precedence. Linker rejects a
  hosts alias that could overlap a named policy (including its target),
  rather than pass a rewritten hostname to an unbound lookup. With a
  set-based policy Linker cannot rule out overlap. Use a fixed hosts IP
  or remove the alias before installing that policy.

Edit named servers in **Settings → Advanced · DNS → Named DNS resolvers**,
then select one in **DNS by domain**, or use
`linker dns resolver-set --name claude-doh --url https://1.1.1.1/dns-query --via Claude`
and `linker dns policy-add --match anthropic.com --resolver claude-doh`.
Remove references before `linker dns resolver-remove --name claude-doh`.
See the [setup walkthrough](named-dns-resolver-guide.md) for UI, profile and
CLI instructions, and the [verification and migration guide](testing/named-dns-resolvers.md)
for the compiled config, entry-point limits and bridge rollback steps.

### Order, and Fake IP

Linker's DNS checks, in this order:

1. `dns.hosts` (fixed answers);
2. `dns.policy` (the chosen server's real answer, or failure);
3. in enhanced mode with Fake IP: local names (`.lan`, `.local`, `.localdomain`, `.home.arpa`, `.ts.net`);
4. names that `DOMAIN`, `DOMAIN-SUFFIX` or `GEOSITE` rules send `DIRECT`: the direct resolver;
5. with Fake IP and IP rules: the direct resolver, keeping its answer only when an IP rule covers it;
6. with Fake IP: a fake address; otherwise the remote resolver (or direct, without one).

So hosts and per-domain names can get real answers before Fake IP (an alias
gets a fake IP on purpose, see above). `linker dns query --name <domain>` (also
in Settings and over MCP) shows Linker's rule explanation and the active
core's answer when available. It reports the configured `via`, not a
measurement of the actual member. `GEOSITE` and `RULE-SET` entries cannot
be checked by the offline explanation, which lists them under `uncertain`.

Edit these in the app (Settings → Advanced · DNS) or with `linker dns host-set`, `dns host-remove`, `dns policy-add` and `dns policy-remove`.

## Rules

Rules are checked top to bottom; the first match wins. Format: `TYPE,VALUE,POLICY[,no-resolve]`. The last rule must be `MATCH,POLICY` (alias `FINAL`).

| Type | Value | Notes |
|---|---|---|
| `DOMAIN` | exact host | |
| `DOMAIN-SUFFIX` | `example.com` | matches the domain and its subdomains |
| `DOMAIN-KEYWORD` | substring | |
| `DOMAIN-REGEX` | Go regular expression | |
| `IP-CIDR` (`IP-CIDR6`) | prefix | resolves domains first unless `no-resolve` |
| `SRC-IP-CIDR` | prefix | client address (LAN devices) |
| `IP-ASN` | AS number, e.g. `13335` or `AS13335` | automatically downloads MetaCubeX ASN source rule sets; resolves domains unless `no-resolve`; see below |
| `GEOIP` | country code, or `private` | uses SagerNet geoip rule sets (see below) |
| `GEOSITE` | category, e.g. `cn`, `google` | uses SagerNet geosite rule sets (see below) |
| `PROCESS-NAME` (`PROCESS`) | executable name, e.g. `Telegram`, `chrome.exe`; on Android the app's package name, e.g. `org.telegram.messenger` | needs TUN (M1) to see every app; with the system proxy only apps that use it are seen. On Android only package names match; on iOS it never matches (the system does not say which app a connection belongs to) |
| `PROCESS-PATH` | full path | desktop only: never matches on phones |
| `DST-PORT` | `443` or `8000-9000` | |
| `SRC-PORT` | `50000` or `50000-51000` | client source port; independent of the destination port |
| `PROTOCOL` | `HTTP`, `HTTPS`, `TCP`, `UDP`, `QUIC` | TCP/UDP match the transport; HTTP/HTTPS/QUIC use sniffing. HTTPS matches TLS traffic, including non-HTTP TLS |
| `SUBNET` | CIDR, `ROUTER:IP`, `SSID:pattern`, `TYPE:WIFI/WIRED/OTHER` | current outgoing network, shared with network policies; see below |
| `USER-AGENT` | unsupported | parsing fails with a MITM explanation and alternatives: `PROCESS-NAME`, `DOMAIN`, `IN-USER` |
| `NETWORK` | `tcp` or `udp` | |
| `RULE-SET` | a `rule_sets` name | IP entries in a list match without resolving domains (Surge `no-resolve`) |
| `IN-USER` | username on `browser_listen` | per-browser / per-profile routing: point a browser profile at `browser_listen` with that username and password |
| `AND`, `OR`, `NOT` | conditions in parentheses | see below |
| `MATCH` | — | final rule |

Combine rules with `AND`, `OR` and `NOT`, as in Surge and Clash. Each condition is a rule without its policy, in its own parentheses; conditions can nest. `NOT` takes one condition.

```yaml
- AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT       # QUIC to example.com
- OR,((PROCESS-NAME,curl),(DST-PORT,8443)),DIRECT
- NOT,((OR,((GEOSITE,cn),(GEOIP,cn)))),Proxy                   # everything not Chinese
```

An `IP-CIDR` or `GEOIP` condition resolves the domain first unless it has `no-resolve`, as on its own. `linker route explain` evaluates combined rules too; a `GEOSITE` or `RULE-SET` condition it cannot check offline makes the rule uncertain only when it could change the result.

Policies are a group name, a node name, `DIRECT` or `REJECT`.

`GEOIP` and `GEOSITE` use [SagerNet's geoip](https://github.com/SagerNet/sing-geoip) and [geosite](https://github.com/SagerNet/sing-geosite) rule sets (`geoip-cn`, `geosite-google`). Linker keeps copies of the ones the rules use under `rulesets/`, updates them every 72 hours, and the core loads those copies, reloading a file in place when it changes: an update cuts no connection. Until Linker has a copy in use (the first time a rule needs one), the core downloads the set itself; a new copy is used from the next reload, or at once with `linker ruleset update --name geoip-cn`, which then reloads the core one time. A failed update keeps the copy from before. `linker ruleset list` shows every downloaded rule set (rule lists, IP-ASN data and geo data) with its source, last update, size and last error; `linker ruleset update [--name …] [--dry-run]` updates them now. The `__linker_geo_` name prefix is reserved for these copies.

`IP-ASN` uses [MetaCubeX ASN source rule sets](https://github.com/MetaCubeX/meta-rules-dat/tree/sing/asn), which contain IPv4/IPv6 prefixes. The normal rule-list downloader keeps a local copy under `rulesets/`, refreshes it daily and preserves the last good copy if a download fails. Run `linker rulelist update` to fetch immediately. No separate `rule_sets` entry is needed. The `__linker_ip_asn_` name prefix is reserved for these generated subscriptions. Without a first copy, compilation warns and skips the entire containing rule (including AND/OR/NOT), so the core can start and missing data inside NOT cannot become a catch-all. Offline `route explain` reads the same local data; without it the rule is uncertain. `no-resolve` behaves like `IP-CIDR`.

`SUBNET` describes the network this computer is on, using the same physical-interface snapshot as network policies; it does not match the destination or the address of a LAN client. A CIDR matches a local address of the outgoing interface. `ROUTER:` matches its default gateway IP exactly; it is not a router MAC address. `SSID:` is case-sensitive and supports `*` and `?`; macOS may hide it without Location permission, so prefer `ROUTER:` or a CIDR when the name cannot be read. `TYPE:WIRED` matches Ethernet (`TYPE:ETHERNET` is an alias). BSSID and cellular conditions are not supported.

Network changes recompile SUBNET conditions, including conditions nested in logical rules. An unknown network or hidden required field produces a warning and temporarily compiles that SUBNET condition as false, allowing the core to start. Logical rules use that false value too (so NOT of an unknown SUBNET is true) until a network change supplies known data. An offline explanation without a snapshot returns `unknown` and says which information is missing.

```yaml
rules:
  - IP-ASN,13335,Proxy,no-resolve
  - AND,((SUBNET,SSID:Office-*),(PROTOCOL,TCP)),DIRECT
  - SUBNET,ROUTER:192.168.1.1,DIRECT
  - SUBNET,192.168.1.0/24,DIRECT
  - SRC-PORT,50000-51000,DIRECT
  - PROTOCOL,QUIC,REJECT
  - MATCH,Proxy
```

For hypothetical connections, `linker route explain --host example.com --src-port 50000 --protocol HTTPS --verbose` supplies the source port and sniffed protocol. HTTPS is a TLS matcher, not a port-443 check or decrypted HTTP inspection; Linker does not perform MITM. Without a sniffed protocol, application-protocol rules remain uncertain when the transport could match. `--network tcp/udp` supplies the transport (defaults to TCP, or UDP with `--protocol QUIC`).

`linker site route` remains a compatibility command that writes profile rules: a category is a few `GEOSITE` lines (Telegram adds its `IP-CIDR` ranges), a site is a `DOMAIN-SUFFIX` rule, and a subscribed list is a `RULE-SET` rule. Existing conditions are updated in place; missing conditions are appended before `MATCH`. `linker app route` keeps matching process rules in place and appends newly observed helpers before `MATCH`. The desktop app manages these rules on one Rules page; the former Apps and Sites pages redirect to Requests and Rules.

### Editing rules

The app's Rules page shows one effective list in matching order, including existing device, temporary, module and override rules. Source rules are edited at their source. The rule editor has the form on the left and a live preview on the right. The form asks what to match and where it goes. Match is Website (a pasted URL is reduced to its host; Include subdomains picks `DOMAIN-SUFFIX` over `DOMAIN`), App (`PROCESS-NAME`, with recently active apps one click away), Service (the category presets, new rules only) or Other (every other condition, including logical ones, listed by plain name with the raw type beside it). Goes is Proxy (a group, which shows the line it uses now, or a single line), Direct or Block. Text mode, switched in the title bar, takes its outbound from the rule text and has no separate selector. The preview says the rule in words and shows the rule text, its position and the affected requests; the footer says what is missing or whether the rule can be saved. New rules go before `MATCH` unless Change in the preview picks another insertion point; changing an existing rule keeps its position. Dragging or using the move buttons creates a separate draft. Preview the proposed position and certain shadowing before Save and apply; representative request comparisons expand on demand, with changed matches listed first. Insertion choices use the same effective numbering as the table. A provably covered new rule cannot be applied until its position or condition changes. Complex or unavailable rule-set data is marked uncertain, never presented as proof that traffic will use the proposed route.

Each saved edit creates a recovery point. The feedback distinguishes saved configuration from a successful runtime reload and offers Undo while the configuration and selections still match that edit. If routing changes after preview, the draft closes and the list refreshes: select the target again before applying, so stale indexes cannot edit another rule. Category presets check every new condition for certain shadowing. Requests shows the actual chain and recorded matched rule; editing that rule is offered only when its runtime reference still matches the current configuration. Live line selection alone preserves that reference. Older records open the current rules without guessing a match. The rule test bar remains above the scrolling list and clears its result after configuration, selection or network changes while keeping the input. It is a hypothetical route explanation, not a replacement for recorded runtime evidence.

Profile rules removed by overrides are shown struck through by default; they can still be edited, moved or deleted in their profile. Source-layer rules are edited at their source. Manage rule sources has direct tabs for rule lists, modules and temporary rules. A rule-list subscription can be removed there together with its own list rules; subscribing alone does not add a route.

Profile, backup and export formats do not change. Existing app/site rules, App selector groups and their order remain intact during import and restore; there is no automatic sorting migration or new rule tier.

Device rules (an exact-host `SRC-IP-CIDR`, set on the Devices page) always come first: other rules are added, moved and edited below them, by the app, the CLI and the API alike. The final `MATCH` rule stays last; only its policy changes.

From the CLI: `linker rule preview --kind add --rule "DOMAIN-SUFFIX,example.org,Proxy"`, then `linker rule apply --preview-id <id>` is the reviewable edit flow. Legacy `rule add` is kept: omitted position means before `MATCH`, an explicit `--position 0` still means the first allowed position after device rules, and an existing identical condition is replaced in place. `rule move` is the explicit reorder operation. `linker rule types` (types, policies, rule sets), `linker rule check --rule ...` (validate without saving), `linker rule set --index N --rule ...` (edit in place), `linker rule add`, `rule move`, `rule remove`.

Clash `load-balance` groups import as `load-balance` with their strategy (Clash's default, `consistent-hashing`, when none is set; `sticky-sessions` becomes `consistent-hashing` with a warning). A proxy's `dialer-proxy` imports into `via`.

Clash names are accepted when importing (`REJECT-DROP`, `REJECT-TINYGIF` become `REJECT`). Unsupported Clash rule types such as `SCRIPT` are reported and dropped; `IP-ASN`, source ports, supported protocols and logical conditions are retained. `USER-AGENT` is reported with an explanation and alternatives. HTTP `rule-providers` are imported as `format: list` rule sets (`mrs` ones are reported and dropped).

## Groups

- `select`: you or an agent pick the member (`linker group select`); the choice survives reloads and restarts.
- `url-test`: picks the fastest member automatically (`interval`, `tolerance` in ms, `url`).
- `fallback`: uses the first member, in order, that works. A member is down when its health check fails (every `interval`, default 3m, against `url` or `test_url`, each check limited to `timeout` milliseconds, default 5000) or after 3 connections through it fail in a row; traffic then moves to the next member at once, and back to an earlier one as soon as its check passes again. Open connections stay where they are. When every member is down, the group keeps trying the one that went down first rather than refusing traffic. Checks pause while the group is unused (30 minutes, or the interval if longer) and run again on the next connection. The Line groups tab of the Lines page marks a group that is not on its first member ("On backup") and says why; `linker event list` records each switch. Clash and Surge `fallback` groups import as this type, with their `timeout` (Surge's in seconds). It is a Linker extension to sing-box (`linker-fallback`): with an older Linker Helper it runs as `url-test` until the Helper is updated.
- `smart`: uses the member that has worked best lately, per destination (see **Auto** below). Every real connection through the group counts (did it open, how long it took), and so does a health check of every member (every `interval`, default 3m, against `url` or `test_url`, each limited to `timeout` milliseconds, default 5000). The last 50 results per member are kept, in memory; a result counts half as much after 10 minutes. A member's success rate is S = (weighted successes + 1) / (weighted results + 1), its latency L the weighted average time of its successes, and its score 100 × S² × 500 / (500 + L), from 0 to 100: reliability counts more than speed. The group moves at once when its member is down (3 connections in a row failed, or its latest check failed); otherwise it moves only to a member scoring at least 15% and 5 points more, and not within 5 minutes of its last move, so two similar members do not take turns. When every member is down it stays where it is. Open connections stay where they are. `linker group list`, `GET /v1/groups` and the Line groups tab of the Lines page show each member's score and the latest switch with its reason. For each member they show why it is down first; otherwise its success rate as it is (the share of recent results that worked, not the smoothed S) and the average time of the results that worked. With too few recent results (less than about 3) they say "just started" instead of a percentage, and a member that nothing has got through lately has no average time; `linker event list` records each switch (`group.failover` when the member was down, else `group.smart`). Clash (mihomo's Smart variant) and Surge `smart` groups import as this type with their `url`, `interval` and `timeout`; their other options (`policy-priority`, `uselightgbm` and the like) are reported and left out. It is a Linker extension to sing-box (`linker-smart`): with an older Linker Helper it runs as `url-test` until the Helper is updated.
- `load-balance`: spreads connections over the members that pass their latency test (all of them until the first test, or when none passes). `strategy: round-robin` (the default) sends each new connection to the next member; `strategy: consistent-hashing` keeps each site on one member, by registrable domain (`www.example.co.uk` and `api.example.co.uk` share one) or IP, and moves a site only when its member goes down. `url` and `interval` tune the test as for `url-test`. Existing connections stay on their member.

```yaml
groups:
  - {name: Spread, type: load-balance, proxies: [HK 01, HK 02, JP 01]}
  - {name: Same site, type: load-balance, strategy: consistent-hashing, use: [airport], filter: "HK", interval: 5m}
```

sing-box has no load balancer of its own, so Linker adds one to its embedded core: `linker profile compile` shows these groups as type `linker-load-balance`, which stock sing-box cannot load. If enhanced mode runs the core in a Linker Helper of another version, the group runs as `url-test` until the Helper is updated (a warning says so). Linker's own tests and statistics see the load balancer. One limit: the connection list (the Requests page, `linker` connection views and the core's API) shows the load-balance group as the end of each connection's route, not the member that connection actually used.

Groups cannot contain themselves, directly or through other groups or proxy chains.

### Sources in use

The main group (the first `select` group, `Proxy`) and the automatic (`url-test`) groups in it can be limited to the lines of some sources. A source is a subscription, `subscription:<name>`, or `profile` for the lines added by hand. Lines listed in the main group by name are limited too; the other groups in it (a region group you made), `DIRECT`, `REJECT`, all other groups, rules and modules are not. An automatic group left without lines rejects traffic rather than sending it out directly.

Two keys say which sources are in use; at most one of them is set:

- `lines_from` (the current subscription): one source only.
- `lines_off`: every source except these. A subscription added later is in use.

```yaml
lines_from: subscription:airport          # only airport's lines
```

```yaml
lines_off: [subscription:backup, profile]  # every line but backup's and those added by hand
```

Without either, every line is used. When `lines_from` is set, `lines_off` is ignored (Linker never writes both).

Use only one source with `linker sub use --name airport` (`manual` for the lines added by hand, `all` for every line), or in the menu bar or tray menu; this clears `lines_off`. Turn a single source on or off with the switch on its row on the Lines page or `linker sub use --name backup --off` (`--on` to put it back); the others stay as they are, a `lines_from` turns into the equivalent `lines_off`, and the last source in use cannot be turned off. When the main group's line is no longer in use, it moves to the fastest line left (the first when none was tested). Removing a subscription takes it out of both keys (with `lines_from`, every line is used again); importing a Clash or Surge configuration keeps the current choice. Both are part of the profile, so backups carry them.

## Overrides

`overrides` keeps your own changes apart from what subscriptions and imported configurations bring, so they survive subscription updates and a Clash or Surge import (design: [design-subscription-overrides.md](design-subscription-overrides.md)). Each override has a `name`, a `scope` (`all`, or `subscription:<name>`), `enabled` (on unless `false`) and any of:

```yaml
overrides:
  - name: Airport fixes
    scope: subscription:airport
    nodes:
      remove: ["^Expire", "Traffic"]          # regular expressions on the final names
      patch:
        - {match: "HK|JP", set: {tls.sni: cdn.example.com}}
        - {match: "^US", via: Home relay}     # chain, as via: does
      add:                                    # count as this subscription's lines
        - uri: "trojan://...#Airport backup"
      via: {Airport backup: Home relay}       # chains for the nodes added here
    groups:
      prepend: [{name: Games, type: url-test, use: [airport], filter: JP}]
      append:  [{name: Streaming, type: select, proxies: [US 01, US 02]}]
      delete:  [Old region]
      members: {Proxy: {prepend: [Streaming], delete: [DIRECT]}}
    rules:
      prepend: ["DOMAIN-SUFFIX,corp.example,DIRECT"]
      append:  ["GEOIP,JP,Games"]
      delete:  ["GEOSITE,category-ads-all,REJECT"]
```

- **Nodes**: in scope are the subscription's nodes after its `filter`, `exclude`, `rename` and `flag` (with `scope: all`, every subscription's and your own). `remove`, then `patch`, then `add`. A patch may set only non-secret tuning fields: `tls.sni`, `tls.insecure`, `tls.alpn`, `tls.fingerprint`, `transport.host`, `transport.path`, `transport.headers`, `up_mbps`, `down_mbps`, `ports`, `hop_interval` (Hysteria), `congestion`, `udp_relay_mode`, `zero_rtt`, `heartbeat` (TUIC) and AnyTLS's idle-session settings; a field a node's protocol does not use is skipped for that node. Passwords, keys, the server and the protocol cannot be changed. `tls.insecure: true` turns off certificate checks and is always reported. So is a patch `via` on a SOCKS node, or an HTTP node without TLS, that has a username or password (`override.via_plaintext`): its credentials then go through that node unencrypted. Added nodes never take a subscription node's name: when a subscription starts shipping a node by that name, the added one is left out with a warning, and the profile keeps working. Those added for a subscription count as its lines (groups that `use` it, `lines_from`). Patches never see the nodes an override adds; chain those with the override's own `nodes.via` (added node name → node or group).
- **Groups**: `delete`, then `members`, then `prepend` (before your groups) and `append` (after them). Overrides cannot take over the main group (the first `select` group): a prepended group may not be a `select` group, and the main group cannot be deleted (or so replaced); its members can be changed. An added group may not reuse a name.
- **Rules**: `prepend` goes after device, temporary and module rules and before your own; `delete` removes your rules (whole lines, compared after normalising case and spaces); `append` goes before the final `MATCH`, which overrides cannot change.
- In order: the first override in the list applies first. An override for a subscription that does not exist waits until it does. Operations that match nothing are kept (a later update or import may bring what they name) and reported. `linker profile check` lists these warnings, and `linker route explain` reports a rule an override added as layer `override:<name>`.
- Limits: 50 overrides, 1000 operations in one override, 512 bytes per regular expression.

In the app: on the Lines page, each subscription's row has **Overrides…** in its "…" menu, and an "Overrides for all subscriptions" link sits under the list of sources; once a scope has overrides, the link says how many (and how many are off) and marks warnings. It opens that scope's list: switch each on or off, move it up or down, edit or remove it (removing shows what changes first), or import a Clash Verge Rev file. The editor has Rules (before your rules, after them, rules of yours to remove, with the Rules page's rule input), Nodes (patterns to remove with how many nodes they match now, field changes and chains, share links to add with their own chain), Groups (members, added groups, groups to remove) and Advanced, the whole override as YAML. Save always comes after a preview of the diff, with certificate checks turned off shown as a security change; the toast after saving has an Undo that restores the recovery point the save kept, named by its time.

Overrides also show where their changes land. The **Lines** page (on its line cards) tags a node an override added ("Added by override X") or changed ("Changed by override X"; hover for the fields it changed, never their values); the tag opens that override. **Rules** lists the rules overrides add in the place they apply, read only and tagged "From override X", with an Edit link to the override, and shows your rules an override deletes struck through ("Removed by override X"). **Requests** tags a connection whose rule came from an override ("Override X"), as it does for modules and temporary rules; the API gives the same as `added_by` / `changed_by` (`GET /v1/nodes`), `overrides` / `removed_by` (`GET /v1/rules`) and `layer` (`GET /v1/requests`).

From the CLI: `linker override list`, `linker override set --file o.yaml --dry-run` (or `--name Mine --rule-prepend "PROCESS-NAME,Zoom,DIRECT"`), `override enable` / `disable` / `move` / `remove`; MCP: `list_overrides`, `preview_override`, `set_override`, `enable_override`, `move_override`, `remove_override`. Every change shows what it does first (`--dry-run`): nodes added, removed and changed field by field, groups, rules, and nodes whose certificate checks it turns off. Each saves a recovery point.

Like nodes, a node added by an override has its secrets hidden in the profile shown without secrets, and so are `transport.headers` values in patches (they may carry a token). A hidden value (`***`) saved back keeps the saved secret only while the node still goes to the same server: changing its protocol, server, port, SNI or transport host, sending it via another node or group, or turning off its certificate checks needs the secret again. The `transport.headers` values of a patch go only to the servers of the nodes it matched when they were last given (`servers`, which Linker writes): a node that matches later on another server, from an import or a subscription update, does not get them and is reported (`override.header_skipped`). Give the values again to include it.

Profiles from now on keep top-level keys a Linker version does not know, so an older Linker that saves the profile no longer drops `overrides`; an older one still ignores them when routing.

### Importing Clash Verge Rev overrides

`linker override import-cvr --file Rules.yaml --dry-run` (MCP `import_cvr_override`, API `POST /v1/overrides/import-cvr`) turns one Clash Verge Rev override file into one override, named after the file (cut to 64 bytes) unless `--name` is given; an override with that name is replaced in place:

- **Sequence files** (`prepend`, `append`, `delete`) for rules, proxies or proxy groups; `--kind rules|proxies|groups` when the file alone does not tell (a file that only deletes names). Rules are parsed as Linker rules (Clash syntax); `MATCH`, unsupported rules and rules naming a policy or rule list this profile does not have are skipped. Proxies go through the Clash proxy importer and join the main group, as CVR adds them to the first `select` group; `dialer-proxy` becomes a chain (`nodes.via`); one naming `DIRECT`, `REJECT` or something this profile does not have is dropped and reported. A proxy or group with the name of one the profile already has is skipped (an earlier import of the same file does not count). A deleted proxy becomes `nodes.remove` of exactly that name. Groups keep their Clash type; a prepended `select` group is added after your groups instead, so the main group stays, and the main group is never deleted. `skip-cert-verify` becomes `tls.insecure` and is shown as a security change.
- **Merge files**: the older `prepend-rules`, `append-rules`, `prepend-proxies`, `append-proxies`, `prepend-proxy-groups` and `append-proxy-groups` keys, as above, and the `rule-providers` the added rules use (added as rule lists). Everything else is skipped with the reason: `dns`, `hosts`, ports, `mode`, `tun` and the like are this computer's settings, and whole `rules`, `proxies` or `proxy-groups` lists make a full configuration (use `linker profile import-clash`).
- **Scripts** are not imported: Linker does not run scripts.

The preview lists the diff, the rule lists it adds and every skipped part with the reason; it never shows passwords. Files are at most 1 MB.

## Proxy chains

`via` makes a node connect through another node or group (Surge `underlying-proxy`, Clash `dialer-proxy`): Linker connects to the `via` policy, and through it to the node's server. It is set by node name, so it works for subscription nodes too and survives subscription updates; an entry for a node that is gone (for example, dropped from a subscription) is kept and does nothing until the node comes back.

```yaml
via:
  US Home: HK 01           # US Home's server is reached through HK 01
  "airport/JP 01": Spread  # or through a group
```

The value must be a node or group, not `DIRECT` or `REJECT` (remove the entry to connect directly). Loops are refused, including ones through groups: `A` via `G` where `G` contains `A`. Set it on the Policies page (the "Via" menu next to each node, which offers only choices without loops) or with `linker node via --name "US Home" --via "HK 01"` (empty `--via` removes it).

`use` pulls in every node of the listed subscriptions; `filter` keeps only names matching a regular expression.

A subscription's `filter` and `exclude` match the provider's names; then `rename` and `flag` give the names Linker uses everywhere (groups, rules, the app). The flag is the country the node was measured to exit in (`linker node locate`), else guessed from its name. `linker sub preview` (or the Subscriptions page) shows the result before you save; `linker sub set` saves it and moves references to renamed nodes (group members, rule policies, chains in `via` on either side, nicknames, network policies, the lines you picked) to the new names. An edit that drops a node a rule still names is refused, with the reason.

When the provider sends a `subscription-userinfo` header, Linker shows the plan's data used and left and its expiry, and notes in the event log when it is about to expire, has expired, or has used 90% or all of its data. A failed update keeps the cached nodes; automatic retries back off from 5 minutes, doubling, up to the interval. Subscription URLs carry the provider's token: Linker keeps them out of errors, logs and the app, and the API masks them unless asked (`?secrets=true`). A subscription node whose name collides with another node is renamed `<subscription>/<name>`.

`include_all: true` adds every node, from the profile and all subscriptions, so the group keeps up with subscription updates. `country: US` adds every node whose traffic exits in that country, as Linker measures it through the node (`linker node locate`), whatever the node is called; with no such node the group rejects traffic rather than sending it out directly. The Apps page and `linker app route` create these groups for you:

**Auto.** The groups Linker makes for "auto" and for a country (`Auto`, `Auto US`) are `smart` groups over those nodes, so an app or site set to auto stays fast without anyone choosing a line:

- **Per destination.** A smart group scores its members for each destination separately: the site's registrable domain (`www.example.co.uk` and `api.example.co.uk` count as one), or, for a connection with no domain, the IPv4 /24 or IPv6 /48 it goes to. The domain is one the connection already has (the request's, or a sniffed one where sniffing is on); Linker sniffs nothing extra for this. A destination with a few recent results through a member uses its own score; otherwise the member's score over the group counts. A line that is slow or blocked for one site does not count against it for the others. Up to 2,048 destinations are remembered, in memory, and never logged.
- **Sticky.** A new destination starts on the group's member and keeps its member for 5 minutes, then moves only to one that scores clearly better for it (as the group does). Open connections never move. A member whose connection to a destination failed is left at once for that destination, and tried again there after 5 minutes. Failures to three different destinations in a row take a member down for the whole group; however many connections to one site fail, they never do. A UDP flow to a site whose member carries no UDP uses another member for that flow only.
- **Never an untested line.** A smart group starts with no member. It takes the first member that tests good, as soon as that result comes in (it does not wait for the rest of the round), and leaves a member that is down or untested as soon as another tests good. A connection never goes to an untested member while another tested good.
- **Racing.** A new TCP connection dials the best member for its destination; if that has not connected within 1.5 times its usual connect time (at least 50 ms, at most 300 ms; 300 ms when unknown), the next is dialed too, and so on up to four members; when one fails, the next is dialed at once. The first to connect is used; the others are closed when they connect, and count as slower, not as failed. The app sees an error only when all four failed. UDP is not raced.
- **Cold start.** With no member tested yet (just after start), a connection races up to four members the same way: those the last health checks found fastest first, then in order. The first to connect becomes the group's member ("first to connect at start"), and the health checks take over from there.
- **Connections that open but get nothing back.** Many proxy protocols report a connection as open as soon as the proxy server accepts it, before the server has reached the site. So Auto also watches each TCP connection. A connection fails for its site in two cases: the app sent data and the connection closed with nothing back, or a TLS connection (port 443, 8443 or 853, or sniffed as TLS) got no first byte within 3 to 8 seconds of the app's first write. Such a failure counts like a dial error. The line is down for that site, the next connection to it races the other lines, and the site is probed at once. A connection the app closes before sending anything never counts. Plain-text connections never count as failed for being slow: a long poll may wait a long time. One site failing does not take a line down for the others; failures at three different sites do, until a connection through it gets an answer again or a health check succeeds.
- **Per-site probes.** For each site in use (in the last 10 minutes, on a TLS port or port 80, by name or by IP address), Linker now and then measures how long reaching it takes through its member and through one other member at a time: a TLS handshake with the site (the certificate checked when the site has a name) or the first byte of an HTTP HEAD answer (port 80), never app data, the connection closed at once. Other ports are not probed: many proxies send nothing to the site until the app writes, so only real connections tell. A site moves to a member that is clearly faster for it (15% and 5 points, not within 5 minutes of its last move). At most two probes per site every 5 minutes and four at a time, and none while the group is idle. These handshakes reach the site through other lines, so the site sees them from those lines' addresses. The Policy groups page and `linker group list` say how many sites moved in the last hour; never which.
- **Which line is fastest for one site?** `linker group probe --group Auto --dest example.com:443` times a TLS handshake to that site through every line of the group. It prints each line's result next to the line Auto uses for the site now, and why. Nothing is recorded. Add `--dry-run` to see the lines and Auto's pick without connecting. A name under a wildcard DNS service such as `1-2-3-4.sslip.io` counts as its own site, not as part of `sslip.io`.
- **Debug log.** With the log level set to `debug` (in Settings, or `log_level` in `/v1/settings`), the Logs page shows one line for each of these events: a new site and the line it starts on, a race and its winner, each failure counted (dial error, no reply, or first-byte timeout), each probe result, and each site move. These lines name sites (domains or IP prefixes). Like every log line, they stay on this machine; a diagnostics export made while they are in the log includes them. They never contain passwords or tokens. At most 20 lines per group every 10 seconds; after that, one line says how many were skipped.
- **Learning.** About 1 in 20 new connections to a destination tries the runner-up, so the scores stay current. A connection records its download speed from its fastest burst of reads arriving back to back (no pause of 50 ms, lasting at least half a second, 256 KB or more), so a connection the app reads slowly or that sits idle records nothing. A member that downloads faster scores up to a third more, a slower one up to a third less; an old speed fades out.
- **Health checks** in a group of more than 12 members test, each round, every member not tested yet (all of them at first and after a reload), the current member, the 6 best others and 6 more in turn; at most 16 at once.

The Overview page shows such a group as "Automatic", with the line it uses at the moment. The automatic groups earlier Linkers made are converted when Linker starts: a `url-test` group, or a `select` group with `pick: speed`, named `Auto`, `Auto US` (or `Auto 2`, `Auto US 2`), over every node or that country's nodes, with nothing set by hand (members, `use`, `filter`, `url`, `interval`, `tolerance`, `timeout`). Every other group, an imported one or your own, keeps its type.

`pick: speed` has Linker keep a `select` group on the member that downloads fastest: it tests latency of every member, downloads about 1 MB through the quickest few, and selects the winner, after the core starts or reloads and then hourly (`linker node speed` runs it now). Lowest latency alone often picks a line that answers quickly but loads pages slowly.

```yaml
groups:
  - {name: Auto, type: smart, include_all: true}          # the best node for each site
  - {name: Auto US, type: smart, country: US}             # the same, among nodes that exit in the US
  - {name: Fastest, type: select, pick: speed, proxies: [HK 01, JP 01, US 01]}
  - name: "App: ChatGPT"                                   # made by the Apps page
    type: select
    include_all: true
    proxies: [DIRECT, Proxy, Auto, Auto US]
rules:
  - "PROCESS-NAME,ChatGPT,App: ChatGPT"
  - "PROCESS-NAME,ChatGPT Helper,App: ChatGPT"
```

Each app with its own route gets a select group `App: <name>`; its member is the app's choice (here `Auto US`), so changing the choice later is a switch, not a profile edit.

## Nicknames

`nicknames` maps node names to the names people see in the app. Rules and groups keep using node names, so renaming never changes routing. Set them on the Lines page or with `linker node nickname --name <node> --nickname <text>`.

```yaml
nicknames:
  "台湾HiNet[M][Trojan][测试][倍率:0.5]": 台湾家宽
```

`tun_preserve_tailscale: true` opts in to TUN address exclusions and known-process
bypass while `tun: true`. It defaults to false, applies in Global mode too, and
does not support Tailscale exit-node coexistence. See [network audit](network-audit.md).

On macOS this setting additionally binds explicit UDP/TCP Quad100 DNS servers
(`100.100.100.100`) to a dynamically verified external Tailscale interface,
including in normal proxy mode. Use existing `dns.policy` entries to select the
tailnet domains. An unavailable or ambiguous interface fails the lookup without
a public/default-interface retry. The application and Helper must both support
the transport. Rules already selecting DIRECT also get a narrower bound TCP/UDP
route for tailnet addresses on macOS, in normal and enhanced mode; preceding REJECT/proxy
rules retain their priority. Windows and Linux keep their existing Quad100 DNS
behavior. See [network audit](network-audit.md) for caching
and platform limits. This does not enable an embedded Tailscale client; for
that, see the next section. The two cannot be combined.

## Tailnet (built-in Tailscale)

The tailnet runs in normal and enhanced mode (macOS and Linux) and has API,
CLI and MCP commands. On supported desktop builds, open **Settings →
Tailscale** to log in, then select **View devices**. Authentication and any
required device approval complete joining; ordinary bidirectional access
needs no additional inbound/outbound setup. See [desktop controls](tailscale-ui.md).

A `tailscale` block makes Linker itself a node of a tailnet, without the
Tailscale app. The tailnet is a policy, like `DIRECT`, not a line: it is not
in the main group, the automatic group, speed tests, smart picking or service
checks.

```yaml
tailscale:
  name: TAILNET              # the policy name (default TAILNET)
  control_url: ""            # empty: Tailscale's servers; set for Headscale
  hostname: ""               # empty: the machine name
  ephemeral: false
  accept_routes: false       # use subnets other nodes advertise
  accept_search_domain: false
  exit_node: ""              # default exit node: a peer name or tailnet IP
  exit_node_allow_lan_access: false
  advertise_routes: []       # subnets this machine offers, e.g. [192.168.1.0/24]
  advertise_exit_node: false # offer this machine as an exit node
  advertise_tags: []         # e.g. ["tag:linker"]
  allow_local_ports: []      # empty: native local access; nonempty: explicit restriction
  taildrop_dir: ""           # where Taildrop files go; absolute or ~/...
```

The name can be used by rules (`IP-CIDR,10.0.0.0/8,TAILNET`), by `global`, by
`select` groups (not url-test, fallback, load-balance or smart groups, and not
with `pick: speed`), as `via` for a node, and as `via` for a named DNS
resolver. A node or group cannot have the same name; a subscription node that
has it is renamed `<subscription>/<name>`.

Linker refuses:

- `tailscale` together with `tun_preserve_tailscale: true`;
- `exit_node` together with `advertise_exit_node`;
- `advertise_routes` that are not networks (`192.168.1.1/24`) or that are a
  default route (`0.0.0.0/0`, `::/0`: use `advertise_exit_node`);
- `advertise_tags` not of the form `tag:name`;
- `allow_local_ports` outside 1–65535, repeated, or one of Linker's own ports
  (`listen`, `socks_listen`, `http_listen`, `browser_listen`);
- a `control_url` that is not an http(s) URL, or carries a user name;
- a `hostname` other than letters, digits and inner hyphens (at most 63);
- a relative `taildrop_dir`.

The auth key and the node's identity are never stored in the profile.

What the tailnet does, in every mode (rule, global, direct):

- Its MagicDNS names and the addresses it knows (peers, and subnets with
  `accept_routes`) go to it before the profile's rules, and so do
  `100.64.0.0/10` and `fd7a:115c:a1e0::/48`. MagicDNS names get real
  addresses, never Fake IPs; names of other tailnets (`*.ts.net`) are not
  taken. Hosts in an accepted subnet reached by name need a rule for the
  name (`DOMAIN-SUFFIX,corp.lan,TAILNET`).
- Through its tailnet address, peers reach this machine's running services
  using the native endpoint behavior when `allow_local_ports` is empty.
  A nonempty list keeps an explicit restriction: only its listed local
  ports pass. Existing nonempty lists are retained on upgrade. Linker's own
  ports (proxy listeners, core controller, daemon and web API) are refused
  before either local-access rule, including when those ports are listed.
  Applicable tailnet permissions and running services still determine
  reachability. Beyond this machine peers reach only what it
  advertises: the `advertise_routes` subnets, or anything with
  `advertise_exit_node`, where their traffic follows this profile's rules
  and their DNS queries get real answers.
- Advertising reaches this machine too, as with the Tailscale app: when an
  `advertise_routes` subnet holds one of its own addresses (its LAN
  address, say), or with `advertise_exit_node`, peers reach every service
  listening on that address (SSH, file sharing), not just
  `allow_local_ports`. Linker's own ports stay refused. Add a `REJECT` rule
  for that address if peers must not reach it.
- Linker warns when `global`, or the final rule, sends traffic to the
  tailnet while it has no exit node (only tailnet addresses would work), and
  about `dns.policy` entries for `100.100.100.100` and `ts.net` rules written
  for the Tailscale app.

How Linker runs it:

- **Login.** Without a saved key the tailnet waits with a login page (shown in
  the status, and a `tailnet` notification). A login key is kept in the
  system's secret store, never in the profile or the API's answers, and
  deleted once the node has logged in (kept for an `ephemeral` node, which
  needs it at every start). The node's identity is kept in
  `<Linker home>/tailscale/<name>/state` (0700) and never goes into backups,
  WebDAV uploads, exports or diagnostics. Logging out deletes it and the key;
  the next login is a new device.
- **Exit node.** `exit_node` is where it starts. A live choice, made without
  restarting the core, is kept with the select groups' choices (so restore
  points and backups carry it), and Linker puts the tailnet back on it after
  every start; choosing none is a choice too, which also clears an exit node
  the node itself remembered. A network policy can pick it on a network:
  `select: {TAILNET: <device>}` (or `""` for none). A device that is offline
  or unknown is reported and tried again.
- **Taildrop.** Files sent from devices of the same Tailscale user go to
  `taildrop_dir`, else `<Linker home>/tailscale/<name>/taildrop`; each arrival
  is a `tailnet` notification. Receiving cannot be turned off in Linker: turn
  file sharing off for the tailnet (Tailscale admin console, or Headscale's
  `taildrop.enabled`) if it must not.
- **Enhanced mode.** The core runs in the Linker Helper, so every app reaches
  the tailnet by address and MagicDNS name. It is one device across modes:
  Linker hands the node's identity to the Helper before the Helper starts
  the tailnet and takes it back while it runs and before it stops (each
  hand-over numbered, so an older copy never replaces Linker's). The Helper
  keeps its copy and received files in its own folder, per user; Linker
  moves each received file into `taildrop_dir` as you (never over an
  existing file: `name (1).ext`), and says so when there is no room there
  (`taildrop.no_space`; the file waits in the Helper). A Helper too old for
  the tailnet refuses enhanced mode (`tailscale.unsupported`) until it is
  updated. Windows runs the tailnet in normal mode only.
- **The Tailscale app.** In normal mode both can run; Linker warns, since apps
  that do not use Linker's ports reach the tailnet through the app. Enhanced
  mode is refused while the app is connected (`tailscale.external_client`):
  choose Disconnect in its menu. Quitting the app is not enough; on macOS and
  Windows its VPN stays connected without the app's window or menu bar item.

### Commands and tools

| What | CLI | MCP |
| --- | --- | --- |
| State, login page, peers, exit node, Taildrop folder, the profile block | `linker tailscale status` | `tailscale_status` |
| Change the block (only the flags given change; a list flag replaces its list) | `linker tailscale set --control-url … --hostname … --ephemeral on\|off --accept-routes on\|off --accept-search-domain on\|off --exit-node … --exit-node-allow-lan-access on\|off --advertise-routes … --advertise-exit-node on\|off --advertise-tags … --allow-local-ports … --taildrop-dir … [--dry-run]` | `set_tailscale` |
| Remove the block (the node's identity stays until you log out) | `linker tailscale set --off [--dry-run]` | `set_tailscale` with `off: true` |
| Log in | `linker tailscale login [--auth-key-stdin] [--dry-run]` | `tailscale_login` (the login page only) |
| Log out (deletes the identity and the saved key) | `linker tailscale logout [--dry-run]` | `tailscale_logout` |
| Use an exit node, live | `linker tailscale exit-node --peer <device> \| --none [--dry-run]` | `set_tailscale_exit_node` |
| Received files and transfers in progress | `linker taildrop list` | `list_taildrop` |
| Send a file | `linker taildrop send --peer <device> --file <path> [--name <n>] [--dry-run]` | `send_taildrop` (`path`, needs `confirm: true`) |
| Delete a received file | `linker taildrop delete --name <n> [--dry-run]` | `delete_taildrop` |
| Stop receiving a file | `linker taildrop cancel --name <n> [--sender <id>] [--dry-run]` | — |

The policy name cannot be changed through the API or the CLI (it would be a
new node, and rules naming it would stop matching): edit the profile for
that. A login key is read from the first line of standard input
(`linker tailscale login --auth-key-stdin < key.txt`) and never appears in
the command line, in output or in the API's answers; over MCP the login tool
only returns the login page or the state, and takes no key. A key only
creates a node: while this computer has one (unless `ephemeral`), a login
with a key is refused; log out first, or log in again at the login page. Every tailnet
peer that is online is listed on the Devices page and by `linker device
list` (`source: tailnet`), and `linker device route --via TAILNET` (or any
policy name) routes a device's traffic into the tailnet.

## Network policies

`network_policies` switch the mode or lines by the network the computer is on, like Surge's SSID policies: home Wi-Fi direct, the office through one line, everything else as usual. The first policy whose `match` matches applies; any one listed condition is enough.

```yaml
network_policies:
  - name: Home
    match:
      router: ["a4:2b:b0:01:02:03"]   # the router's MAC (recommended)
    mode: direct
  - name: Office
    match:
      cidr: [10.20.0.0/16]            # this computer's address is in this range
    select: {Proxy: hk-03}            # group -> member
```

Conditions:

| Key | Matches | Notes |
|---|---|---|
| `router` | the gateway's MAC address | Works without any permission. `linker netpolicy set --name Home --here --mode direct` fills it in for the network you are on. |
| `gateway` | the gateway's IP address | Many home routers share 192.168.1.1, so prefer `router`. |
| `cidr` | this computer's address on the network | Good for offices with their own address range. |
| `ssid` | the Wi-Fi name, `*` and `?` wildcards | macOS 14 and later hide the Wi-Fi name from programs without Location permission; Windows 11 24H2 does too. A hidden name never matches. |
| `type` | `wifi`, `ethernet` or `other` | |

A policy sets `mode`, `select` or both. What it sets is applied on top of your own settings and never saved: leaving the network brings back your own mode and the lines you picked. A choice you make by hand on that network wins until the network changes. Changing lines takes effect at once without restarting connections that do not use the group; changing the mode reloads the core once. With enhanced mode or a VPN on, the network is the one under the tunnel.

Linker looks at the network every few seconds, and again right after the computer wakes from sleep; `linker network show` shows what it sees and which policy applies, and the event log (`linker event list`) records each switch.

## Android: per-app VPN

Linker for Android can limit which apps use the VPN at all. Desktop Linker and the iOS app ignore this section.

```yaml
android:
  per_app: include        # off (default): every app; include: only these apps; exclude: every app but these
  apps:
    - org.telegram.messenger
    - com.android.chrome
```

`apps` are package names (`adb shell pm list packages`, or the app's Play Store address `?id=`). An app outside the VPN never reaches Linker, so no rule, mode or line applies to it: it uses the phone's network directly. To send an app through a particular line instead, keep it in the VPN and add a `PROCESS-NAME` rule with its package name. `include` needs at least one app. Apps that are not installed are skipped. Linker itself always stays in its VPN, which it needs to work.

## LAN devices

The Devices page shares the existing `listen` port with `allow_lan`, and writes
ordinary exact-host `SRC-IP-CIDR` rules at the top of the list, before existing
site, app, category and subnet rules. Devices use the proxy port; nothing is captured transparently (for that, run Linker on the router: see below). See [LAN proxy devices](lan-devices.md)
for device setup, QR details and retained traffic semantics.

## Router mode (gateway)

On a Linux router (OpenWrt and others), `gateway` makes Linker a transparent proxy for the LAN: devices need no proxy setting, their traffic goes through the router and the rules decide where it goes. It needs Linux and `linker daemon run` as root; elsewhere the daemon refuses it (on a computer, use enhanced mode, `tun`, instead). It cannot be on together with `tun`.

```yaml
gateway:
  enabled: true
  interfaces: [br-lan]               # LAN interfaces to capture (default br-lan, OpenWrt's LAN bridge)
  exclude_mac: ["aa:bb:cc:dd:ee:ff"] # devices that always connect directly
  dns_listen: 127.0.0.1:1053         # where Linker answers DNS for the LAN (default)
```

- **Capture:** the core creates a TUN interface with `auto_route` and `auto_redirect`. `auto_redirect` writes its own nftables table beside the router's firewall (fw4 on OpenWrt) and removes it when the core stops. Only traffic arriving on `interfaces` is captured; the router's own traffic, the core's included, is not.
- **DNS:** point the router's DNS server at `dns_listen` (on OpenWrt: dnsmasq forwarding to `127.0.0.1#1053`). LAN devices' DNS queries to other servers are captured too. Fake IP is on, as in enhanced mode (`fake_ip: false` turns it off). The router's own lookups for Linker use the DNS server the network hands out (DHCP), not the system resolver, which would loop back through dnsmasq.
- **Devices:** connections and request history show each device's LAN address. `exclude_mac` devices match a rule ahead of all others that sends them `DIRECT`; they still pass through the core, so they appear in the request history.

`scripts/gateway-e2e` tests it end to end in network namespaces (`make gateway-e2e`): a LAN device behind a "router" running Linker, TCP, UDP and DNS captured, Fake IP, `exclude_mac`, and a clean stop. Packaging for OpenWrt and a LAN web UI are separate steps; see [OpenWrt research](research-openwrt.md).

## Backup and restore

[Configuration backups](backups.md) preserve this profile, including
`network_policies`, with personal select-group choices in a versioned JSON
file. Exports omit credentials and URLs
unless explicitly included. Restoring keeps current system-proxy and
enhanced-mode activation and excludes update handoff state.

A node restored from a backup without its credentials, with none on this
computer for a node of the same name and destination, carries
`missing_credentials: true` and, in `missing_fields`, the names of the
credential fields left out (`password`, `uuid`, `username`,
`wireguard.private_key`, …). It stays in its groups and rules but connects
nowhere: it is compiled to an outbound that refuses every connection, so no
placeholder ever reaches its server, and node exports leave it out (skip code
`missing-credentials`). Importing its share link again (same name and
destination) with those fields fills it in place and clears the mark; so does
giving every field in `missing_fields` in the profile. The mark is not cleared
merely because the node would work without them: socks, http and hysteria
nodes log in without credentials too, and must not connect unauthenticated
by accident. A single share link (`linker node share`) is refused for a
marked node, as exports leave it out.

An older Linker does not know the mark: it drops `missing_credentials`, and
a marked trojan, shadowsocks or vmess node then fails to load. Give the
credentials before going back to an older version.

```yaml
proxies:
  - {name: Tokyo, type: trojan, server: jp.example.com, port: 443, missing_credentials: true, missing_fields: [password]}
```

## Import Surge configurations

`linker profile import-surge --file profile.conf --dry-run` previews a Surge
configuration; omit `--dry-run` to apply. `--file -` reads stdin. The import
replaces nodes, groups, rule sets, chains and routing rules and adds policy-path
subscriptions. The settings of this computer stay as they are (see [Settings
kept on import](#settings-kept-on-import)). A recovery point is saved through the
normal backup transaction before application.

The import dialog detects full Surge/Clash configurations by content. Preview
shows counts and every skipped entry before replacing routing configuration.
Proxy links and policy lists continue to append nodes.

Supported sections are Proxy, Proxy Group, Rule, Host and General (dns-server,
proxy-test-url).
Modern VMess requires vmess-aead=true. Supported transports include TCP and WS,
with TLS options, and TUIC v5 uses uuid/password; TUIC v4 is reported as
unsupported. Snell maps psk, version (4/5/6), obfs and obfs-host to the shared
node model; Snell v5 uses the core's v4 compatibility mode with a warning.
VLESS TCP policies support TLS and REALITY, including the Vision flow.
Versioned Chromium and Apple client fingerprints map to the core's Chrome
and Safari presets with a warning. REALITY uses the Chrome preset if no
fingerprint is specified. VLESS Encryption and other VLESS transports are
reported as unsupported.
Load-balance maps to the native group type. The include-all-proxies group
option accepts true/false and 1/0. Underlying-proxy on a node maps to via.
HTTP(S) policy-path resources become
ordinary subscriptions with masked URLs and the existing retry/backoff mechanism.
Their bodies may be Surge policy lists or complete Proxy sections; subscription
node chains cannot be retained and are reported. Until the first nodes arrive,
an otherwise empty subscription group rejects traffic. Local policy-path files
are not opened. RULE-SET and DOMAIN-SET HTTP(S) resources become list-format rule
sets, also when nested in logical conditions. A missing FINAL adds MATCH with a
warning; entries after FINAL are skipped.

Host address/alias entries map to `dns.hosts`; supported `server:` entries map
to legacy `dns.policy`. `dns-server` maps to `dns.direct` and `proxy-test-url`
to `test_url`. Global `encrypted-dns-server` and dynamic
`encrypted-dns-follow-outbound-mode` settings are reported, not translated
to an independent `via`; an affected encrypted `[Host]` entry is not
imported as a direct resolver. These are settings
of this computer: they are offered, not applied (see below). MITM,
Script, Rewrite sections and unmapped parameters are reported with section/line
locations. No diagnostic includes original credential or resource URL values.
Protocol syntax follows the [Surge manual](https://manual.nssurge.com/policies/overview.html)
and [external policy syntax](https://manual.nssurge.com/policy-groups/policy-including.html).

## Settings kept on import

Importing a whole Clash or Surge configuration (including migration) replaces the
routing configuration only: nodes, groups, rules, rule sets and chains. Settings
that belong to this computer are kept: mode, the global policy, listen and
browser listen addresses, LAN access, enhanced mode (`tun`, `fake_ip`,
`tun_preserve_tailscale`), `test_url`, DNS (remote, direct, hosts, named
servers and policies),
nicknames, network policies, the sources in use (`lines_from`, `lines_off`) and the Android per-app VPN (`android`). Subscriptions are kept too, and so are [overrides](#overrides): they are applied to the imported routing, and the preview lists each with what of it no longer matches (a rule it deletes that the configuration does not have, say). An override that no longer fits at all (a rule naming a group the configuration does not have, a group name it now uses) does not stop the import: it is switched off (`enabled: false`, its operations kept) and the preview says why; fix it and switch it on again.

When the imported configuration sets one of these to something else, the result
lists it under `settings` (`key`, `current`, `imported`, `overridden`), and the
preview shows it with a choice to take the configuration's value. Nothing is taken
unless asked: `linker profile import-clash --file c.yaml --override mode,dns.hosts`,
the `override` field of the API, or the checkbox in the app. Keys that can be taken:

| Key | Clash | Surge |
| --- | --- | --- |
| `mode` | `mode` | |
| `test_url` | | `proxy-test-url` |
| `dns.direct` | | `dns-server` |
| `dns.hosts` | `hosts` | `[Host]` addresses and aliases |
| `dns.policy` | `dns.nameserver-policy` | `[Host]` `server:` entries |

Taking `dns.policy` also takes the imported named servers it uses. If the
existing DNS configuration is kept, imports that would break a resolver's
outbound reference are refused; Linker does not redirect it to another
group. For Clash/Mihomo, an IP-based `nameserver-policy` endpoint with a
simple `#<known outbound>` or `#DIRECT` can become a named resolver.
`#RULES`, NIC bindings, combined/unknown fragment options, dynamic egress
without an explicit outbound, and multi-server entries with egress
directives are reported and skipped, not imported with the outbound
stripped. Legacy direct-only lists still take the first server, with a
warning. Unsupported global DNS settings such as `proxy-server-nameserver`
are reported separately.

For `dns.hosts` and `dns.policy` the result shows entry counts. Listen
addresses and LAN access are never taken from
another configuration: its ports are rarely right for this computer.

Before this, a Clash import reset mode, enhanced mode, the test URL and other
settings to defaults, and dropped the configuration's hosts silently; a Surge
import replaced DNS whenever the configuration had any.

## Migrate from an installed proxy application

Overview's first-run guide (where a detected configuration is recommended first), its
welcome screen and Configuration backups provide **Migrate from Surge /
Clash**. Choose a detected configuration, preview supported node/group/rule counts
and skipped entries, then import. The source application files remain unchanged;
Linker saves its own normal recovery point before applying. A source changed after
preview must be previewed again. Identical imports do not consume recovery history.

```sh
linker profile detect
linker profile migrate --from source_ID --dry-run
linker profile migrate --from source_ID --preview PREVIEW_ID
```

`--from` is an ID from detection, not a path. Without `--preview`, CLI migration
validates a fresh preview before applying. The underlying Surge/Clash importer
defines which settings can be carried over; its skipped entries remain visible.
`--override` works as for the importers ([Settings kept on
import](#settings-kept-on-import)).

Known locations include Surge's macOS application-support and iCloud Documents
folders, the shared `~/.config/clash` folder of ClashX / ClashX Pro, and Clash Verge
Rev / Mihomo Party profile indexes. Windows includes Clash Verge Rev under
`%APPDATA%/io.github.clash-verge-rev.clash-verge-rev`. Only confirmed selections are
marked current; other found files remain selectable candidates. Custom portable
locations can be exported and imported through the existing file dialog.

Detection reads at most 256 candidates and rejects files over 8 MiB, special files,
index traversal and symlinks escaping a source root. Undownloaded iCloud files are
listed without reading their contents. Metadata APIs return counts and reasons,
without paths, node records, passwords or subscription addresses.

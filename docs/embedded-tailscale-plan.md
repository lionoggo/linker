# Embedded Tailscale: implementation plan (P1)

Status: **plan, not implemented.** Revision 3 (2026-12-14; D7–D9 added), after a technical
review against the sing-box 1.14.6 / `sagernet/tailscale` sources and a
product/convention review. Awaiting approval. Nothing here changes the
product until the P1 work lands.

Related: [helper-config-policy.md](helper-config-policy.md),
[profile.md](profile.md), [api.md](api.md), [enhanced-mode.md](enhanced-mode.md).

Source abbreviations: `SB` = `github.com/sagernet/sing-box@v1.14.6`,
`TS` = `github.com/sagernet/tailscale@v1.102.1-sing-box-1.14-mod.5.0.20261019070639-79c1732442a9`
(the upstream module sing-box depends on; Linker uses it unmodified).

## 1. Goal

Turn on the official sing-box Tailscale endpoint inside Linker so that Linker
itself can be a tailnet node, without the Tailscale app installed:

- **Outbound:** reach tailnet devices (TCP, UDP, ICMP, IPv4/IPv6), resolve
  MagicDNS names, use a peer as an exit node, use subnets other nodes
  advertise (`accept_routes`).
- **Inbound:** tailnet peers reach chosen local services, and this machine's
  routes when it is a subnet router or exit node (`advertise_routes`,
  `advertise_exit_node`). Inbound traffic goes through Linker's rules.
- **Both modes:** normal mode (system proxy / local ports, in-process core)
  and enhanced mode (TUN, core in the Linker Helper), with **one tailnet
  identity** across mode switches.

Decisions already made (2026-12-13):

| # | Decision |
| --- | --- |
| D1 | P1 covers normal **and** enhanced mode. |
| D2 | The embedded endpoint and `tun_preserve_tailscale` (coexistence with an external Tailscale client) are **mutually exclusive**. |
| D3 | Main acceptance: Docker + Headscale end to end. Real-machine acceptance on the Mac Studio. |
| D4 | `advertise_routes` / `advertise_exit_node` are in P1 (fields + validation + e2e). Server packaging and docs for them come later. |
| D5 | One identity across modes, by synchronising node state through the Helper socket on mode switches. |
| D6 | Enhanced-mode acceptance on the Mac Studio needs the owner present or a non-Tailscale path (LAN SSH); a self-reverting script is only the fallback. |
| D7 | Taildrop is a Linker feature in P1: receive into a configurable directory, list, open/save, delete, send (5.3, 6.6). |
| D8 | **All** online tailnet peers appear on the **Devices** page (plus offline ones that have a device rule), and per-device routes (`SRC-IP-CIDR`) apply to them (6.4). |
| D9 | `via: TAILNET` covers nodes and named DNS resolvers; rule-set downloads via the tailnet are out of P1. |

### Non-goals (P1)

- Desktop UI (P2), except the small Devices page change required by D8. P1 is
  profile, compiler, daemon, Helper, API, CLI, MCP, the user-visible texts the
  daemon already emits (section 8.4) and that Devices change.
- iOS, Android, OpenWrt (their tag sets lack `with_tailscale`; OpenWrt also
  lacks `with_gvisor`). A profile with `tailscale` fails to compile there with
  a clear reason.
- Tailscale SSH server, certificate provider, DERP service, Funnel, Serve,
  Taildrive, relay server, `system_interface: true`. No profile field; the
  Helper policy rejects them.
- Taildrop UI (P2; P1 has API, CLI, MCP), Taildrop size quotas.
- More than one tailnet per profile.
- Fixing reload disconnects in general. A profile change still restarts the
  core and briefly drops tailnet connections; switching the exit node does not.

## 2. Hard constraints

1. **No changes to sing-box or its dependencies.** No fork, no `replace`, no
   patched copy. Only the official build tag `with_tailscale`, the option types
   in `SB/option/tailscale.go`, and exported API: `box.Endpoint().Get(tag)`
   (`SB/box.go`), the always-compiled `adapter.TailscaleEndpoint` interface
   (`SB/adapter/tailscale.go`: `SubscribeTailscaleStatus`,
   `SetTailscaleExitNode`, `Logout`). Linker registers no custom Tailscale type
   and needs no new direct module requirement. Compiled tailscale objects must
   be accepted by an official sing-box 1.14.6 binary.
2. **Upgrade rule.** Only `internal/compile`, `internal/core/singbox` and the
   Helper policy pin should need changes on a sing-box upgrade.
3. **Dependency direction.** `profile` and `compile` stay sing-box-free. No
   build-tag file pair is needed: `adapter.TailscaleEndpoint` exists in every
   build; without the tag the upstream stub fails at start with its own message,
   which Linker maps to `unsupported` / `tailscale.not_built`.
4. **Secrets.** The auth key and node state (machine and node private keys)
   are secrets: never logged (also registered with the log masker), masked in
   API/diagnostics, files 0600 / dirs 0700, not in backups or WebDAV.
5. **Tests** are offline, use temp homes and `LINKER_SECRETS=file`, never
   `LINKER_HOME` or the user's profile. The tailnet e2e is Docker-only and
   opt-in (`make tailscale-e2e`).
6. **Platforms.** OS-specific code in `_darwin.go` / `_windows.go` /
   `_other.go`. CI stays green on Linux, macOS and Windows.

## 3. Build

- `Makefile`: add `with_tailscale` to desktop `TAGS` (`with_gvisor`, which
  `SB/protocol/tailscale` requires, is already there). The CLI, the Helper
  (`linker helper run`, same binary) and `linker-app` all use `TAGS`.
  `IOS_TAGS`, `ANDROID_TAGS`, `OPENWRT_TAGS` unchanged.
- `go.mod`: `github.com/sagernet/tailscale` is already an indirect
  requirement; `go mod tidy` should change at most go.sum. Any new module is
  listed in the PR.
- Measure size before/after for `bin/linker` (45.8 MB today) and the app, on
  darwin/arm64, windows/amd64, linux/amd64. Report before step 2 starts.
- Side effect to regression-test: with a tailscale endpoint present, sing-box
  turns on `EXP_MultiPendingPackets` on the macOS TUN and GSO on Linux
  (`SB/protocol/tun/inbound.go`). Profiles **without** `tailscale` are
  unaffected; the e2e and the Mac Studio run cover the TUN path with it.

## 4. Profile model

One optional top-level object (the name is a field so a list can come later
without breaking files):

```yaml
tailscale:
  name: TAILNET              # policy name; default TAILNET
  control_url: ""            # empty: Tailscale's servers; set for Headscale
  hostname: ""               # empty: the machine name
  ephemeral: false
  accept_routes: false
  accept_search_domain: false
  exit_node: ""              # default exit node (peer name or IP); see 6.2
  exit_node_allow_lan_access: false
  advertise_routes: []       # e.g. [192.168.1.0/24]
  advertise_exit_node: false
  advertise_tags: []
  allow_local_ports: []      # local TCP/UDP ports tailnet peers may reach (6.3)
  taildrop_dir: ""           # where received files go; empty: <home>/tailscale/<name>/taildrop
```

`taildrop_dir` must be an absolute path (`~` expanded) writable by the user
who runs Linker, and not inside `<home>` subdirectories that hold secrets or
state (`tailscale.taildrop_dir`).

- **No auth key and no paths in the profile.** The key is set with
  `linker tailscale login --auth-key-stdin` (or the API, write-only) and kept in
  `secretstore` under the normalised name `tailscale-<lowercased name>-auth-key`
  (the store accepts `^[a-z0-9][a-z0-9-]{0,63}$`). Once the state holds an
  identity upstream ignores the key (`TS/tsnet/tsnet.go`), so it is deleted
  after the first successful login unless `ephemeral` is true.
- **Validation**, with `invalid` + `reason_code`:
  - `name` must not collide with a node, group, `DIRECT`, `REJECT`
    (`tailscale.name_taken`);
  - `advertise_routes` valid prefixes, not `0.0.0.0/0` / `::/0`
    (`tailscale.default_route`, mirrors `SB/protocol/tailscale/endpoint.go`);
  - `advertise_exit_node` with `exit_node` (`tailscale.exit_conflict`, mirrors
    upstream);
  - `tailscale` with `tun_preserve_tailscale: true`
    (`tailscale.external_mode`, D2);
  - `allow_local_ports` must not include Linker's own listen/API/controller
    ports (`tailscale.port_reserved`).
- Older Linker versions keep the block in `Extra` and ignore it (existing
  behaviour); an e2e step checks the round trip.

### 4.1 Product placement

The tailnet is **a policy, not a line**:

- Not in the main group, the automatic group, latency tests, smart/auto-pick,
  `lines_from` / `lines_off`, service checks, subscription overrides or
  Surge/Clash import.
- Can be named by rules (`IP-CIDR,10.0.0.0/8,TAILNET`), by `select` groups
  (by hand), by `global`, and by `via` (6.5). Group probes / url-test skip it.
- Pointing a group, `global` or `FINAL` at TAILNET **without** an exit node is
  allowed but warned: internet destinations would fail.
- Tailnet address ranges and this tailnet's MagicDNS names reach it
  automatically in every mode (5.2).
- Traffic statistics count it under its name like a policy.
- Tailnet peers that send traffic through this machine are devices, listed on
  the Devices page with a tailnet marker, and can get their own route (6.4).

## 5. Compiler output

### 5.1 Endpoint and DNS server

- `endpoints[]`: `{type: tailscale, tag: <name>, state_directory,
  taildrop_directory, auth_key?, control_url, hostname, ephemeral,
  accept_routes, exit_node, exit_node_allow_lan_access, advertise_routes,
  advertise_exit_node, advertise_tags}`. Field names match
  `SB/option/tailscale.go`. The compiler stays pure: the daemon passes the two
  directories and the auth key in `compile.Options`.
- `dns.servers[]`: `{type: tailscale, tag: dns-tailnet, endpoint: <name>,
  accept_default_resolvers: false, accept_search_domain}`.

### 5.2 Rules

DNS rules, before user DNS rules:
- `preferred_by: [dns-tailnet]` → `dns-tailnet`. (DNS `preferred_by` takes
  **DNS server** tags: `SB/route/rule/rule_item_preferred_by_dns.go`.) No
  blanket `ts.net` suffix: names of other tailnets (Funnel) would get
  NXDOMAIN from this resolver.
- These names are excluded from Fake-IP so apps get real tailnet addresses.
  Queries arriving from the tailnet inbound (this machine as exit node) also
  get real answers.

Route rules:
1. **Before** the fixed `sniff` / `hijack-dns` rules: inbound protection (6.3),
   so peers cannot use Linker's DNS on arbitrary ports.
2. After them, before user rules: `preferred_by: [<name>]` → `<name>` (route
   `preferred_by` takes outbound/endpoint tags), then
   `ip_cidr: [100.64.0.0/10, fd7a:115c:a1e0::/48]` → `<name>`.
3. User rules follow and may send other traffic to `<name>`.

Modes: the automatic rules are emitted in `rule`, `global` and `direct`
mode (today `global` and `direct` return early in `singbox.go`; the tailnet
block goes before that point). `ip_is_private` does not include CGNAT, so the
explicit ranges are needed.

Existing advice in `docs/profile.md` (`ts.net → 100.100.100.100`,
`DOMAIN-SUFFIX,…ts.net,DIRECT`) is for the external client and is now
superseded by the automatic rules; the compiler warns when such rules exist
together with `tailscale`.

`accept_routes` subnets: `preferred_by` matches by IP (`PreferredAddress` →
`PeerForIP`), so subnet hosts reached **by name** through the system proxy or
Fake-IP are not matched before resolution. Documented; people add a rule for
the domain (`DOMAIN-SUFFIX,corp.lan,TAILNET`). Exit-node default routes are
correctly not "preferred".

### 5.3 Taildrop

Upstream always registers Taildrop receive (except tvOS) and creates
`taildrop_directory` at start, default `Taildrop` relative to the base path
(`SB/protocol/tailscale/endpoint.go`). The compiler therefore always sets
`taildrop_directory`: in normal mode the profile's `taildrop_dir` (or its
default); in enhanced mode the Helper forces a private inbox (7.1) and the
daemon moves finished files into `taildrop_dir` (6.6). Only devices of the
same Tailscale user can send. Receiving cannot be switched off inside Linker
without a sing-box change (forbidden by 2.1); the docs point to the
tailnet-level switch (Tailscale admin console "Send Files", Headscale's
Taildrop setting).

### 5.4 Other

- Enhanced mode: 100.64.0.0/10 stays routed into the TUN (no exclusion).
  TCP goes through L4 (the first rule is `sniff`, which stops L3 pre-match);
  UDP/ICMP may use 1.14's L3 pass-through. Both are fine.
- The endpoint's own traffic does not loop: control plane and DERP use the
  default dialer with `default_domain_resolver: dns-direct`; WireGuard UDP is
  bound to the default interface through `auto_detect_interface`, which Linker
  always sets (verified in review; checked again in e2e).
- `NoLinkerGroups` fallback unaffected.

### 5.5 Tests

Golden outputs (normal, enhanced, global, direct, exit node, advertise,
Headscale, `allow_local_ports`); `TestCheckDefaultAndRichProfiles` gains a rich
tailscale profile run through core `Check` **and** the Helper policy (with temp
directories; `Check` must not start the network); a test that tailscale objects
contain no Linker-only type; validation tests for section 4.

## 6. Core and daemon

### 6.1 Core access

New optional interface in `internal/core`, forwarded by `dual` and `remote`:

```go
type Tailnet interface {
    TailnetStatus(ctx context.Context) (TailnetStatus, error) // state, auth URL, self, peers, exit node
    TailnetSetExitNode(ctx context.Context, peer string) error // "" clears; live
    TailnetLogout(ctx context.Context) error
}
```

`core/singbox`: `box.Endpoint().Get(tag)` → `adapter.TailscaleEndpoint`;
status from `SubscribeTailscaleStatus` (already carries AuthURL, self, exit
node), so no direct import of tailscale internals. `SetTailscaleExitNode`
takes a StableID: the core maps peer name / IP → StableID from the status.

Environment: before starting a core, the daemon and the Helper clear
`TS_AUTHKEY`, `TS_AUTH_KEY`, `TS_CONTROL_URL` (tsnet reads them when its
fields are empty).

### 6.2 Daemon

- State directory `<home>/tailscale/<name>/state`, Taildrop
  `<home>/tailscale/<name>/taildrop` (0700), created by the daemon.
- **Login:** without identity and key, the endpoint waits with an auth URL;
  the daemon reads it from status (no log scraping). `login --auth-key-stdin`
  stores the key and restarts once.
- **Exit node is a selection, not a profile edit.** The profile's
  `exit_node` is the default. The live choice is stored in state with the other
  personal selections (`backups.go` personalSelections), applied with
  `TailnetSetExitNode` without a restart, re-applied after every start — also
  `""` explicitly, because a live choice is persisted in node state as
  `ExitNodeID` and would otherwise survive clearing the profile field.
  `network_policies` can therefore switch the exit node per network
  (`select: {TAILNET: <peer>}`), and undo / restore points work as for groups.
- **Logout:** `Logout` → stop core → delete both state copies and the key →
  start (upstream restarts its backend inside `Logout`, so the directory is
  not deleted while it runs).
- **External client check** (enhanced mode, darwin/linux): a running Tailscale
  client → `unavailable` + `tailscale.external_client`, suggestion to quit it
  or switch to `tun_preserve_tailscale`. Normal mode only reports it.
- **Changes, undo, backups:** `diff.go` settings list gains `tailscale`
  (`summary_code` `tailscale.settings`, `tailscale.exit_node`, registered in
  `internal/api/summary.go`). Restore points restore the profile block; node
  state and keys are never in backups or WebDAV (identity must not be cloned).
- **Route explainer** (`internal/route`): a built-in tailnet step before user
  rules: CGNAT/ULA ranges and inbound protection are exact; `preferred_by`
  matches are dynamic, so the explainer reports "tailnet, if the name/address
  belongs to it" with an uncertainty flag.
- **Other integrations:** `GET /v1/status` `features` gains `tailscale`;
  `netaudit` gains checks (endpoint state, external client conflict, loopback
  protection on); diagnostics export gets a tailnet summary without secrets;
  `internal/skill/SKILL.md` and MCP descriptions (`get_settings` mentions only
  `tun_preserve_tailscale` today) updated.

### 6.3 Inbound protection

sing-box rewrites inbound connections to the node's own tailnet IP into
`127.0.0.1` / `::1` **before** routing (`SB/protocol/tailscale/endpoint.go`,
`NewConnectionEx` / `NewPacketConnectionEx`). Without protection every peer
could reach loopback-only services, including Linker's API, proxy ports and
Clash API. The official Tailscale client does not do that.

Rules, first in `route.rules` (before `sniff`), matching `inbound: [<name>]`:
1. destination loopback and port in `allow_local_ports` → continue (normal
   rules, usually DIRECT);
2. destination loopback → `reject`;
3. destination is one of this machine's other addresses → `reject`;
4. anything else → continue only when `advertise_routes` /
   `advertise_exit_node` is set (subnet router / exit node; peers' traffic
   follows Linker's rules), else `reject`.

Linker's own ports can never be allowed (validation). Unit tests and e2e
check 6 cover this.

### 6.4 Tailnet peers on the Devices page (D8)

Today `internal/daemon/devices.go` counts only proxy inbounds (`mixed`,
`http`, `socks`; `tun` in router mode) as device traffic, and a device route
writes an exact `SRC-IP-CIDR` rule at the top of the rules
([lan-devices.md](lan-devices.md)).

- Every **online** peer from the endpoint status is listed (D8, option B),
  whether or not it has sent traffic through this machine, so a route can be
  set in advance. Offline peers stay listed while they have a device rule.
  `sourceDeviceIP` also accepts the tailscale inbound, so traffic, active
  connections and recent requests are counted for peers that do use this
  machine.
- A device route only has an effect for a peer whose traffic reaches this
  machine (it uses this machine as exit node or subnet router, or reaches an
  `allow_local_ports` service). The API marks each tailnet device with
  `uses_this_machine` (seen in the traffic window) so the page can say "route
  takes effect when this device uses <machine> as exit node".
- Peers sharing a node with this machine (its own tailnet address) are not
  listed.
- `api.Device` gains `source` (`lan` | `tailnet`, default `lan` so old
  clients keep working) and the peer's tailnet name from the endpoint status as
  `name` (falls back to the existing name sources).
- Routing: inbound protection (6.3) runs first, then the automatic tailnet
  rules, then the device's `SRC-IP-CIDR` rule, then other rules. A peer's
  internet traffic therefore follows its device route; traffic to other tailnet
  addresses stays on the tailnet. Global and Direct mode set device rules aside,
  as for LAN devices.
- The tailnet address of a peer (100.x / fd7a:…) is stable per node, so the
  `/32` / `/128` rule keeps working when the peer changes networks.
- The Devices page shows tailnet peers even when `allow_lan` is off (the
  LAN-sharing setup block stays as is), with a "Tailnet" marker; i18n keys in
  three languages. `make ui-smoke` covers the page.
- `linker device list` / `linker device route` and the MCP tools work
  unchanged, with the new `source` field.

### 6.6 Taildrop (D7)

Upstream exposes everything needed on `adapter.TailscaleEndpoint`:
`SubscribeTaildropInbox`, `MarkTaildropInboxRead`, `OpenTaildropFile`,
`DeleteTaildropFile`, `CancelTaildropReceiving`, `SendTaildropFile` (sender by
StableID). Partial files carry a `.partial` suffix until complete. No sing-box
change is needed.

- **Receive, normal mode:** the core runs as the user and writes straight into
  `taildrop_dir`. The daemon subscribes to the inbox for the list and events.
- **Receive, enhanced mode:** the core runs as root. Root must not write into a
  user-chosen path (symlink and ownership risks), so the Helper receives into
  its forced private inbox. The daemon subscribes through the Helper, and for
  each finished file streams it over the authenticated socket
  (`/tailnet/taildrop/open`), writes it into `taildrop_dir` as the user
  (temp file + rename, no overwrite: `name (1).ext`), then deletes it in the
  Helper. Same result as normal mode; files end up owned by the user.
- **Mode switch:** files still in the Helper inbox are moved before the core
  stops; a Helper restart is recovered by the next inbox scan.
- **List / delete / cancel:** received files (name, size, sender, time),
  files in progress; delete a received file; cancel an incoming transfer.
- **Send:** a local file to an online peer by name or IP (mapped to StableID),
  with progress. In enhanced mode the daemon streams the file to the Helper;
  the Helper never opens a user path.
- **Events:** a desktop event when a file arrives (`summary_code`
  `taildrop.received`), so the existing notification path can show it before
  the P2 UI exists.
- **Limits:** filenames are validated upstream; Linker checks free space in
  `taildrop_dir` before moving and reports `taildrop.no_space`. Quotas are out
  of P1.

### 6.5 `via: TAILNET`

Nodes, named DNS resolvers (`via`, commit 525da76) and rule-set downloads
whose server is on the tailnet dial without route rules; in normal mode the OS
has no route to 100.x. `via` accepts the tailnet name for nodes and named DNS
resolvers and compiles to `detour: <name>`. `route_site` / `route_app` /
`device route` policy lists accept TAILNET like a policy. Rule-set downloads
via the tailnet are out of P1 (documented).

## 7. Enhanced mode: Helper and identity

### 7.1 Helper policy

`internal/helper/config_policy.go` + `docs/helper-config-policy.md`:

- allow `endpoints[].type = tailscale` with exactly the 5.1 fields (today
  only WireGuard endpoints are allowed); reject SSH, certificate, DERP,
  `system_interface`, relay server fields and anything unknown;
- allow `dns.servers[].type = tailscale` with `endpoint`,
  `accept_default_resolvers`, `accept_search_domain`;
- **ignore the client's `state_directory` and `taildrop_directory`** and force
  `<Helper Dir>/tailscale/<owner uid>/<sanitised name>/{state,taildrop}`
  (root, 0700), like `cache_file` today. Keyed by the authenticated owner, so
  two macOS users never share an identity;
- the policy pin test and the unknown-field negative tests cover the new
  objects.

### 7.2 Capability and RPC

Helper `/info` gains `tailscale: true`; an older Helper with a tailscale
profile in enhanced mode → `unavailable` + `helper.update_required` (pattern
of `NamedDNS`). New RPCs, behind the existing peer authentication
(`config_auth.go`, `peer_*.go`): `/tailnet/status`, `/tailnet/exit-node`,
`/tailnet/logout`, `/tailnet/state` (export), `/tailnet/taildrop/inbox`,
`/tailnet/taildrop/open`, `/tailnet/taildrop/delete`,
`/tailnet/taildrop/cancel`, `/tailnet/taildrop/send` (streamed body);
`/start` accepts a state blob.

### 7.3 One identity across modes (D5)

The daemon's copy is canonical. Identity is entirely in `tailscaled.state`
(machine key and the profile's node key, written atomically by the tsnet file
store). Also synchronised when present: `tka-profiles/<id>` (Tailnet Lock)
and `profile-data/<id>`. Not synchronised: `tailscaled.log.conf`, log files.

- Normal → enhanced: the daemon sends the files in `/start`; the Helper writes
  them into its forced directory before starting. The Helper never opens a
  user-side path.
- Enhanced → normal, on Helper stop, and after login/logout/re-auth: the
  daemon calls `/tailnet/state` and writes atomically (0600).
- Generation number per export; a newer local copy is never overwritten by an
  older one. A Helper crash is recovered by the next export.
- `dual` runs one core at a time, so one node key is never used by two
  processes. The node key rotates only on re-authentication; the residual
  risk of a stale copy is a re-login, not a second node (e2e check 8).
- Blob size limit; contents never logged.

Windows: Helper core Check/Start is disabled today; P1 supports the endpoint
in normal mode there and refuses enhanced mode with the existing message.
macOS and Linux Helpers get the full path.

As built (step 7):

- An older Helper is refused with the existing `tailscale.unsupported`
  reason rather than a new `helper.update_required`.
- `profile-data/` is not synchronised: it only holds the netmap cache,
  which the node rebuilds; `tailscaled.state` and `tka-profiles/` are.
- Generations: the daemon numbers each hand-over (it writes the number next
  to its copy, the Helper keeps the one it was given). The Helper's copy is
  taken back only when it carries the daemon's current number; a Helper
  whose core already runs that tailnet keeps its own (a reload, or a core
  left running for an update with the current number).
- The hand-over and the Taildrop moves are hooks of the `dual` core
  (`BeforeHelperStart`, `AfterHelperStart`, `BeforeHelperStop`), so every
  path that starts or stops the Helper's core goes through them.

## 8. API, CLI, MCP, texts

`internal/api`, `docs/api.md`, `internal/cli/commands.go`, `internal/client`,
`internal/mcp` change together. Errors use existing categories (`invalid`,
`unavailable`, `unsupported`, `conflict`) with dotted `reason_code`s.

### 8.1 API

| Endpoint | Purpose |
| --- | --- |
| `GET /v1/tailscale` | state, auth URL, self IPs, peers (name, IPs, online, exit-node capable), exit node (default and live), external client detected |
| `GET /v1/devices` (existing) | devices gain `source: lan \| tailnet` |
| `PUT /v1/tailscale` | edit the profile block (`dry_run`, `revision`) |
| `POST /v1/tailscale/login` | `{auth_key?, dry_run?}`; key write-only; returns auth URL when needed |
| `POST /v1/tailscale/logout` | `{dry_run?}` |
| `PUT /v1/tailscale/exit-node` | `{peer \| null, dry_run?}`; live selection |
| `GET /v1/taildrop` | received files and transfers in progress |
| `POST /v1/taildrop/send` | multipart file + `peer`; progress via the event stream |
| `POST /v1/taildrop/delete` | `{name, dry_run?}` |
| `POST /v1/taildrop/cancel` | `{sender, name}` |

Reason codes: `tailscale.not_configured`, `tailscale.not_built`,
`tailscale.unsupported_platform`, `tailscale.external_client`,
`tailscale.external_mode`, `tailscale.needs_login`, `tailscale.name_taken`,
`tailscale.default_route`, `tailscale.exit_conflict`, `tailscale.port_reserved`,
`tailscale.peer_unknown`, `tailscale.taildrop_dir`, `taildrop.no_space`,
`taildrop.peer_offline`, `taildrop.not_found`, `helper.update_required`.

### 8.2 CLI

Two-word commands, hyphenated compound verbs, `--dry-run` on every change,
JSON when stdout is not a terminal, declared in `commands.go`:

- `linker tailscale status`
- `linker tailscale set [--control-url …] [--hostname …] [--accept-routes] [--advertise-routes …] [--advertise-exit-node] [--allow-local-ports …] [--off] [--dry-run]`
- `linker tailscale login [--auth-key-stdin] [--dry-run]`
- `linker tailscale logout [--dry-run]`
- `linker tailscale exit-node <peer>|--none [--dry-run]`
- `linker tailscale set --taildrop-dir <path>` (part of `set`)
- `linker taildrop list`
- `linker taildrop send <peer> <file>`
- `linker taildrop delete <name> [--dry-run]`
- `linker taildrop cancel <sender> <name>`

### 8.3 MCP

Tools mirroring status / set / exit-node / login (URL only; keys are not
accepted over MCP) / logout and Taildrop list / send / delete, with
descriptions; `get_settings` description updated. MCP `send` takes a local
path and states that it uploads the file to a tailnet device.

### 8.4 Texts

New `summary_code` / `reason_code` values reach the desktop event stream and
undo prompts even without new UI. P1 adds the `chg.*` / `reason.*` keys in
`web/src/i18n.tsx` (English, Simplified, Traditional Chinese), runs
`node ios/scripts/strings-from-i18n.mjs` and
`node android/scripts/strings-from-i18n.mjs`, and fixes the terms
"tailnet" / "exit node" in `docs/terminology.md` first.

### 8.5 Docs

`docs/profile.md` (sections 4–6, superseding the external-client advice when
`tailscale` is set), `docs/api.md`, `docs/enhanced-mode.md`,
`docs/helper-config-policy.md`, `docs/network-audit.md`,
`docs/linux-server.md` (root daemons fall back to the file secret store),
`docs/terminology.md`, README in three languages, CHANGELOG.

## 9. Acceptance

The user's running Linker.app, its Helper and its data are never touched.

### 9.1 Offline (CI)

`make vet`, `make test`: validation, golden output, core `Check`, Helper
policy (positive and negative), inbound protection, explainer, diff/summary
codes, state sync with a fake Helper (generations, atomic writes, logout
order), CLI schema, i18n string checks.

### 9.2 Docker + Headscale (`make tailscale-e2e`, opt-in)

`scripts/tailscale-e2e/` in the style of `scripts/tun-e2e`. Private Docker
network: Headscale; plain `tailscale` peer A; peer B on a separate LAN segment
with a host behind it; a Linux `linker` built with `TAGS`, `--home` in a temp
dir, test ports, `LINKER_SECRETS=file`. Pre-auth keys from Headscale.

1. Login with key; status Running, IPs, peers; key deleted afterwards.
2. Outbound TCP and UDP to A by IP and by MagicDNS name; a short name with
   `accept_search_domain` on and off.
3. ICMP to A in enhanced mode (privileged container, TUN + Helper).
4. Exit node: A advertises; `exit-node A`; a rule to TAILNET exits via A; live
   switch without core restart; clearing via profile really clears (no stale
   `ExitNodeID`); a network policy switches it.
5. `accept_routes`: B advertises its LAN; Linker reaches the host by IP; by
   name only with the documented rule.
6. Inbound: A reaches a service on an `allow_local_ports` port; A **fails** on
   another loopback-only port, on Linker's API/proxy ports, and on DNS to an
   arbitrary port.
7. Linker `advertise_routes` / `advertise_exit_node`: A uses Linker as subnet
   router / exit node; a Linker rule to REJECT is observed by A.
7a. Devices: every online peer (A, B) appears in `linker device list` with
   `source: tailnet` and its tailnet name before sending any traffic; a route
   set in advance for A takes effect once A uses Linker as exit node;
   `--via direct` / `--via reject` change what A observes for internet targets,
   while A still reaches tailnet addresses; an offline peer with a rule stays
   listed.
7b. Taildrop: A sends a file → it lands in `taildrop_dir` (normal mode) and,
   in enhanced mode, is moved there owned by the user with nothing left in the
   Helper inbox; name collision gives `name (1)`; delete and cancel work;
   `taildrop send A <file>` arrives intact (checksum); a symlink planted at the
   target name is not followed; low free space reports `taildrop.no_space`.
8. Identity: profile edit + restart, normal ↔ enhanced, forced Helper
   restart — one node in Headscale throughout (same node key).
9. Modes: `global` and `direct` still reach the tailnet; TAILNET as `global`
   without exit node warns.
10. Logout removes the node and both state copies; next login works.
11. Negative: with `tun_preserve_tailscale`; mobile/OpenWrt compile; older
    Helper capability; downgrade keeps the block in `Extra`; restore from
    backup does not copy identity.
12. No endpoint traffic loops through the TUN (capture on the container).

### 9.3 Mac Studio (real tailnet)

Preconditions, checked read-only first: what runs there (official Linker,
its mode, the Tailscale client); the operator reaches it over Tailscale (rex
host `mac-studio-rex.tail845fde.ts.net`). Record the official Linker's status,
selected lines and connection count before and after each step to show it was
not affected.

1. **Normal mode** (Tailscale client stays on): an isolated CLI daemon
   (temp `LINKER_HOME`, test ports, no system proxy, no TUN), ephemeral
   pre-auth key; checks 1, 2, 4 (if a real exit node exists), 6 through
   `curl -x` to the test port. Remove the node afterwards.
2. **Enhanced mode** with **`make preview-app`** (its own bundle id, data,
   port 9098 and its own Helper label), never the official Helper. Only with
   the owner present or a LAN SSH path (D6). If the official Linker runs in
   enhanced mode, the owner decides whether to pause it (one TUN at a time).
   The external client must be quit (D2), which cuts the rex link; a
   self-reverting script (timer: disable TUN in the preview app, relaunch
   Tailscale) runs as a safety net in any case. Checks: tailnet IPs and
   MagicDNS from ordinary apps, mode switch keeps the identity.

As built (step 9):

- Docker (`scripts/tailscale-e2e`): phases 1-4 cover checks 1-3, 6, 7b, 8
  and 10 above, plus forced DERP; phase 5 covers 5 (`accept_routes`, by
  IP), 7 (`advertise_routes`, `advertise_exit_node` offered, a REJECT rule
  seen by the peer) and 7a (Devices: the peer listed as a tailnet device,
  `--via reject` / `--via direct` for it). Not covered end to end: traffic
  through an exit node (the official client cannot do it in this Docker
  setup either), 9, 11 (unit tests only) and 12.
- Mac Studio: normal and enhanced mode passed with the owner present. The
  external client is detected by its interface, so quitting the Tailscale
  app is not enough on macOS: it has to be disconnected (the hint says so).
  The exit-node data path is still unverified (no exit node in that
  tailnet). A daemon exit seen once after `tailscale logout` did not
  reproduce in two replays; a fatal error now lands in `crash.log`.
  Report: [docs/testing/embedded-tailscale-acceptance-20261215.md](testing/embedded-tailscale-acceptance-20261215.md).

## 10. Work breakdown

Each step ends with `make vet` and `make test`.

1. Build tag; size report (CLI and app); CI on three OSes; TUN regression with
   a tailscale profile.
2. Profile model and validation; policy name usable by rules, groups,
   `global`, `via`; warnings; `docs/profile.md`.
3. Compiler: endpoint, DNS, automatic rules in all modes, inbound protection,
   Taildrop directory; golden tests; core `Check` + Helper policy check.
4. Core `Tailnet` interface, `dual` / `remote` forwarding, env clearing,
   name → StableID.
5. Daemon: directories, login/logout order, exit node as selection,
   external-client check, diff/summary codes, backups exclusion, explainer,
   status features, netaudit, diagnostics, Taildrop (6.6).
6. Secrets: secretstore naming, log masker, API masking, compile output masking.
7. Helper: policy, forced directories per owner, capability, RPCs, state sync.
8. API, client, CLI, MCP, skill; i18n keys and mobile string scripts; docs.
   Devices: backend (6.4), `source` field, Devices page marker, ui-smoke.
9. Docker e2e; Mac Studio acceptance; written report in `docs/testing/`.

## 11. Risks and open points

| Risk | Handling |
| --- | --- |
| Binary size / memory | Measured in step 1, reported before continuing. |
| Profile save drops tailnet connections | Accepted for P1; exit-node switch is live. |
| State sync creates a second node or loses identity | Generations, atomic writes, e2e check 8. |
| Loopback exposure to peers | 6.3 on by default; e2e check 6. |
| Taildrop cannot be disabled in Linker; root receives files in enhanced mode | Helper inbox is private; the daemon moves files as the user; same-user senders only; tailnet-level switch documented; quotas later. |
| Listing all online peers makes the Devices page long in big tailnets | Tailnet devices grouped after LAN devices; `uses_this_machine` shown; sort by activity. |
| TUN behaviour changes when an endpoint exists (multi-pending packets, GSO) | Regression in step 1 and e2e. |
| Control plane / DERP slow or blocked on some networks | P1 connects directly; proxying control traffic via the endpoint's dial `detour` is a follow-up. |
| Subnet hosts by name not matched before resolution | Documented, rule workaround. |
| Older Helpers | Capability check, `helper.update_required`. |
| Headscale vs Tailscale SaaS differences | Docker uses Headscale; Mac Studio uses the real control plane. |

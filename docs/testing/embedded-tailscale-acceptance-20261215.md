# Built-in Tailscale acceptance

Date: 2026-12-15, Asia/Shanghai. Build: `v0.3.15-13-g525da76-dirty` (sing-box
v1.14.6), the uncommitted work of [the embedded Tailscale plan](../embedded-tailscale-plan.md)
steps 1–9.

Two parts: the Docker end-to-end suite (`scripts/tailscale-e2e`, Headscale,
no internet) and a real Mac with the owner present (Linker Preview against
the owner's tailnet, beside the Tailscale app). The official Linker and its
data were not touched on either machine.

## Summary

| Area | Result |
| --- | --- |
| Docker e2e, phases 1–5 | 109 PASS, 0 FAIL (before and after the review fixes) |
| `make vet`, `make test` | PASS (before and after the review fixes) |
| Mac, normal mode | PASS |
| Mac, enhanced mode (core in the Preview Helper) | PASS |
| Mac, refusal while the Tailscale app is connected | PASS, new text |
| Mac, "daemon exits after tailnet logout" | not reproduced (2 runs) |
| Exit-node data path on a real tailnet | not tested (no exit node available) |

## Docker end-to-end

`sh scripts/tailscale-e2e/run.sh` in Colima (Linux arm64 containers),
Headscale 0.26.1, `tailscale:stable`. Run `full-r4`, 21:18–21:22, logs in
`~/.cache/linker-tailscale-e2e/full-r4`. Result `pass=109 fail=0`.

| Phase | What it covers | Checks |
| --- | --- | --- |
| 1 | embedded core: outbound by address and MagicDNS name, allowed local ports, refusals | 5 |
| 2 | daemon: login page and auth key, key deleted after login, exit node choose/switch/keep/clear, Taildrop both ways, logout and a new node after it | 21 |
| 3 | enhanced mode: core in the Helper, identity kept across mode switches, TCP/UDP/ICMP and MagicDNS without a proxy, Taildrop file ownership, root's Helper folder | 24 |
| 4 | forced DERP (scenario A: Headscale's relay, B: a separate relay, C: loopback stub resolver): relay reached by its real address, never a fake IP | 48 |
| 5 | routes and devices (new) | 11 |

Phase 5 (`scripts/tailscale-e2e/routes.sh`) runs Linker's CLI daemon in
normal mode with `accept_routes`, `advertise_routes: [10.206.0.0/24]`,
`advertise_exit_node` and a `REJECT` rule, next to a Tailscale subnet router
and a Tailscale peer:

- Linker reaches a host in a subnet another node offers (`accept_routes`).
- The peer sees Linker as an exit node (`advertise_exit_node`) and reaches a
  host behind Linker (`advertise_routes`).
- Linker's `REJECT` rule applies to the peer's traffic through Linker.
- The peer is listed as a tailnet device; a `reject` device route stops its
  traffic, a `direct` route lets it through again; another node keeps
  getting through (control).

Not covered by Docker: traffic through an exit node (the peer only sees the
offer), plan checks 9 and 11 (unit tests only) and 12.

## Unit tests

`make vet` and `make test` with the explicit package list (all packages but
`cmd/linker-app`, which `make vet` cross-vets for macOS and Windows): every
test package ok (after the review fixes: 45 packages, 39 with tests), the
iOS and Android builds compile. New tests: `TestRemoveEndpointKeepsANewerDaemonsFile`,
`TestKeepCrashOutput` (`internal/daemon/endpoint_test.go`).

## Mac

Mac Studio, macOS 27.2.1, arm64, the Tailscale app 1.106.3 installed and
connected (`utun4`, `100.70.211.24`). Linker Preview built with
`make preview-app` into a temporary folder and copied to
`~/LinkerTailnetAcceptance`; Preview data in
`~/Library/Application Support/linker-preview`. Profile: `MATCH,DIRECT`,
tailnet hostname `linker-accept`, login through the browser.

### Normal mode

| Check | Result |
| --- | --- |
| Warning on core start while the app is connected | PASS: "the Tailscale app also runs on this computer (utun4) …" |
| Login, state `Running`, peers listed | PASS (15 peers) |
| A peer by address through the proxy port | PASS: `rule (tailnet) / route TAILNET` |
| A peer by MagicDNS name through the proxy port | PASS |
| Taildrop from a peer, listed, mode 0600 | PASS |
| Taildrop to a peer | PASS |
| Devices: online peers listed as `tailnet` | PASS |
| Network audit: tailnet state, external client (info), inbound protection | PASS |

### Enhanced mode

The app was disconnected first (Disconnect in its menu).

| Check | Result |
| --- | --- |
| Enhanced mode on, core in the Preview Helper | PASS |
| Same node as in normal mode, and after enhanced → normal → enhanced | PASS |
| Plain programs reach peers by address and MagicDNS name (ping, curl without a proxy) | PASS |
| A received Taildrop file belongs to the user, not to root | PASS |
| Taildrop sent through the Helper | PASS |
| The Helper's own lookups use the core's DNS | PASS |
| The process behind a DNS query is identified | PASS |

### Refusal while the Tailscale app is connected

`linker tun on` with the app connected: refused, exit code 6,
`reason_code: tailscale.external_client`:

```
error: the Tailscale app is connected on this computer (utun4): enhanced mode cannot run Linker's own tailnet beside it
hint: disconnect the Tailscale app (Disconnect in its menu; quitting the app leaves its VPN connected), or use normal mode; …
```

On macOS quitting the app leaves its VPN connected, so the earlier hint
("quit the Tailscale app") did not help; the text now says Disconnect.

### Daemon exit after tailnet logout

In the first Mac run the daemon process was gone seconds after this
sequence, with its stderr lost: enhanced mode on, enhanced mode off,
`settings set --log-level info` (from debug), `tailscale logout`, `status`.

This build adds `<home>/crash.log` (a fatal error's report) and keeps stderr.
The sequence was replayed twice with `LINKER_CORE_LOG=debug`:

| Run | Log level change | Daemon over 90 s after logout | crash.log / stderr |
| --- | --- | --- | --- |
| 1 (20:31–20:33) | none (already info) | alive, 18/18 checks | header only / no panic or fatal |
| 2 (20:51–20:53) | debug → info | alive, 18/18 checks | header only / no panic or fatal |

Not reproduced; no cause is claimed. If it happens again, `crash.log` and
the daemon's stderr hold the evidence.

### Restore

Enhanced mode off, log level info, logged out, core stopped, daemon stopped
with Ctrl-C (exit 0, its `daemon.json` removed), ports 9098 and 17890 free,
system proxy off. The owner reconnected the app and removed the test nodes
from the admin console. `scutil --dns` matched the saved baseline except for
three resolver `order` values. The Preview Helper stays installed.

## Problems found and their state

1. A daemon that exits removed a newer daemon's `daemon.json` (the CLI then
   said the daemon was not running). Fixed: it removes the file only when
   the token is its own. Unit test; seen on the Mac (`daemon.json` removed on
   its own exit).
2. The hint said to quit the Tailscale app, which does not disconnect it on
   macOS. Fixed in the CLI, API, network audit, desktop and phone texts.
3. `settings set --log-level` does not raise the log level of a core running
   in the Helper; only `LINKER_CORE_LOG` does. Open, low priority.
4. The Tailscale app saves received Taildrop files to `~/Downloads` by
   itself. Not Linker's behaviour; noted for testers.

## Code review fixes (2026-12-16)

A code review of the uncommitted work found the following; each was checked
against the code before it was fixed. After the fixes, `make vet`,
`make test` and the Docker suite (run `full-r5`, 109 PASS, 0 FAIL) pass
again.

| # | Problem | Fix | Test |
| --- | --- | --- | --- |
| 1 | A start in the Helper retried on a busy port went without the tailnet identity, so the Helper could start an older copy of the node | the identity goes with every start until one succeeds | `TestTaildropAndStateOverTheSocket` |
| 2 | `allow_local_ports` could open the core's controller or a daemon port to peers (the profile check sees only the listeners) | Linker's own ports are left out of the allowed ports, with a warning | `TestTailnetAllowLocalPortsSkipsOwnPorts` |
| 3 | The network audit's build could drop an ended temporary rule before `expireTemp` (no core reload) and save state | the audit uses a check-only build | `TestNetworkAuditKeepsEndedLayers` |
| 4 | Choosing an exit node waited on the core without a limit while holding the daemon's lock | 10 s limit; a tailnet still starting keeps the choice for later | — |
| 5 | Moving a received file out of the Helper had no time limit (a stuck Helper held up a stop or switch) | 30 s to open, plus a second per MiB to copy | `TestMoveTaildropFileGivesUpOnAStuckHelper` |
| 6 | A login key was saved but never used while a node existed | refused with "log out first" (except `ephemeral`) | `TestTailnetLoginReloadsWithKey` addition |
| 7 | Docs said peers reach this machine only on `allow_local_ports`; with advertised routes or an exit node they also reach its services on its LAN address (as with the Tailscale app) | docs and the audit text say so; a `REJECT` rule stops it | — |
| 8 | The Helper used the Go resolver for its own lookups at all times, losing macOS split DNS | the Go resolver only while the pin is set | `TestPinResolverFollowsThePin` |
| 10 | A check-only build (a rule set's check) made the tailnet folders and ran the Tailscale app check | neither in a check-only build | `TestTailnetFoldersAndKey` addition |

A ninth finding (`DNSQuery` calling the core under the daemon's lock) did not
hold: the current code releases the lock first.

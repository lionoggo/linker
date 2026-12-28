# Linker architecture

This document describes the current desktop architecture of Linker: how the
UI, daemon, profile compiler, proxy core, and privileged Helper fit together.
It is intended for developers who need to locate a subsystem or trace a request.

The older [research architecture](research-architecture.md) records product
direction and early design choices. [Enhanced mode](enhanced-mode.md) covers
the Helper's operational and security details; this page explains its place in
the process and layering model.

## 1. One binary, several run modes

The Go module produces the `linker` binary. The same binary can run as:

- a CLI: `linker ...`;
- a user-session daemon: `linker daemon run`;
- the privileged Helper: `linker helper run`;
- the desktop application's bundled CLI, used by the app and installed into
  `~/.local/bin/linker`.

The Wails desktop executable is a separate command (`cmd/linker-app`), but it
embeds and starts the same `internal/daemon` Service in-process. On macOS the
application bundle also contains `Contents/Resources/linker`, which is the CLI
used to install or repair the privileged Helper.

The key point is that the Helper is not another proxy product or a separate
codebase. It is the same Linker core stack entered through `helper run` and
wrapped by a privileged local control service.

## 2. Logical layers

| Layer | Main packages | Responsibility |
|---|---|---|
| Clients | `web/`, `cmd/linker-app`, `internal/cli`, `internal/mcp` | Pages, desktop shell, command line, MCP tools |
| API contract | `internal/api` | JSON types, status/error contracts, enums |
| Control plane | `internal/daemon` | Service state, API routes, profile application, events, stats, backups, loops |
| Domain model | `internal/profile`, `internal/node` | User profile, subscriptions, nodes, groups, rules and codecs |
| Compilation | `internal/compile` | Linker profile/resolver model to sing-box JSON |
| Core abstraction | `internal/core` | `Core`, stats, history, DNS, probing and related interfaces |
| Local core | `internal/core/singbox` | Embedded sing-box implementation in the daemon process |
| Core transport | `internal/core/dual`, `internal/core/remote` | Select local or Helper core; JSON-over-local-socket client/server |
| Privileged host | `internal/helper` | Root/SYSTEM service, config policy, input protection and network recovery |
| Platform integration | `internal/sysproxy`, `internal/autostart`, `internal/netinfo`, `internal/secretstore` | OS proxy, login items, network observation and secrets |

Dependencies point inward. Profile and node packages do not depend on
sing-box. Only `internal/core/singbox`, `internal/helper`, and command wiring
directly construct or run the embedded core.

## 3. Process architecture

```mermaid
flowchart TB
    subgraph UserSession["User session (ordinary account)"]
        Web["React UI<br/>Wails WebView or browser"]
        CLI["linker / linker-preview CLI"]
        MCP["MCP / agent client"]

        App["Linker.app / linker-app<br/>Wails shell + tray"]
        Daemon["daemon.Service<br/>control plane"]
        API["/v1 HTTP API"]
        Profile["profile + subscription state"]
        Compiler["internal/compile"]
        Dual["dual.Core"]
        LocalCore["in-process sing-box"]
        RemoteClient["remote.Client"]

        Web --> App
        CLI --> API
        MCP --> API
        App --> Daemon
        Web -. in-process handler .-> API
        API --> Daemon
        Daemon --> Profile
        Daemon --> Compiler
        Daemon --> Dual
        Dual --> LocalCore
        Dual --> RemoteClient
    end

    subgraph Privileged["Privileged system service"]
        Helper["Linker Helper<br/>linker helper run"]
        Policy["config policy + file-input protection"]
        HelperCore["embedded sing-box"]
        Network["TUN, routes, DNS recovery"]

        Helper --> Policy --> HelperCore --> Network
    end

    Apps["Applications<br/>browsers, terminals, games, Docker"]
    SystemProxy["OS system proxy"]
    NetworkStack["OS network stack"]
    Nodes["Proxy nodes / direct / reject"]

    RemoteClient -->|"Unix socket or named pipe<br/>local JSON/HTTP protocol"| Helper
    LocalCore --> ProxyPort["127.0.0.1:7890"]
    HelperCore --> ProxyPort
    HelperCore --> TUN["TUN interface"]

    Apps --> SystemProxy --> ProxyPort
    Apps --> TUN
    ProxyPort --> LocalCore
    ProxyPort --> HelperCore
    TUN --> HelperCore
    Network --> NetworkStack
    HelperCore --> Nodes
    LocalCore --> Nodes
```

The desktop app does not normally run a separate `linker daemon run` process.
`cmd/linker-app` creates `daemon.Service` and runs it in a goroutine inside the
application process. The WebView calls the same service through an in-process
HTTP handler; the daemon also listens on loopback so the CLI and agents can use
the same instance.

The standalone CLI path is `linker daemon run`. It constructs the same Service
with `cli.DaemonCore(...)`, which returns a `dual.Core` containing both a local
sing-box core and a client for the configured Helper socket.

## 4. Why the Helper exists

System-proxy mode is unprivileged. Linker starts sing-box in the user process,
listens on a loopback mixed proxy port such as `127.0.0.1:7890`, and asks the
OS to use that proxy. Applications that respect the system proxy are covered.

Enhanced mode uses a TUN virtual interface to capture traffic from applications
that ignore the system proxy. Creating and configuring a TUN interface, adding
policy routes, and changing system DNS settings require administrator or root
rights. The Linker application itself remains in the user account.

Therefore Linker uses a privilege boundary:

```text
User daemon
  profile -> compiler -> checked sing-box JSON
                         |
                         v
                  dual.Core chooses target
                  /                   \
         in-process sing-box       remote.Client
                                        |
                                        v
                     root/SYSTEM Linker Helper
                        policy filter -> sing-box -> TUN
```

The Helper is a **privileged core host and network-operation boundary**, not a
UI service and not an alternative routing engine.

## 5. Core selection and handoff

`internal/core/dual` implements `core.Core` and switches between two
implementations:

- `Local`: sing-box running inside the daemon/app process;
- `Remote`: `internal/core/remote.Client` driving the Helper.

Only one selected core runs at a time. Before switching to Remote, `UseRemote`
pings the Helper. If it does not answer, enhanced mode fails with a clear
“Helper is not running” error and the current core is left untouched.

The selection rules live in `Service.pickCore` and `Service.wantRemote`:

- `profile.tun = true` means the core should run in the Helper;
- after enhanced mode is turned off, the core may remain in the Helper until
  Linker restarts or explicitly starts the core again;
- this avoids waiting for macOS port reuse after root-owned connections enter
  `TIME_WAIT`;
- an update/restart can hand the running core to the Helper so proxy service
  continues while the user application is replaced.

When TUN cannot start in the Helper, `Service.SetTUN` restores `tun: false` and
reapplies normal mode rather than leaving the machine without a working proxy.

## 6. Configuration path

A profile change follows this path:

1. The UI/CLI/MCP calls an API endpoint, for example `PUT /v1/profile` or
   `POST /v1/tun`.
2. `daemon.Service` validates and persists the profile/state.
3. `Service.build` resolves subscriptions, groups, rules, rule sets, DNS and
   runtime options.
4. `internal/compile` emits sing-box JSON.
5. `dual.Core.Check` validates the configuration.
6. `dual.Core.Start` starts it on the local core or sends it to the Helper.
7. In Helper mode, `helper.filtered` performs another policy pass before the
   embedded sing-box sees the config.
8. The daemon records events, notifications, logs, connection history and usage
   data.

The compiler is the only place that should need substantial changes when the
supported sing-box configuration surface changes. The Helper's explicit config
policy is intentionally narrower than arbitrary sing-box JSON.

## 7. Helper control protocol

`internal/core/remote.Handler` exposes a local HTTP-style API over a Unix socket
on macOS/Linux or a Windows named pipe. The client and server share wire types.

Important endpoints include:

| Endpoint | Purpose |
|---|---|
| `/info` | Core name/version, running state and Helper Linker version; the client uses it for ping/liveness |
| `POST /check` | Validate a configuration without starting it |
| `POST /start` | Start or replace the running core |
| `POST /stop` | Stop the core and restore network state |
| `POST /groups`, `/select` | Group state and selector changes |
| `POST /test`, `/group-probe` | Latency and group probes |
| `POST /totals`, `/connections`, `/closed` | Traffic and connection data |
| `POST /logs` | Capped core log ring with cursor and boot ID |
| `POST /fetch`, `/download`, `/dns` | Controlled outbound and DNS operations |
| Tailnet/network endpoints | Embedded Tailscale and network-change journal |

The daemon remains the owner of user-facing API semantics and masking. The
Helper protocol is an internal core transport, not the public Linker API.

## 8. Helper security boundary

Because the Helper runs as root or SYSTEM, it does not trust configuration sent
by the user process.

Connection protection:

- macOS/Linux sockets are created with mode `0600` and owned by the installing
  user;
- the server checks the peer UID with kernel credentials;
- only the owner and root may connect;
- Windows uses a protected named pipe and platform-specific identity checks.

Configuration protection:

- unknown config fields/types fail before files are opened;
- logs are not written to arbitrary files by the core;
- the cache database is forced into the Helper's private directory;
- the Clash controller is restricted to loopback;
- local rule sets and `*_path` inputs must be regular files owned by the owner
  and inside the owner's home;
- symlinks, hard links, special files and missing files are rejected;
- accepted files are opened with `openat`/`O_NOFOLLOW` and copied into a
  Helper-private `0700` directory with `0600` copies;
- file count, file size and total size are bounded;
- new contents for a running rule set are sent as bytes with the set's tag,
  never as a path; they replace only that set's private copy, after the running
  core checked them (see [enhanced mode](enhanced-mode.md));
- private copies left by a Helper that crashed are removed when it starts.

These checks reduce the risk that a compromised or mistaken user configuration
turns the root Helper into an arbitrary file reader/writer. They are not a
general filesystem sandbox. See [Helper config policy](helper-config-policy.md)
and [enhanced mode](enhanced-mode.md) for details.

## 9. Platform installation and identities

### macOS

The official and Preview builds use separate labels:

| Build | Label | Socket | Privileged binary | LaunchDaemon |
|---|---|---|---|---|
| Official | `dev.linker.helper` | `/var/run/dev.linker.helper.sock` | `/Library/PrivilegedHelperTools/dev.linker.helper` | `/Library/LaunchDaemons/dev.linker.helper.plist` |
| Preview | `dev.linker.helper.preview` | `/var/run/dev.linker.helper.preview.sock` | `/Library/PrivilegedHelperTools/dev.linker.helper.preview` | `/Library/LaunchDaemons/dev.linker.helper.preview.plist` |

`helper install` copies the current CLI to a root-owned path and registers a
LaunchDaemon with `RunAtLoad` and `KeepAlive`. The Helper data and logs live in
`/Library/Application Support/<label>/`.

### Linux

With systemd, the Helper is installed as a system service and uses
`/run/dev.linker.helper.sock` and `/var/lib/dev.linker.helper/`. Without
systemd, or for manual testing, run `sudo linker helper run` in the foreground.
Linux also assigns each Helper a deterministic private `ip rule`/route table
range derived from its data directory so official and Preview helpers can coexist
and crash cleanup can remove only its own rules.

### Windows

The Helper runs as a Windows service over a named pipe. The current repository
contains the service, pipe and security policy implementation; some activation
gates and platform-specific policies remain explicitly staged. See
[Windows Helper transport](windows-helper-transport.md) and
[Windows enhanced mode](windows-enhanced-mode.md).

## 10. UI entry points for the Helper

The primary product flow does not require a standalone “install Helper” page:

```text
Home or Settings
  -> Enhanced mode switch
  -> POST /v1/tun {enabled:true}
  -> Service.SetTUN
  -> helperState = missing/outdated
  -> InstallHelper
  -> administrator authorization
  -> wait for /info
  -> pickCore(remote)
  -> start TUN configuration
```

The main Enhanced switch is in `web/src/components/Enhanced.tsx`. It calls
`api.setTUN`, which posts to `/v1/tun`. The backend installs/upgrades the
Helper only when needed and then starts the core in it.

A separate `HelperSetup` component can call `POST /v1/helper/install` without
toggling enhanced mode. It is rendered when `status.helper` is not `ready`.
Currently its visible application placement is the Tailscale settings card; the
same component also explains manual `helper install`/`helper run` commands when
the daemon cannot install the service itself.

If the Helper is already `ready`, the standalone install block is hidden. That
is why an installed and healthy machine may show only “Linker Helper: ready”
rather than an Install button.

## 11. Preview isolation

`make preview-app` builds `Linker Preview` with `FLAVOR=preview`. It changes:

- app name and bundle identifier;
- URL scheme (`linker-preview://`);
- user data directory (`linker-preview`);
- loopback API port (`9098`);
- CLI name (`linker-preview`);
- login item identity;
- Helper label and all Helper paths.

This lets Preview and the official app run side by side without sharing profile,
state, socket or privileged service identity. The two Helpers still use the same
TUN address family and macOS DNS listener, so they should not both actively
enable TUN at the same time.

Every macOS app build (Preview, official, CI and release) adds the build tag
in `MAC_APP_TAGS` (`private_mac_apis`, one private WebKit key for the
[glass sidebar](appearance.md#glass-sidebar-macos)). The Mac App Store does
not allow private API; `MAC_APP_TAGS=` builds without it.

## 12. Request and data flows

### System-proxy request

```text
Browser/app
  -> OS proxy setting 127.0.0.1:7890
  -> local sing-box mixed inbound
  -> rules/group selection
  -> proxy outbound or direct/reject
```

### Enhanced-mode request

```text
Any app
  -> TUN interface / route
  -> Helper sing-box TUN inbound
  -> process and rule matching
  -> DNS/fake-IP handling if configured
  -> proxy outbound or direct/reject
```

### Control request

```text
React/CLI/MCP
  -> /v1/...
  -> daemon.Service
  -> profile/state update and compile
  -> dual.Core
       -> local sing-box, or
       -> remote.Client -> Helper -> sing-box
  -> API response / event / log / stats update
```

## 13. Mobile shape

The desktop Helper split is not used on iOS or Android. On mobile, the app's
network extension/VPN service plays the role of the privileged network host,
while the application process runs the daemon-like control logic. The shared
Core interface and compiled configuration remain useful, but process transport
and OS integration differ. See [iOS plan](ios-plan.md) and
[Android plan](android-plan.md).

## 14. Where to change things

| Goal | Start here |
|---|---|
| Add or change user-facing profile fields | `internal/profile`, then `internal/compile` |
| Change generated sing-box JSON | `internal/compile` and golden/core tests |
| Change daemon behavior or API | `internal/daemon`, `internal/api`, `docs/api.md`, CLI |
| Add a CLI command/flag | `internal/cli/commands.go` |
| Change local core behavior | `internal/core/singbox` |
| Change Helper endpoints | `internal/core/remote/remote.go` and Helper wrapper |
| Tighten Helper config validation | `internal/helper/config_policy.go`, `config_auth.go`, `config_policy_test.go` |
| Change macOS install paths/service | `internal/helper/install_darwin.go`, `paths_darwin.go` |
| Change Linux service/routes | `internal/helper/install_linux.go`, `routes_linux.go` |
| Change Windows pipe/service | `internal/helper/service_windows.go`, `listen_windows.go` |
| Change Enhanced UI | `web/src/components/Enhanced.tsx`, `web/src/pages/Settings.tsx`, `web/src/pages/Home.tsx` |

## 15. Verification

Use the repository Make targets rather than raw `go test` when sing-box tags
matter:

```bash
make vet
make test
make build
```

For real TUN/Helper behavior on Linux, use `make tun-e2e` in a suitable
privileged environment. For desktop UI changes, build and test the isolated
Preview app with `make preview-app`; do not use the user's official Linker.app
or real `~/Library/Application Support/linker` profile for destructive tests.

Useful read-only local checks:

```bash
linker --json status
linker --json helper status
linker --json helper status --label dev.linker.helper.preview
launchctl print system/dev.linker.helper
launchctl print system/dev.linker.helper.preview
```

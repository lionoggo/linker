# Linker for iOS: research and plan (LNK-58, phase 0)

Status: approved 2026-12-02. Phase 1a (the Go side, shared with Android) is merged: see §3.6. The phase 1b skeleton is in `ios/` (ios/README.md). It is an XcodeGen project with the app and the Packet Tunnel; it builds for the simulator, unsigned, on macOS CI. In the simulator the core runs in the app (`NewInProcessManager`) with a local proxy. Running the tunnel on a device waits for the developer account and an iPhone. Nothing App Store related is done until the owner decides on distribution and licensing.

The goal is a Linker iOS app that holds its own against Surge iOS. It reuses the Go code that already runs the desktop app: profiles, subscriptions, node parsing, the compiler and the embedded sing-box core. The UI and the system integration are new: SwiftUI plus a Network Extension.

## 1. What we are matching

### 1.1 Surge iOS (Surge 6, iOS 17+)

| Area | Surge iOS | Linker plan |
|---|---|---|
| Home | Customizable cards and a slide-to-start switch. Outbound mode: Direct / Global / By Rule | Home: one Connect switch, the mode (Rule / Global / Direct), the current line and its latency, and live speed |
| Policy groups | Groups in swipeable categories; pick a member; test latency | Lines (simple: main group plus "Auto, fastest") and Policy groups (advanced) |
| Requests | Recent Requests with a filter bar, site icons, status tags, and a Notes tab with the failure reason | Requests: recent and active connections, with the matched rule, the policy chain and the bytes; "Add rule for this host" |
| Modules | Profile patches: local, or installed from a URL; enabled per device | Linker already has modules (`docs/modules.md`). Show the list and on/off switches in v0.2 |
| Shortcuts / widgets | App Intents (start, stop, profile, CLI command); a widget with start/stop and mode; an iOS 18 Control Center toggle; `surge:///start\|stop\|toggle` | App Intents and a Control Center toggle in v0.2; a home-screen widget in v0.2; `linker://` links reuse `internal/quickaction` |
| Network scope | `include-all-networks`, `include-local-networks`, `include-apns`, `include-cellular-services`, `exclude-simple-hostnames`, `skip-proxy`; SSID settings that suspend the tunnel per network | NETunnelProviderProtocol flags in Settings (v0.2). Per-network behaviour comes from Linker's existing network policies (`internal/profile/network.go`), not from a second mechanism |
| On-Demand | The docs describe SSID suspend, not NEOnDemandRule | "Always on" plus simple on-demand rules (connect on cellular and untrusted Wi-Fi, disconnect on trusted SSIDs) in v0.2 |
| Mac sync | Profiles in iCloud Drive that reload on change; managed profiles; per-platform keys; Ponte | v0.3: profile sync through an iCloud Drive folder, plus "control my Mac's Linker" over the existing HTTP API |

The exact Surge iOS tab layout and its latency drawing are not documented; check screenshots before final UI design. Sources: manual.nssurge.com (profile/general, module, url-scheme, managed-profile, subnet-settings), kb.nssurge.com (remote-management, ponte, ios-fus), and the App Store listing.

### 1.2 sing-box for Apple (how the official client runs the core)

- **Targets.** iOS app, Packet Tunnel `Extension`, shared `Library`, SwiftUI `ApplicationLibrary`, Intents and Widget extensions.
- **What the extension does.** `startTunnel` calls `LibboxSetup` with paths in the App Group container, then starts a command server. That server calls `startOrReloadService(configContent)`.
- **How the tun fd is obtained.**
  1. Go calls back `PlatformInterface.OpenTun(options)`.
  2. Swift builds and applies `NEPacketTunnelNetworkSettings` from those options.
  3. Swift returns the utun fd. It first tries `packetFlow.value(forKeyPath: "socket.fileDescriptor")`; failing that, it scans fds for the `com.apple.net.utun_control` socket, as wireguard-apple does.
- **App ↔ extension.** gRPC (since 1.13) over `<App Group>/command.sock`: status, logs, groups, connections, select, URL test and Clash mode. Settings live in a SQLite database in the App Group.
- **Memory.**
  - The OOM killer is always on for iOS.
  - `debug.SetMemoryLimit(50 MiB)` with GC percent 50.
  - Every non-macOS target is built with `with_low_memory`.
  - Geosite and GeoIP give way to rule sets.
- **Build.** The SagerNet gomobile fork: `gomobile bind -target ios,iossimulator,... -iosversion=15.0 -tags ...`, which produces `Libbox.xcframework`. Upstream gomobile also emits xcframeworks for `ios,iossimulator,macos,maccatalyst`.
- **gomobile limits.** Exported APIs may use only signed integers, floats, strings, bools, `[]byte`, interfaces, and structs of those. Slices, maps and channels are not allowed, which is why libbox uses iterator interfaces. A panic that crosses the boundary kills the process.
- **Distribution.**
  - Packet Tunnel is a self-serve capability for any paid developer account.
  - App Review Guideline 5.4 says VPN apps must come from developers enrolled as an organization.
  - The App Store in mainland China does not list VPN apps.

## 2. What we can reuse

All of these packages already cross-compile for `GOOS=ios GOARCH=arm64` with the release tags; I checked on `main`. Some code still needs changing at runtime, as the table shows.

| Package | On iOS | Notes |
|---|---|---|
| `internal/node` | as is | Share links, base64 and Clash subscriptions |
| `internal/profile` | as is | Profile YAML, Clash and Surge import, network policies, modules |
| `internal/compile` | small change | New `Options.Platform = "ios"`; see §3.4 |
| `internal/route` | as is | "Which rule, which line" explainer |
| `internal/ruleset` | as is | Rule set download and conversion; runs in the app, never in the extension |
| `internal/core/singbox` | as is | Runs in the extension. Needs one addition: a platform hook so the TUN inbound gets its fd from iOS (§3.3) |
| `internal/core/remote` | as is | The JSON-over-HTTP protocol the desktop app already uses to drive the core in the Linker Helper over a unix socket. The same split fits App ↔ Packet Tunnel |
| `internal/api` | as is | The contract between the Swift UI and Go (§3.2) |
| `internal/daemon` | needs gating | Runs in the app with `Core = remote.Client`, `SystemProxy = nil-op` and no helper, update or autostart. These paths call `exec` and would fail on iOS: `sysproxy`, `netinfo/current.go`, `netaudit`, `migration`, `tundns_darwin`, `update`. They need `//go:build darwin && !ios`, or a capability switch so the API reports them as unsupported (GOOS=ios also matches `_darwin.go` files) |
| `internal/sysproxy`, `internal/helper`, `autostart`, `update`, `appicon`, `traymenu`, `webui`, `mcp`, `cli` | not used | Replaced by the Network Extension, the App Store and SwiftUI |
| `web/src` | not reused as code | Reused for wording (`i18n.tsx`), page structure and the beginner/advanced split (`simple.ts`) |

Two Linker-specific facts shape the design:

1. **We cannot use stock libbox.** The compiler emits Linker's own outbound types, `linker-load-balance` and `linker-fallback`, which are registered in `internal/core/singbox/loadbalance.go:boxContext`. libbox builds its box with sing-box's stock registries, so it would reject them. We bind our own small package instead, copying the platform glue from libbox; sing-box is GPL like Linker. If the spike needs to move fast, `NoLinkerGroups` compiles both group types as url-test.
2. **The desktop app is already split into two processes.** The daemon runs in the user's process and drives a core in another process through `core/remote`. On iOS the app plays the daemon's part and the Packet Tunnel plays the Helper's, so the extension needs no new protocol.

## 3. Architecture

```
┌───────────────────────── Linker.app (SwiftUI) ──────────────────────────┐
│ Views ─ ViewModels ─ LinkerAPI.swift (typed client for internal/api)    │
│                          │  Mobile.call(method, path, body) in process  │
│ LinkerKit.xcframework ── mobile/linkerkit (Go)                          │
│   Manager: daemon.Service (profile, subscriptions, rule sets, compile, │
│            modules, route explain, request history) + daemon HTTP       │
│            handler called in memory, no socket and no port              │
│            Core = remote.Client ──────────────┐                         │
└──────────────────────────────────────────────┼─────────────────────────┘
          App Group container                   │ unix socket <group>/l.sock
          (profile, subscriptions, tunnel.json, │ (internal/core/remote)
           rule sets, cache.db, l.sock)         │
┌───────────── LinkerTunnel.appex (NEPacketTunnelProvider) ───────────────┐
│ PacketTunnelProvider.swift: settings, utun fd, path monitor, sleep/wake │
│ LinkerKit (same xcframework) ── Tunnel: core/singbox + remote.Handler   │
│   reads tunnel.json at start; no profile parsing, no daemon             │
└─────────────────────────────────────────────────────────────────────────┘
```

### 3.1 The gomobile boundary (shared with Android)

There is one Go package, `mobile/linkerkit`, for iOS and Android (LNK-61). It must not live under `internal/`, because gobind's generated package has to import it. On iOS one xcframework, `Linkerkit.xcframework`, is linked by both the app and the extension; Android binds the same package into an AAR. The exported surface is kept tiny, and structured values cross the boundary as JSON, so gomobile's type limits do not matter.

```go
// App side.
func NewManager(dir string, host Host) (*Manager, error)          // dir: App Group container (iOS) / filesDir (Android)
func (m *Manager) Call(method, path string, body []byte) (*Response, error) // the daemon HTTP API, in memory; not for streaming endpoints
func (m *Manager) Close() error                                    // saves state; the VPN keeps running
func (m *Manager) NetworkChanged()                                 // the app's network callback (NWPathMonitor / ConnectivityManager); Linker reads Host.NetworkJSON again. Phones never poll the interfaces (Android refuses apps netlink)

// Host is implemented by the app (Swift / Kotlin).
type Host interface {
    StartVPN() error     // iOS: NETunnelProviderManager; Android: VpnService.prepare, then start the service
    StopVPN() error
    NetworkJSON() string // netinfo.Snapshot JSON for network policies and SUBNET rules; "" when unknown
}

// VPN side.
func StartTunnel(dir string, p Platform) (*Tunnel, error) // reads tunnel.json, serves l.sock in dir
func (t *Tunnel) Reload() error
func (t *Tunnel) Sleep(); func (t *Tunnel) Wake(); func (t *Tunnel) Close() error
func UtunFileDescriptor() int32 // iOS fallback when the packet flow does not expose the fd; -1 elsewhere

// Platform is implemented by the VPN (Packet Tunnel / VpnService).
type Platform interface {
    OpenTun(optionsJSON string) (int32, error) // TunOptions JSON -> NEPacketTunnelNetworkSettings / VpnService.Builder -> fd
    ProtectsSockets() bool                     // Android true, iOS false
    Protect(fd int32) error                    // VpnService.protect
    StartDefaultInterfaceMonitor(l InterfaceListener) error // -> l.UpdateDefaultInterface(name, expensive, constrained)
    CloseDefaultInterfaceMonitor(l InterfaceListener) error
    IncludeAllNetworks() bool                  // iOS includeAllNetworks; Android false
    WiFiJSON() string                          // {"ssid", "bssid"} or ""
    FindsConnectionOwners() bool               // Android 10+ true, iOS false
    ConnectionOwnerJSON(ipProtocol int32, srcAddr string, srcPort int32, dstAddr string, dstPort int32) (string, error) // {"uid", "package_names"}
}
```

**Contract for both platforms**

- **One interface.** `Platform` is a single interface. Methods a platform does not need answer "no" or do nothing. gomobile hands Go a proxy for the declared interface only, so Go cannot type-assert a Swift or Kotlin object to a second, optional interface.
- **`TunOptions` JSON fields.** `mtu`, `inet4_address`, `inet6_address`, `auto_route`, `inet4_routes`, `inet6_routes`, `inet4_route_excludes`, `inet6_route_excludes`, `dns_servers`, `include_packages`, `exclude_packages`. The two package lists are Android-only. Empty route lists with `auto_route` mean the default route. These field names are stable; `TestTunOptionsJSON` guards them.
- **Shared directory.** `tunnel.json` is the compiled config, mode 0600. `l.sock` is the control socket (`internal/core/remote`), and its path must stay under about 104 bytes. `linker/` holds the daemon's home.
- **Process model.** The VPN may run in the app's process or in its own process (an iOS extension; an Android `:vpn` process). Either way the app drives it only through `l.sock`.
- **Platform values.** The daemon's `Config.Platform` and `compile.Options.Platform` are `ios` or `android`. Desktop integration is switched off by that capability (`compile.Mobile`), not by build tags, because `GOOS=android` also builds `_linux.go` files.
- **Android compile output.** For now Android compiles exactly like iOS: a TUN-only config, with PROCESS rules never matching. The Android side adds what differs, such as `package_name` rules and per-app VPN, in `internal/compile` behind `PlatformAndroid`.

### 3.2 App ↔ Go: reuse the daemon API, in process

The Swift UI calls `Manager.Call("GET", "/v1/status", nil)` and gets back the same JSON the desktop UI gets. Go serves each call by running the daemon's `http.Handler` on an in-memory request and recorder.

What this buys us:
- `internal/api` and `docs/api.md` become the Swift contract. A Swift `Codable` mirror is generated or hand-written from them.
- Every API feature the desktop has is available at once.
- No listening port, so there is nothing for other apps on the device to reach.

Event streams (traffic, connections) become polling while the app is in the foreground, at 1 s on Home and Requests. iOS suspends the app in the background, so nothing runs then.

### 3.3 App ↔ extension

- **Control.** `core/remote` over `<App Group>/l.sock`. The path must stay under 104 bytes; App Group paths are about 90, so the socket name is short. The calls it carries are start, select, test, totals, connections, closed connections, close, DNS query and fetch.
- **Start without the app.** Control Center, Shortcuts and On-Demand all start the tunnel with the app not running. So the app always writes the latest compiled config to `<App Group>/tunnel.json`, mode 0600. It does this on every profile change and on every line selection. The selected members are baked in through `compile.Options.Selected`, which the daemon already does. The extension starts from that file.
- **Reload.** The app writes `tunnel.json`, then calls `Start` over the socket, which already means "replace the running config". `NETunnelProviderSession.sendProviderMessage` is the backup path when the socket is not up yet.
- **Secrets.** `tunnel.json` contains node credentials. It stays in the App Group container under iOS Data Protection (`completeUntilFirstUserAuthentication`, so the tunnel can start after a reboot before unlock). It is never logged.

### 3.4 Compiler changes for iOS (`Options.Platform = "ios"`)

**Inbound**
- Emit only the `tun` inbound. Drop the `mixed` and `browser` inbounds, `TUNDNS`, and `strict_route`.
- Keep `auto_route`. The platform's `OpenTun` turns it into `includedRoutes`, the route excludes into `excludedRoutes`, and DNS into `dnsSettings` pointing at the tun address, which the core hijacks.

**Rules**
- Drop rules that need process info (`process_name`, `process_path`), and say so in a compile warning. iOS gives a Packet Tunnel no per-app attribution.

**Network scope and stack**
- Map `include-all-networks`, `exclude-local-networks`, `exclude-apns` and `exclude-cellular-services` (profile `ios:` keys, v0.2) to `NETunnelProviderProtocol`.
- Choose the TCP/IP `stack` by measurement (§3.5). sing-box 1.15 drops gVisor for its own lower-memory stack; we are on 1.14.6.

### 3.5 The extension memory budget (about 50 MiB)

Apple does not publish the limit. Developer forums report about 50 MB since iOS 15, and sing-box uses 50 MiB. When the extension goes over, iOS kills it silently and the VPN drops. We plan these countermeasures:

**Keep the extension small**
- The extension runs only `core/singbox` and `remote.Handler`.
- No daemon, no profile or subscription parsing, no rule set conversion, and no Clash API. `Options.Controller` stays empty, and stats come from the in-process tracker.

**Limit the Go runtime**
- Call `debug.SetMemoryLimit(45 MiB)` and `debug.SetGCPercent(50)` at start.
- Call `debug.FreeOSMemory()` on `sleep()` and after reload.
- Build with `with_low_memory`, as libbox does for iOS.

**Keep the data small**
- Rule sets are always local binary `.srs` files that the app downloads and converts (`RuleSetFiles`), never remote rule sets and never the geosite database. Large lists are warned about in the app.
- Cap the history of closed connections in the extension, for example at 500 entries. The app keeps the long history.

**Measure it**
- Phase 1 measures resident memory with Instruments on a device in three cases: idle, 1 000 concurrent connections, and a 5k-rule profile.
- The targets are under 25 MiB idle and under 40 MiB under load. If we miss them, we revisit the stack choice and the tags (WireGuard, QUIC).

### 3.6 What phase 1a built

| Piece | Where | Notes |
|---|---|---|
| iOS compile target | `internal/compile` (`Options.Platform = "ios"`) | Only the TUN inbound (no `strict_route`, no mixed or browser port, no DNS listener); no Clash API or `find_process`; PROCESS-NAME and PROCESS-PATH compile to a never-true condition, with a warning; the `system` resolver stays `local` instead of becoming DHCP. `TestCheckDefaultAndRichProfiles` checks the rich profile in all three modes through the embedded sing-box |
| Platform hook | `internal/core/singbox.NewWithPlatform` | The VPN's platform interface goes into the box context, so the TUN inbound asks the system for the interface |
| Daemon on phones | `internal/daemon` (`Config.Platform` `ios` / `android`, `Config.ReadNetwork`) | Enhanced mode always; no system proxy, Helper, update check, migration sources, network audit or app tracking; the network comes from the app; `Shutdown` leaves the VPN running; `features.platform` is `ios` or `android` in `/v1/status`. `Service.Background` starts the daemon's loops without the HTTP listener (`Run` uses it too) |
| Framework package | `mobile/linkerkit` (iOS and Android) | `Manager` (daemon in process, `vpnCore` drives the tunnel and rewrites `tunnel.json`, including line choices), `Tunnel` (core and control socket), platform glue modelled on sing-box's libbox, with Android's socket protect, connection owners and per-app lists |
| Build | `make ios-framework` (`scripts/ios-framework.sh`) | macOS with Xcode. Adds `golang.org/x/mobile` for the build only (its current version raises `golang.org/x/net` and others) and restores `go.mod` afterwards. `make vet` also builds `mobile/...` and the daemon for `GOOS=ios` and `GOOS=android` on every platform |

Tests run on Linux: `mobile/linkerkit` starts the daemon, starts the tunnel through a fake host (with a local proxy port in place of the utun), sends traffic through it, switches a line (live and in `tunnel.json`), stops, and checks that closing the app keeps the VPN.

Still to verify on a device in 1b: the utun fd and tunnel settings from `OpenTun`, the `local` DNS transport inside the extension, and memory.

## 4. Scope

### v0.1: first usable build (TestFlight)

1. **Onboarding and import**
   - A subscription URL, a share link, a QR code, the clipboard, or a file from Files or iCloud Drive (Clash YAML, base64 lists, Linker or Surge profiles).
   - An exported desktop profile or backup (`internal/backup`) also works.
2. **Connect switch.** It installs the VPN configuration on first use; iOS shows its own prompt.
3. **Mode.** Rule / Global / Direct.
4. **Lines**
   - Pick a line in the main group, or "Auto (fastest)".
   - Test latency, with the green, yellow and red latency colours the desktop uses.
   - Advanced: all policy groups.
5. **Subscriptions.** Update now; automatic update in the foreground and in `BGAppRefreshTask`; usage and expiry shown.
6. **Requests.** Recent and active connections: host, rule, policy chain, bytes, close. "Add rule for this host" offers Proxy / Direct / Reject.
7. **Rules.** Read-only list, plus the rules added from Requests.
8. **Settings.** Language (Chinese and English, the desktop wording), latency test URL, log level, export diagnostics, about and licenses (GPL notice and sources link).

### v0.2

- App Intents (Connect, Disconnect, Toggle, Set mode, Select line).
- iOS 18 Control Center toggle; home-screen and lock-screen widgets (status, line, mode).
- Always On and On-Demand (trusted SSIDs, cellular), plus Linker network policies.
- Network scope switches.
- Modules on/off and install from a URL.
- Rule editing.
- Data usage (`/v1/stats`).

### v0.3 and later

- Profile sync with the desktop:
  - Export to or import from an iCloud Drive folder.
  - Pair with the Mac app over the local network by QR code: the desktop shows a one-time code, and the phone pulls the profile through the existing API.
- Remote control of a desktop Linker from the phone, through the existing HTTP API plus a token.
- iPad layout.
- Share extension ("Import to Linker").
- Live Activity for connection status.
- A shared subscription cache so the extension can start with fresh nodes.

### Not planned on iOS

- Per-app rules (no attribution on iOS).
- The browser extension, MCP and the CLI.
- MitM and scripts.
- LAN gateway.

## 5. UI

Wording follows `web/src/i18n.tsx`: 首页 / 线路 / 请求 / 规则 / 订阅 / 策略组 / 配置文件 / 设置; 已连接 / 连接; 规则 / 全局 / 直连. The beginner/advanced split follows `web/src/simple.ts`: the main select group is "the line", and everything else sits under Advanced.

Tab bar (superseded by [design/ui-standard.md](design/ui-standard.md) §5.2: Home · Lines · Sites · Settings, Requests in Settings > Advanced): **首页 Home · 线路 Lines · 请求 Requests · 设置 Settings**

```
首页 Home                        线路 Lines
┌─────────────────────────┐      ┌─────────────────────────┐
│ Linker          ⚙︎       │      │ 线路            [测速]  │
│   ( ● 已连接  ⏻ )       │      │ ⚡ 自动（最快） 82 ms ✓ │
│  ↑ 12 KB/s  ↓ 1.3 MB/s  │      │ 🇭🇰 HK-01        64 ms  │
│ [ 规则 | 全局 | 直连 ]  │      │ 🇯🇵 JP-02       120 ms  │
│ 当前线路  🇭🇰 HK-01 64ms >│      │ 🇺🇸 US-03       210 ms  │
│ 订阅  Airport · 已用 32% │      │ ── 高级：策略组 ──      │
│ 最近请求  (top 5 hosts) │      │ Proxy · Streaming · AI  │
└─────────────────────────┘      └─────────────────────────┘
请求 Requests                     设置 Settings
┌─────────────────────────┐      ┌─────────────────────────┐
│ [全部|活动|失败] 🔍      │      │ 订阅 >    配置文件 >    │
│ api.openai.com  AI→US-03│      │ 规则 >    模块 (v0.2) > │
│   DOMAIN-SUFFIX · 12 KB │      │ 网络范围 / 按需连接 >   │
│ www.apple.com   直连    │      │ 语言 · 测速地址 · 日志  │
│ (tap: details, 为此添加规则)│  │ 导出诊断 · 关于 · 许可  │
└─────────────────────────┘      └─────────────────────────┘
```

## 6. Code layout and build

```
mobile/linkerkit/          Go: Manager, Tunnel, Platform glue (gomobile bind target); unit tests run on Linux CI
internal/compile           + Options.Platform "ios"
internal/daemon            + iOS gating (no sysproxy/helper/update/exec paths)
ios/
  project.yml              XcodeGen spec (no hand-merged .pbxproj)
  Linker/                  SwiftUI app
  LinkerTunnel/            NEPacketTunnelProvider
  LinkerShared/            Swift: API client, Codable types, App Group paths
  LinkerWidgets/           (v0.2) widgets, Control Center, App Intents
  Frameworks/              LinkerKit.xcframework (built, git-ignored)
Makefile                   ios-framework (gomobile bind), ios-build (xcodebuild, simulator, unsigned)
```

### Build

**Go framework**
- `make ios-framework` runs `gomobile bind -target ios,iossimulator -iosversion 17.0 -tags "$(IOS_TAGS)" -o ios/Frameworks/Linkerkit.xcframework ./mobile/linkerkit`. `IOS_TAGS` drops `with_clash_api` and `with_dhcp` and adds `with_low_memory`.
- Upstream gomobile is enough for iOS alone. It is pinned in `scripts/ios-framework.sh` and added to the module only during the build, not in `go.mod`. Move to the SagerNet fork only if we need its per-platform tags or tvOS.

**Minimum iOS version**
- iOS 17. Control Center controls need iOS 18 and are guarded with `if #available`.

**Xcode project**
- `xcodegen` generates the project.

### CI: a new `ios` job on a hosted Mac (`macos-15-intel` since 2026-12)

- It builds the xcframework.
- It runs `xcodebuild build` for the simulator with `CODE_SIGNING_ALLOWED=NO`.
- It runs Swift unit tests for `LinkerShared`.
- Go tests for `mobile/linkerkit` and the compiler's iOS output run in the existing Linux, macOS and Windows matrix. `TestCheckDefaultAndRichProfiles` gets an iOS variant.
- Signed archives and TestFlight upload come later, in `release.yml`: `xcodebuild archive` and `-exportArchive` with an App Store Connect API key from repository secrets. Until then, uploads are done by hand from the Mac.

## 7. Workflow and what the owner must provide

The Packet Tunnel cannot be tested in the iOS Simulator: Network Extension providers do not run there. The simulator is good for the UI and for the Go core running in process. Proxying through a real tunnel needs a real iPhone, or the macOS build of the same extension.

**Who does what**
1. Cloud (me) writes Go and Swift on branch `claude/ios-*`. Go is tested on Linux CI; Swift is compiled by the macOS CI job.
2. The Mac Codex agent pulls the branch, then runs `make ios-framework`, `xcodegen` and `xcodebuild` for the simulator, plus UI smoke screenshots. It then installs on the registered iPhone with automatic signing and reports logs and Instruments memory numbers back over myco.
3. The owner runs tests on the iPhone that need a person: the VPN permission prompt, Control Center, real networks.

**Needed from the owner**
1. **An Apple Developer Program account.** An Organization account is recommended: App Review Guideline 5.4 requires it for VPN apps on the App Store. An individual account works for development and internal TestFlight. We also need the Team ID, and the Mac's Xcode signed in to the account (or an App Store Connect API key for the Mac agent and CI).
2. **Bundle IDs.** Proposed:
   - `dev.linker.ios` (app)
   - `dev.linker.ios.tunnel` (Packet Tunnel)
   - `dev.linker.ios.widgets` (v0.2)
   - App Group `group.dev.linker.ios`

   These follow the desktop's `dev.linker.app`. The Network Extension (Packet Tunnel) and App Groups capabilities must be enabled on the IDs; Xcode can do this with automatic signing.
3. **A real iPhone.** iOS 17 or later, its UDID registered in the account, and available to plug into the Mac, or at least on the same Apple ID for TestFlight.
4. **Decisions.**
   - The App Store name (is "Linker" free?).
   - The storefronts. The mainland China App Store does not list VPN apps, so users need a non-China Apple ID; TestFlight has the same limitation.
   - Whether v0.1 ships through TestFlight only.

## 8. Phases and effort

| Phase | Work | Estimate |
|---|---|---|
| 0 | This plan | done |
| 1a | `mobile/linkerkit` with Manager and Tunnel; the compiler's iOS output; daemon gating; `make ios-framework`; Linux tests | done |
| 1b | Minimal Xcode project (XcodeGen): an app with one Connect button and a Packet Tunnel that loads `tunnel.json` and proxies. Simulator: the core in process with a local proxy, to prove config and proxying. iPhone: the real tunnel, and memory measured | 4–6 days, plus account setup |
| 2 | v0.1 UI: Home, Lines, Requests, Settings, import, subscriptions, rules view; zh/en | 3–4 weeks |
| 3 | TestFlight pipeline; beta fixes | 1 week |
| 4 | v0.2: intents, widgets, Control Center, On-Demand, modules, rule editing | 2–3 weeks |

## 9. Risks

| Risk | Impact | Mitigation |
|---|---|---|
| Extension memory limit (about 50 MiB) | The tunnel is killed silently | Measure in phase 1b; the memory limit and GC settings; local `.srs` rule sets only; slim extension; consider sing-box 1.15's new stack when we upgrade |
| App Review 5.4 / China storefront | Cannot ship on the App Store, or not to the main audience | Organization account; TestFlight first; document the non-China Apple ID requirement |
| GPL and App Store terms | Takedown complaint is possible in principle | sing-box's own GPL client is on the App Store; Linker owns its code; ship the source link and license in the app |
| Daemon assumes a desktop (exec, ports, helper) | Crashes or confusing errors on iOS | Build-tag gating plus a capability list in `/v1/status`; integration test with the iOS options |
| gomobile and Go 1.26 toolchain | Build breaks | Pin gomobile; CI job on macOS; the SagerNet fork as a fallback |
| No Packet Tunnel in the Simulator | Slow feedback | In-process core mode for the UI; macOS target of the same extension for automated tunnel tests later |
| Background suspension | Stale subscriptions, no request history while away | `BGAppRefreshTask`; the extension keeps recent closed connections for the app to pull on launch |

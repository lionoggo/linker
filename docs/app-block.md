# Block an app when Linker is off

Some apps should never reach the internet without Linker in between: when Linker is not running, quits or crashes, they should get no network at all, not a direct connection that shows the real IP. "Block when Linker is off" does that, one app at a time. It is off by default and is not offered for Linker itself.

Status: **Windows** (amd64 and arm64), in proxy and enhanced mode. **macOS** is planned (below). Linux and the phones are not planned.

## What a blocked app can reach

| When | The app may reach |
|---|---|
| Always: before Linker starts, after it quits or crashes, after Linker was removed with the block still set | **loopback** (127.0.0.1, ::1) and **the local network**; nothing else |
| Also, while Linker runs in enhanced mode | everything, **through Linker's TUN only** |

- The local network is 10/8, 172.16/12, 192.168/16, 169.254/16, 224/4, 255.255.255.255, fc00::/7, fe80::/10 and ff00::/8, so printers, NAS, casting and local dev servers keep working. A private range that a corporate VPN routes stays reachable too.
- **System proxy mode** needs nothing more: an app that uses the system proxy talks to Linker on loopback. When Linker is off the port is closed, so the app has no network. An app that ignores the system proxy has no network even while Linker runs: turn on enhanced mode for it.
- **Enhanced mode** lets the app through Linker's TUN while Linker runs. That permission ends when Linker's process ends, crash included.
- **DNS** through the system resolver is made by a system service, not the app, so a name can still be looked up; the app cannot connect. Apps with their own DNS (DoH, UDP to 8.8.8.8) are blocked like any other traffic.
- Other apps are never touched.

Inside Linker, a blocked app's rules apply as usual (a rule may still send some sites direct: that is the person's choice, not a fallback). Two combinations are refused, because they would leave the app with a direct path:

- An app whose own route is **Direct** can't be blocked, and a blocked app can't be set to Direct (`invalid`; turn the block off first).
- In **Direct mode** Linker refuses blocked apps' connections, except to the local network.

## Using it

Turn the block on or off with the CLI, the API (`docs/api.md`) or an agent; this fork's app has no Apps page and no button for it. Windows asks for administrator rights for each change, unless Linker runs in enhanced mode (then it already runs as administrator).

The block covers the app's **install folder**: every `.exe` in it, up to four folders deep (at most 200). For an app that installs each version in a folder of its own (`Discord\app-1.0.9\Discord.exe`), that is the folder above it (`Discord\`), so an update's new folder is covered too. Linker looks at the folders at start and every two minutes. When an update added programs, Linker in enhanced mode blocks them by itself; otherwise `linker appblock status` says so and `linker appblock sync` confirms, which asks for administrator rights.

CLI (each change takes `--dry-run`):

```bash
linker app block --name Discord
linker app unblock --name Discord
linker appblock status
linker appblock sync     # after an app update, when status says so
linker appblock clear    # every app, and filters left from an older profile
```

The blocked apps are kept in the profile (`app_block`, [profile.md](profile.md)); the filters themselves are kept by Windows, so they hold from boot, before Linker or any app starts. A profile restored on another computer lists the apps but sets no filters until `linker appblock sync` confirms.

A command-line daemon (`linker daemon run`) can change the filters only when it runs as administrator; otherwise it says so.

## Removing Linker

The uninstaller (`Linker.exe --uninstall`, the entry in Windows Settings) removes the filters; it asks for administrator rights when needed. If Windows does not allow it, or Linker's folder was deleted by hand, the apps stay blocked. Then, in an administrator terminal:

```bash
"C:\Users\<you>\AppData\Local\Programs\Linker\Linker.exe" --app-block-clear
```

or reinstall Linker and turn the block off.

## How it works on Windows

Linker keeps its own WFP (Windows Filtering Platform) provider and sublayer, with fixed GUIDs (the preview app has its own). For each blocked executable (`FWPM_CONDITION_ALE_APP_ID` EQUAL; the app ID comes from the long path, never an 8.3 short path) there are **persistent** filters at ALE_AUTH_CONNECT and ALE_AUTH_RECV_ACCEPT, IPv4 and IPv6:

1. block everything (weight 1);
2. permit loopback (`FWP_CONDITION_FLAG_IS_LOOPBACK`; weight 10);
3. permit the local network by remote address (weight 10).

Persistent filters are loaded by the filtering engine at boot. Each change deletes every object in Linker's sublayer and adds the new set in one transaction; the provider's data records the executables, so Linker can read back what is blocked.

In enhanced mode Linker adds a **dynamic** permit (weight 12) for the same executables on the TUN interface (`IP_LOCAL_INTERFACE`, the interface named `Linker`) in a `FWPM_SESSION_FLAG_DYNAMIC` session: Windows deletes it when that session closes, so when Linker's process ends for any reason. The core dials from Linker's own process, which is never blocked.

A folder-prefix match (`FWP_MATCH_PREFIX` on ALE_APP_ID) would have covered new version folders with one filter, but on a test runner it matched only the exact app ID, so Linker lists the executables instead.

Changing filters needs administrator rights. Linker elevated (enhanced mode) changes them directly. Otherwise each change starts `Linker.exe --app-block-apply <request file>` through UAC: it reads the request Linker wrote in its home folder (absolute `.exe` paths only), sets the filters, writes nothing back and exits; its exit code says how it went. Without administrator rights, Linker goes by the list it last set (`appblock.json` in its home folder).

`go test ./internal/appblock` with `LINKER_WFP_TEST=1`, elevated, sets real filters (a separate test provider) for a throwaway copy of the test binary and checks that it can reach loopback and the LAN but not the internet, that another copy is unaffected, that the TUN permit opens and closes, and that clearing removes everything. CI runs it on the GitHub Windows runner.

## macOS (planned)

pf matches addresses and users, not apps, so macOS needs a Network Extension **content filter**: an `NEFilterDataProvider` system extension inside Linker.app (`dev.linker.app.filter`, preview `dev.linker.app.preview.filter`), with grade `.firewall`, so it coexists with LuLu, Little Snitch and MDM filters.

- **Provisioning** (one-time owner step): the app ID gets *Network Extensions* and *System Extension*; a new app ID for the extension gets *Network Extensions*; two Developer ID provisioning profiles are embedded. Entitlements: the app `com.apple.developer.system-extension.install` and `networkextension = [content-filter-provider-systemextension]`; the extension the same NE value and app-sandbox. A wrong entitlement stops the app from launching, so this needs a careful test on the Mac before a release.
- **Approval** happens once, the first time an app is blocked. Linker explains first; then the person turns on Linker under Network Extensions in System Settings (macOS 15+: General › Login Items & Extensions; 12–14: Privacy & Security › Allow) and allows "filter network content". Until then the switch says "Waiting for approval in System Settings" and nothing is blocked. The app must be in /Applications. After that the filter runs from boot, without the app.
- **Which apps.** Linker reads the code signature when an app is blocked: Team ID plus the signing identifier of the app and each helper in its bundle. The filter matches each flow's responsible app (`sourceAppAuditToken`), so WebKit and other delegated flows count for the app that caused them. (Team ID, signing ID) survives updates and moves; unsigned tools are matched by path, flagged when moved. The list lives in the filter configuration's `vendorConfiguration`.
- **Lease, fail-closed.** The daemon connects to the extension over XPC (peer checked by Team ID and signing ID) and every 2 s sends `{tun: up|down, lease: 6 s}`: "up" only when the core runs, the Helper reports the TUN and routes are in place, and the profile is not in Direct mode. The TUN path is open only while the lease holds; it closes at once when the connection drops, or after 6 s if Linker hangs or the Mac sleeps. At boot there is no lease.
- **Is a flow really in the TUN?** A prototype against the macOS 26.1 SDK showed that `localFlowEndpoint` may be nil when `handleNewFlow` runs and that flows carry no interface property, so the filter cannot always see which interface a flow leaves by. For blocked apps only, the filter asks for the first outbound bytes (peek); by then the local endpoint is filled in, and the flow is dropped unless it is the TUN address. Unblocked apps get `.allow()` at once, cached per process. That closes the data path; the TCP handshake still reaches the server, so the real IP can show up as a connection attempt. This is option (b), approved for blocked apps only. An app that binds a socket to en0 would otherwise skip the TUN routes.
- **Inert otherwise.** With no app blocked, Linker disables the filter configuration. The extension can only drop; it never redirects or reads data.
- **Removal.** macOS removes a deleted app's system extension, so the apps are online again.
- Size: about 2–3 weeks, mostly Apple plumbing and testing on macOS 12–26; approval can't be scripted (SIP), so each test round needs someone to click Allow.

## Not planned

- **Linux:** nftables `socket cgroupv2` per systemd scope would work for apps that run in an `app-*.scope` (Flatpak, GNOME/KDE launchers), but not for apps started other ways.
- **Android:** only the device-wide Always-on VPN with "Block connections without VPN" exists.
- **iOS:** nothing per app is possible.

<div align="center">
  <img src="cmd/linker-app/build/icon-256.png" width="112" alt="Linker app icon" />
  <h1>Linker</h1>
  <p><strong>Your network, with clear control.</strong></p>
  <p>A proxy client for people and agents. Desktop app · CLI · Local API · MCP</p>
  <p><strong>English</strong> · <a href="README.zh-CN.md">简体中文</a> · <a href="README.zh-TW.md">繁體中文</a></p>
  <p>
    <a href="https://github.com/chenhg5/linker/releases/latest"><img src="https://img.shields.io/github/v/release/chenhg5/linker?style=flat-square&color=7891ad" alt="Latest release" /></a>
    <a href="https://github.com/chenhg5/linker/actions/workflows/ci.yml"><img src="https://github.com/chenhg5/linker/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--or--later-7891ad?style=flat-square" alt="License: GPL-3.0-or-later" /></a>
    <a href="https://t.me/+drzztMGCujJkYjY1"><img src="https://img.shields.io/badge/Telegram-group-26a5e4?style=flat-square&logo=telegram&logoColor=white" alt="Telegram group" /></a>
    <a href="https://linux.do"><img src="https://img.shields.io/badge/LINUX-DO-ffb003?style=flat-square&labelColor=3f3f46" alt="LINUX DO" /></a>
  </p>
  <p><a href="https://trendshift.io/repositories/394552?utm_source=trendshift-badge&amp;utm_medium=badge&amp;utm_campaign=badge-trendshift-394552" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/trendshift/repositories/394552/daily?language=Go" alt="chenhg5%2Flinker | Trendshift" width="250" height="55"/></a></p>
  <p><a href="https://github.com/chenhg5/linker/releases/latest">Download</a> · <a href="#quick-start">Quick start</a> · <a href="docs/agent-setup.md">Connect your agent</a> · <a href="#documentation">Documentation</a> · <a href="https://t.me/+drzztMGCujJkYjY1">Telegram group</a></p>
</div>

---

<p align="center">
  <img src="docs/assets/linker-hero-en.webp" width="1000" alt="Linker on the desktop and on iPhone: the desktop home with live traffic, the selected route, network health and app connections, beside the iPhone home and data usage screens." />
  <br />
  <sub>Linker home · demo data</sub>
</p>

Linker brings desktop controls and agent automation to the same proxy engine. See where traffic goes, choose routes for apps and sites, and inspect the result through a readable YAML profile, a JSON CLI or a local API. It is built on the [sing-box](https://sing-box.sagernet.org/) core, in the spirit of Surge.

**Desktop:** macOS, Windows and Linux, in English, Simplified Chinese or Traditional Chinese (following the system, or chosen in Settings). **Command line:** macOS, Windows and Linux. The features below describe `main`; check the [release notes](CHANGELOG.md) for what ships in each version.

## Why Linker

| | What you can do |
| --- | --- |
| **See your network** | View live traffic and app connections, check network health, explain which rule and node a request uses, and read the core's and Linker's log (secrets masked) on the Logs page. |
| **Choose how traffic travels** | Route apps and sites through a specific node, a country, the fastest line, DIRECT or REJECT. Use Rule, Global or Direct mode. For direct by default with only chosen apps on a line, use Rule mode with `MATCH,DIRECT` as the last rule. |
| **Use measured results** | Identify a node's actual exit country and city; choose automatic routes by real download speed rather than latency alone. |
| **Extra proxy ports** | Open more local ports ([listeners](docs/profile.md#listeners-and-sub-rules)), each with its own sub-rule table or line, for example one port per project or device. |
| **Gateway for LAN devices** | Phones, TVs and game consoles that set this computer as their gateway and DNS go through Linker, all their TCP and UDP ([gateway mode](docs/lan-devices.md#gateway-mode); enhanced mode, trusted networks only). |
| **Bring your own configuration** | Import share links, subscriptions (base64, Clash and sing-box JSON), Clash/mihomo configurations and Surge profiles (`.conf`) and modules (`.sgmodule`). Manage rule subscriptions and readable YAML profiles. |
| **Let an agent help** | Use the same engine through the CLI, local HTTP API, MCP server and installable skill, with structured output and dry-run support. Or ask the [built-in AI assistant](docs/assistant.md) with your own API key: it explains routes and suggests changes you apply. |
| **Separate browser profiles** | An optional Dia/Chromium extension pins an independent profile to a node and checks a website before opening it. |
| **Be a tailnet node** | Choose Built-in in Settings → Sharing → Tailscale and log in, then view devices and copy their addresses. Ordinary bidirectional access needs no inbound/outbound setup. Optional internet exits and subnet sharing live under this device's Network options. A `tailscale` profile block also supports Headscale and Taildrop through the CLI and API. No Tailscale app needed. |

On macOS, closing the window keeps Linker running in the menu bar. Quit and
Cmd+Q finish Linker's proxy and DNS recovery before termination. Failed
recovery cancels quitting and keeps the DNS provider alive for retry. See
[desktop controls](docs/tailscale-ui.md#closing-and-quitting).

**Protocols:** VLESS (REALITY / Vision), VMess, Shadowsocks (including 2022 and supported plugins), Trojan, Hysteria2, TUIC, SOCKS5 and HTTP(S). Transports include WebSocket, gRPC, HTTP/2 and HTTPUpgrade, with uTLS fingerprints. See the [profile reference](docs/profile.md) for configuration details and limitations.

## Download

This is a fork of [chenhg5/linker](https://github.com/chenhg5/linker). The packages below are upstream's releases, without this fork's additions; to run the fork, build it from this repository (`make app`, see **Development** below).

Get upstream's packages and `SHA256SUMS` from **[the latest release](https://github.com/chenhg5/linker/releases/latest)**.

To check that a download was built from this repository by its release workflow (from v0.7.0), run `gh attestation verify <file> --repo chenhg5/linker` with the [GitHub CLI](https://cli.github.com/).
It prints the commit and workflow run the file came from; an error means the file is not one Linker's release workflow built.

| Platform | Package | Getting started |
| --- | --- | --- |
| **macOS · Apple silicon & Intel** | `Linker_<version>_macos.dmg` | Open the disk image and drag Linker to Applications. Universal and per-chip ZIPs are also available. |
| **Windows · x64** | `Linker_<version>_windows_amd64.exe` | Open it: this is the desktop app. (The `.zip` files hold only the command-line tool.) It needs Microsoft WebView2, which Windows 11 and most Windows 10 machines have; Linker offers the download when it is missing. |
| **Windows · ARM64** | `Linker_<version>_windows_arm64.exe` | Use this build on ARM Windows devices; WebView2 is required. |
| **Linux · x64 / ARM64 (Debian, Ubuntu)** | `Linker_<version>_linux_<arch>.deb` | `sudo apt install ./Linker_<version>_linux_<arch>.deb`. Includes the `linker` CLI; updates come as new packages. |
| **Linux · x64 / ARM64 (Fedora)** | `Linker_<version>_linux_<arch>.rpm` | `sudo dnf install ./Linker_<version>_linux_<arch>.rpm`. Includes the `linker` CLI; updates come as new packages. Enhanced mode is not yet verified on Fedora (see below). |
| **Linux · x64 / ARM64 (any distribution)** | `Linker_<version>_linux_<arch>.AppImage` | `chmod +x` it and run it. Use the CLI archive for `linker` on your `PATH`. |
| **OpenWrt routers · arm64 / armv7 / x86-64** | `linker_<version>_openwrt_<arch>.ipk` (OpenWrt 24.10 and older) or `.apk` (25.12 and later) | `opkg install` or `apk add` it on the router: it proxies the whole LAN. See [Linker on OpenWrt](docs/openwrt.md). |
| **Android · phones and tablets (8.0 or newer)** | `Linker_<version>_android_arm64-v8a.apk` | Download it on the phone and open it to install (allow installs from your browser or file manager when asked). `_android_universal.apk` runs on any device. Linker runs as a VPN; newer APKs install over older ones and keep your lines. See [Linker for Android](android/README.md). |
| **iPhone and iPad** | TestFlight (beta) | Not on the App Store yet. Ask for a TestFlight invitation in the [Telegram group](https://t.me/+drzztMGCujJkYjY1). |
| **Linux server (no desktop) · x64 / ARM64** | `linker_<version>_linux_<arch>.tar.gz` | `sudo ./linker-linux-<arch> server install`: a systemd service you manage from a browser. See [Linker on a Linux server](docs/linux-server.md). |
| **CLI · macOS / Windows / Linux** | `linker_<version>_<os>_<arch>` archives | Extract the binary and put it on your `PATH`. It does not update with the app: when it is much older than the app, commands say so on stderr. |

The Linux app needs GTK 4 and WebKitGTK 6.0: Ubuntu 24.04, Debian 13, Fedora 39 or newer (`apt install libwebkitgtk-6.0-4`, `dnf install webkitgtk6.0`; the .deb and .rpm pull them in). On older systems, such as Ubuntu 22.04, use the CLI with `linker daemon run`; enhanced mode works there too. On Fedora the app and the system proxy are tested (the `.rpm` is installed and started in Fedora on every release), but enhanced mode is not yet verified with SELinux enforcing: if the Linker Helper does not start, `journalctl -u dev.linker.helper` and `sudo ausearch -m avc -ts recent` say why. Removing the `.deb` or `.rpm` also removes the Linker Helper service; upgrading keeps it. The system proxy is set on GNOME-family desktops and KDE Plasma; the tray icon shows where the desktop supports tray icons (KDE, Xfce, Cinnamon, Ubuntu's GNOME; plain GNOME needs the AppIndicator extension), and without one, closing the window quits Linker.

Some release builds use ad-hoc signing on macOS or are unsigned on Windows. Check the release details, verify the package checksum and review your operating system's security prompts before installing. Linker supplies the client software; you provide your own authorized nodes or subscriptions.

## Quick start

1. Open Linker. On first run a three-step guide walks you through it: import lines (migrating from Surge / Clash first when one is found, or a subscription or share link), check the line Linker picked with a speed test, then turn on the system proxy or enhanced mode with a connection check. Skip it at any time; **Settings → General → Getting started guide** opens it again.
2. To do it by hand: import a node link or subscription, choose a line, then enable the system proxy. Use **Rule** mode for per-app and per-site routing.
3. Open Rules to configure where traffic goes. Its compact table keeps rule types visible and its test bar stays above the list. Form and text editing are both directly available. New rules go before the final fallback; editing an existing condition keeps its position. Review the preview, then Save and apply. Open Requests to inspect the actual route and jump to its matched rule. Apps and Sites are no longer separate desktop pages.

On macOS, opening the app also links its bundled CLI into `~/.local/bin`. Keep the app running for the commands below; add that directory to `PATH` if needed. On other platforms, use the CLI archive. Without the desktop app, start the service with `linker daemon run` in a separate terminal.

```bash
linker status
linker node list
linker node test --group Proxy
linker route explain --host api.openai.com --process Cursor
linker conn list
```

To import and select your own line from the terminal:

```bash
# Replace the placeholders with your own authorized subscription and node name.
linker sub add --name my-subscription --url "https://your-subscription-url" --group Proxy
linker core start --system-proxy
linker group select --group Proxy --member "YOUR_NODE_NAME"
```

Keep subscription URLs, node credentials and API tokens private.

<details>
<summary><strong>Data directories and network modes</strong></summary>

| Platform | Default data directory |
| --- | --- |
| macOS | `~/Library/Application Support/linker` |
| Windows | `%AppData%\linker` |
| Linux | `~/.config/linker` |

Set `LINKER_HOME` or pass `--home` to use a different directory. The desktop app runs the daemon in-process; closing its window leaves it running. Quit from the menu bar or tray when you intend to stop it. If the app ends without quitting (a crash, or a kill), it is started again in the menu bar or tray, after it has run for at least a minute. It turns back on as it was. A system proxy left pointing at its port while it is off is turned off and recorded in the event log. Quitting from the menu or tray, signing out, an update and `kill` (SIGTERM) do not start it again. A force quit counts as a crash; quit from the menu or tray to stop Linker. Opened at login, it starts silently in the menu bar or tray (Settings, **Start silently at login**). **Free the window when closed** (Settings) makes closing the window give back the memory its page uses, about 300 MB, leaving only the tray icon and the proxy; the window is built again when you open it. The menu-bar (tray) menu also switches the outbound mode, the system proxy and enhanced mode, lists every policy group with the line it uses (pick one in a select group; an automatic group shows its members' latency), shows the speed, and copies a terminal proxy command. Its **Apps & Sites** submenu changes the line of each app, kind of site, site or rule list that has one of its own: up to ten rows, apps used in the last ten minutes first, then **More…** to open the Requests or Rules page. On macOS it starts with **Current App**, the app in front (one Linker has seen use the network), even when that app has no line of its own; macOS tells Linker which app is in front without asking for any permission. On Windows, right-clicking Linker's taskbar icon (or its pinned icon) shows a jump list with the same everyday commands: Rule, Global and Direct mode, Open Linker and Quit Linker; see [Windows jump list](docs/windows-build.md#taskbar-jump-list).

The system proxy covers apps that honor it (on Linux, Linker sets it on GNOME-family desktops and KDE Plasma; elsewhere set it by hand or use enhanced mode). On a Mac where only an administrator may change it, Linker says so and suggests enhanced mode, which needs no system proxy. The [macOS enhanced mode on main](docs/enhanced-mode.md) uses a virtual network interface (TUN) to route traffic from apps that ignore the system proxy; it installs a privileged helper and requires administrator approval. This is separate from the browser extension's profile routing.

Global shortcuts are optional and unbound by default. Set or clear them in **Settings › Desktop › Global shortcuts**; see [shortcuts and platform support](docs/hotkeys.md).

This fork does not update itself: it does not look for, offer or install upstream releases. Build and install a new version by hand; **Settings › General › Version** shows the one you run.

</details>

## For agents

Give your agent this prompt:

> Read https://raw.githubusercontent.com/chenhg5/linker/main/docs/agent-setup.md and follow the steps to connect to Linker. Run `linker status`, then tell me what you can help with.

Or connect directly:

```bash
linker skill install
claude mcp add linker -- linker mcp
```

Other MCP clients can run `linker mcp` as a stdio server. The [agent setup guide](docs/agent-setup.md) explains CLI discovery, skill installation and connection checks.

| Interface | Entry point |
| --- | --- |
| **Discover commands** | `linker schema` lists commands, flags and exit codes as JSON (`--brief` for an index, `--command "node test"` for one); `linker <noun> --help` lists a noun's verbs. |
| **Explain routing** | `linker route explain --host example.com` shows the matching rule and route. `linker route check` visits a few local sites (chosen by your rules: China, Russia or Iran), Google, YouTube, GitHub, ChatGPT and Claude through Linker as it runs and shows each one's latency, the rule the core really matched and the line it left through, with a hint where that looks wrong; only this computer's path through the proxy port ([what it sends](docs/privacy.md)). |
| **Share nodes** | `linker node share --name "HK 01"` prints a share link; `linker node export --format clash\|singbox\|links` exports nodes. Secrets are placeholders unless `--secrets`. |
| **Explain DNS** | `linker dns query --name example.com` shows which DNS server answers, what it answers and whether it is a fake IP. |
| **Edit rules** | `linker rule check --rule ...` validates a rule without saving it; `linker rule set --index N --rule ...` edits one in place; `linker rule types` lists types and policies. |
| **Inspect traffic** | `linker traffic show`, `linker performance show` (memory and CPU Linker itself uses, and how long core restarts take), `linker conn list`, `linker request list` (history of recent connections, open ones with their live speed; `--q 'github -chrome'` searches with every word, `-word` excludes, `--collapse` folds repeats into one row with ×N; the Requests page does the same and can be paused), `linker request apps` (the same summed by app: open connections, speed now and data, fastest first; the Requests page's **By app** view), `linker stats show` (data used per day and month, by app and line), `linker network show` (the network you are on and its policy) `linker event list`, and `linker log list` / `linker log tail` (the proxy core's and Linker's log, secrets masked). `linker diag export` saves a report for support with no secrets in it; `--profile 15` adds where Linker spends its time (for high CPU use or a hang). |
| **Check exits** | `linker node locate` measures exit country and city. |
| **Check services** | `linker node unlock --node "JP 01"` asks Netflix, Disney+, YouTube Premium, ChatGPT, Claude and Gemini through a line whether they work there, and in which region; see [Service checks](docs/service-checks.md). |
| **Preview changes** | State-changing commands support `--dry-run`; profile edits support revision checks. |
| **Local API** | See the [HTTP API reference](docs/api.md). Keep its credentials local. |

CLI output is JSON when stdout is not a terminal. Errors include a code, message, suggestion and retryability. Read current state before changing routes; do not expose subscriptions or credentials in agent logs.

## Browser Profile Launcher

The optional **[Dia / Chromium extension](browser-extension/README.md)** is a macOS prototype with its own local native bridge. It reuses Linker's existing CLI and authenticated browser entry; Linker does not need extension-specific business logic.

- Pin all proxied web traffic in one independent browser profile to one exact node, including manually opened sites.
- Search lines by name, country, city or subscription, with local favorites and recent choices.
- Open saved websites only after live route, exit and connection-quality checks pass.
- Optionally guard launcher-created tabs and attributable children, blocking new requests and closing those tabs on detected failures.
- Let local agents configure an explicitly opted-in profile through `linker-launcher guide` and its [Agent API instructions](browser-extension/docs/AGENT.md).

This is **best-effort session guarding, not a zero-leak firewall**. Manually opened tabs are not automatically guarded, and restored tabs after a full browser restart must be reopened through the launcher. See the extension documentation for detection delays, protocol coverage and other limits.

## Documentation

| Guide | Contents |
| --- | --- |
| [Agent setup](docs/agent-setup.md) | Connect a local agent to Linker. |
| [Profile reference](docs/profile.md) | Nodes, groups, routing rules and imports. |
| [Bind a DNS resolver to an outbound](docs/named-dns-resolver-guide.md) | Set up per-domain DNS with its own proxy group and verify it with local fixtures. |
| [Service checks](docs/service-checks.md) | Which lines work with Netflix, ChatGPT and other services, and in which region. |
| [Magpie](docs/magpie.md) | A proxy port of its own for Magpie, the gateway for AI accounts, and the line it uses. |
| [Modules](docs/modules.md) | Rule sets you turn on and off as a whole, including Surge `.sgmodule` files. |
| [HTTP API](docs/api.md) | Local automation contract. |
| [Enhanced mode](docs/enhanced-mode.md) | TUN, the privileged helper and its boundaries. |
| [Tailnet (built-in Tailscale)](docs/profile.md#tailnet) | Make Linker a node of a tailnet: peers, exit node, Taildrop, and the commands and tools for them. |
| [linker:// links](docs/links.md) | Switch modes, choose lines and open pages from Shortcuts, AppleScript, Raycast, Alfred or a script. |
| [Tunnel and route audit (macOS)](docs/network-audit.md) | Read-only routing/DNS observations, change records and recovery limits. |
| [Appearance](docs/appearance.md) | Light and dark, the accent colours, their contrast, and where the choice is kept. |
| [Overview page](docs/home.md) | Arrange the cards on Overview, and how to add a new card. |
| [Terminology](docs/terminology.md) | The words the app uses, in English, Simplified and Traditional Chinese. |
| [Browser extension](browser-extension/README.md) | Install, configure and test the launcher. |
| [Architecture guide](docs/architecture.md) | Current processes, control plane, core selection, Helper and data flows. |
| [Architecture](docs/research-architecture.md) | Design and engineering background. |
| [Changelog](CHANGELOG.md) | Release contents and compatibility notes. |

<details>
<summary><strong>Build, develop and publish</strong></summary>

Go 1.26+ is required for the CLI. Desktop builds also need the platform's native build tools; on macOS, install Xcode command line tools; on Linux, `apt install libgtk-4-dev libwebkitgtk-6.0-dev` (then `make linux-app`, and `make linux-package` for the .deb, and the .rpm when `rpmbuild` is installed: `apt install rpm`).

```bash
make build        # bin/linker, with the required sing-box feature tags
make vet
make test         # Go race tests
make preview-app  # isolated Linker Preview on macOS
```

`make app` builds `bin/Linker.app`. For development, prefer `make preview-app`: it has its own bundle ID, data directory, API port 9098, CLI `linker-preview` and login item. It can run beside the official app without replacing it or touching its profile. The macOS app is built with a private WebKit API for the [glass sidebar](docs/appearance.md#glass-sidebar-macos), which the Mac App Store does not allow; `MAC_APP_TAGS=` leaves it out.

For UI development, run `cd web && npm install`, start `linker daemon run` with an isolated `LINKER_HOME`, then use `LINKER_TOKEN=<token from daemon.json> npm run dev`. `make web` rebuilds the embedded UI. Never commit daemon tokens or real profiles.

Release tags trigger [the release workflow](.github/workflows/release.yml). Add release notes to `CHANGELOG.md` before tagging. Before publishing, it attests every file's build provenance (after signing and notarization); when that fails, nothing is published. [The Mac packaging script](scripts/mac-package.sh) creates the packages; Developer ID signing and notarization depend on the configured release secrets. See the workflow for the current signing setup. After publishing, the workflow downloads the packages on Linux, Windows and macOS and checks them ([scripts/verify-release.sh](scripts/verify-release.sh): checksums, attestations, versions, `.deb`, `.rpm` and AppImage contents, the `.rpm` installed in a Fedora container, Mac notarization), and its summary lists how long each job waited and ran ([scripts/release-jobs-report.sh](scripts/release-jobs-report.sh): a Mac job that never got a runner says so). When GitHub's Apple-silicon Macs are short, a hand-started run can set `mac_runner` to `github-intel` to build and check the Mac app on GitHub's Intel Macs instead (the same universal, arm64 and Intel packages), or to `self-hosted` to build and check the Mac app on a maintainer's Mac registered as a self-hosted runner with the label `linker-release` (only this workflow and the Mac prerelease below use that label; the job removes its temporary keychain afterwards). To check an existing release again, run the workflow by hand with `verify_only`; both scripts also run locally (`scripts/verify-release.sh vX.Y.Z`, `scripts/release-jobs-report.sh <run id>`). For a test build of the Mac app for one person, [the Mac prerelease workflow](.github/workflows/prerelease-mac.yml), started by hand, publishes a signed and notarized DMG as a GitHub prerelease from the branch it runs on; the app's updater never offers a prerelease. Name its tag after the next release, with a suffix (`v0.7.14-tailnet.1`): the app counts it as coming before that release, which is then offered to it as usual.

</details>

## Responsible use & risk notice

- **Lawful, authorized use only.** Use Linker only for legitimate network access, development and administration. Comply with applicable laws, network policies and service terms. Do not use it for illegal activities, unauthorized access, fraud, infringement or other abuse.
- **Understand the trust boundary.** Linker does not supply proxy services or endorse third-party providers. You choose the nodes, subscriptions and rules you use; their operators may observe traffic metadata or unencrypted content.
- **No absolute protection.** A proxy does not guarantee anonymity, privacy, security or access to any service. Routing mistakes, outages, DNS behavior and browser/OS limitations can affect the outcome. Enhanced mode changes system networking; the browser guardian has the limits described above.
- **Protect your data.** Keep credentials private, review configuration changes and back up important profiles. Switching routes or automatically closing guarded tabs can interrupt work and discard unsaved content.
- **Provided as is.** Linker is distributed without warranty, to the extent stated in its [GPL license](LICENSE). You remain responsible for how you configure and use it.

## License

[GPL-3.0-or-later](LICENSE). Linker embeds sing-box under GPL-3.0-or-later. It is an independent project and is not affiliated with or endorsed by sing-box or Surge.

### LAN devices

Use the **Devices** page to share the HTTP/SOCKS5 proxy with other devices,
name devices and choose routes that follow their known MAC across IP changes.
Unknown identities fall back to IP; private Wi-Fi MACs can rotate. See
[LAN proxy devices](docs/lan-devices.md) for setup and limitations.

### Configuration backups

Open Backup & restore in the sidebar to export a file, inspect changes before
importing, or roll back through the ten retained local recovery points.
Exports omit credentials by default; a full export can be encrypted with a
passphrase. See [Backup and restore](docs/backups.md)
for privacy, CLI usage and activation-state behavior.

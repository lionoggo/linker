# Changelog

## Unreleased

The built-in tailnet (profile `tailscale`) can now be driven from the API, the CLI and MCP tools, and its peers show up on the Devices page.

- **Tailnet API, CLI and MCP:** `GET`/`PUT /v1/tailscale`, `POST /v1/tailscale/login`, `POST /v1/tailscale/logout`, `PUT /v1/tailscale/exit-node`, `GET /v1/taildrop`, `POST /v1/taildrop/send` (the file's bytes as the request body), `POST /v1/taildrop/delete`, `POST /v1/taildrop/cancel`. CLI `linker tailscale status|set|login|logout|exit-node` and `linker taildrop list|send|delete|cancel`; MCP `tailscale_status`, `set_tailscale`, `tailscale_login`, `tailscale_logout`, `set_tailscale_exit_node`, `list_taildrop`, `send_taildrop`, `delete_taildrop`. A login key is read only from standard input (`--auth-key-stdin`) and is never accepted over MCP; `set --off` removes the block and keeps this computer's node identity, `logout` deletes it.
- **Tailnet peers on the Devices page:** every online peer is listed (`source: tailnet`), an offline one stays while it has a device rule, and a device route writes one rule for each of a peer's addresses. `route_site`, `route_app` and `device route` accept the tailnet's policy name.
- **Tunnel audit:** five findings about the built-in tailnet (`tailnet_state`, `tailnet_external_client`, `tailnet_exit_node`, `taildrop_pending`, `tailnet_inbound_protection`); with a built-in tailnet the general Tailscale-coexistence note is replaced.
- **Self-hosted relays given by host name:** in enhanced mode the Linker Helper resolves a relay's host name through the direct resolver and pins its own resolver to the core's DNS, so a DERP node the coordination server gives by name only (Headscale's embedded relay) is reached at its real address instead of a Fake IP.
- **Taildrop sends to a device reported offline:** a peer the coordination server reports as offline is no longer refused. Like `tailscale file cp`, Linker tries anyway and says so in the change's warnings; a real failure is reported as before. (The `taildrop.peer_offline` reason code is gone.)
- **Closed-window memory leak (macOS):** with the lightweight window on, a closed window could stay alive and its page kept asking for notifications; nothing answered, and each request (about 4 KB, some 14 000 a day) stayed in memory until Linker quit. Closing the window now ends its page, and a hidden page no longer asks.
- **Menu-bar memory leak (macOS):** the app no longer rebuilds its menu every second, which leaked memory for as long as it ran; a rebuild after a change now releases the old items. A failed or cancelled menu action also no longer leaves its check mark switched.
- **Sidebar in one level:** Overview (the home page, now titled as such), then Proxy (Lines, Rules, Devices), Activity (Requests, Data usage, Logs), Tools (Diagnostics, Tunnel audit, AI assistant) and Configuration (Profile, Backup & restore); nothing folds under Advanced any more. Settings sits at the bottom (⌘, / Ctrl+,) with the connection state, mode and speed; ⌘1…⌘7 open the pages from Overview to Logs in the order shown, so ⌘3 is now Rules and ⌘4 Devices (they were the other way round). The shortcuts do nothing while a dialog is open.
- **Page names in links:** `linker://open?page=overview` and `#overview` now open Overview (the home page); Diagnostics is `diagnostics`. Texts that said "the line chosen on Home" say "the current line".
- **Menu-bar menu lists every policy group:** up to 20 groups (was 4), automatic ones included with the line they use and their members' latency. The mode is one "Outbound Mode → Rule" row with the three modes in its submenu, and Turn Off Linker moved next to Quit, its consequence in the tooltip.
- **Rule editor redesigned:** the form sits on the left and a live preview on the right. Match is Website (paste a URL; Include subdomains), App (recently active apps one click away), Service (the category presets, no longer folded away) or Other (the remaining conditions by plain name, the raw type beside it). Goes is Proxy (each group shows the line it uses now), Direct or Block. The preview says the rule in words, with its text, position (Change picks another insertion point), any rule that covers it and the affected requests; the footer says what is missing or that the rule can be saved. Form/Text moved to the title bar, and the website field has the focus when the editor opens.
- **Notifications no longer cover a dialog's buttons:** while a dialog is open they show at the top of the window (beside a side panel, at the left) instead of the bottom right, where an Undo notification sat on top of the dialog's Save button.
- **Private ULA IPv6 while IPv6 is off:** the new `ipv6_allow_ula` profile field (off by default) keeps DNS strategy `prefer_ipv4` with `ipv6: false`, lets non-public IPv6 (ULA `fc00::/7`, link-local, loopback) resolve and follow rules, and removes public IPv6 answers (and public `ipv6hint` values) from every DNS transport while the public IPv6 reject rule stays. Public IPv6 entries in `dns.hosts` are ignored with a warning, Fake IPv6 is off and AAAA is asked at the direct resolver only (ULA answers are kept, anything else is empty; in global mode only `dns.policy`, `fake_ip_filter` and local names are asked), a name Linker looks up that has both a public IPv4 address and a ULA goes by its IPv4 address only, and enhanced mode refuses an older Linker Helper that cannot filter public IPv6. `ipv6: true` and old configs are unchanged. Settings: `GET`/`PUT`/`PATCH /v1/settings` `ipv6_allow_ula`, CLI `linker settings set --ipv6-allow-ula on|off`, MCP `set_settings`, and a desktop-only switch next to IPv6 in Settings → Advanced network.

**中文**

内置 tailnet（配置里的 `tailscale` 块）现在可以通过 API、命令行和 MCP 工具操作，它的设备也会出现在「设备」页。

- **tailnet 的 API、命令行与 MCP：** `GET`/`PUT /v1/tailscale`、`POST /v1/tailscale/login`、`POST /v1/tailscale/logout`、`PUT /v1/tailscale/exit-node`、`GET /v1/taildrop`、`POST /v1/taildrop/send`（请求体就是文件内容）、`POST /v1/taildrop/delete`、`POST /v1/taildrop/cancel`。命令行 `linker tailscale status|set|login|logout|exit-node` 与 `linker taildrop list|send|delete|cancel`；MCP `tailscale_status`、`set_tailscale`、`tailscale_login`、`tailscale_logout`、`set_tailscale_exit_node`、`list_taildrop`、`send_taildrop`、`delete_taildrop`。登录密钥只从标准输入读取（`--auth-key-stdin`），MCP 一律不接受；`set --off` 只移除配置块、保留本机节点身份，`logout` 才会删除身份。
- **「设备」页显示 tailnet 设备：** 所有在线设备都会列出（`source: tailnet`），离线设备只要有设备规则就保留；给某台设备设路由时，会为它的每个地址各写一条规则。`route_site`、`route_app`、`device route` 现在接受 tailnet 的策略名。
- **隧道体检：** 新增五项关于内置 tailnet 的检查（`tailnet_state`、`tailnet_external_client`、`tailnet_exit_node`、`taildrop_pending`、`tailnet_inbound_protection`）；有内置 tailnet 时，原来的 Tailscale 共存提示不再出现。
- **只给主机名的自建中继：** 增强模式下，Linker Helper 会用直连解析器解析中继的主机名，并把自身进程的解析器固定到内核的 DNS 入口，因此协调服务器只给主机名的 DERP 节点（Headscale 内嵌中继）会连到真实地址，而不是 Fake IP。
- **Taildrop 不再拒绝“报告离线”的设备：** 协调服务器报告离线的设备不再被拒绝。和 `tailscale file cp` 一样，Linker 会照常尝试，并在变更的警告里说明；真正发送失败仍按原样报错。（`taildrop.peer_offline` 这个原因代码已删除。）
- **侧边栏只有一层：** 「概览」（原首页，页面也显示这个标题），然后是代理（线路、规则、设备）、活动（请求、流量统计、日志）、工具（网络诊断、隧道体检、AI 助手）、配置（配置文件、配置备份），不再有折叠的「高级」。设置固定在底部（⌘, / Ctrl+,），旁边显示连接状态、模式和速度；⌘1…⌘7 按显示顺序打开概览到日志，因此 ⌘3 现在是规则、⌘4 是设备（原来正好相反）。对话框打开时快捷键不生效。
- **链接里的页面名：** `linker://open?page=overview` 和 `#overview` 现在打开概览（原首页）；网络诊断改为 `diagnostics`。原来「首页选的线路」「跟首页」等说法统一为「当前线路」。
- **关窗后内存持续上涨（macOS）：** 开着「关闭窗口时释放内存」时，关掉的窗口有时并没有释放，页面还在后台查询通知；这些请求没有应答，每个约 4 KB、一天约 1.4 万个，一直留在内存里直到退出 Linker。现在关窗时会结束页面，页面隐藏时也不再查询通知。
- **菜单栏列出全部策略组：** 最多 20 个（原来 4 个），自动组也在内，显示它正在用的线路和成员延迟。模式收成一行「出站模式 → 规则」，三种模式在子菜单里；「彻底关闭 Linker」挪到「退出」旁边，后果写在悬停提示里。
- **规则编辑器改版：** 左边填写、右边实时预览。「匹配」分为网站（可直接粘贴网址；可选包含子域名）、应用（最近有流量的应用点一下就填好）、服务分类（原来折叠的分类预设）和其他条件（其余条件写中文名，原始类型附在后面）。「走哪里」分为代理（策略组旁显示它当前用的线路）、直连、拦截。预览用一句话说明这条规则，并显示规则原文、位置（点「更改」换插入位置）、覆盖它的已有规则和受影响的请求；底栏说明还差什么或可以保存。「表单 / 文本」挪到标题栏；打开时光标直接在网站输入框里。
- **提示不再挡住对话框的按钮：** 对话框打开时，提示改显示在窗口顶部（侧边面板打开时在左上），不再出现在右下角盖住「保存」按钮（之前带「撤销」的提示会挡住它）。
- **关闭 IPv6 时允许内网 ULA IPv6：** 新增 `ipv6_allow_ula` 配置字段（默认关闭）。在 `ipv6: false` 下保持 DNS 策略 `prefer_ipv4`，让非公网 IPv6（ULA `fc00::/7`、链路本地、回环）可以正常解析并按规则转发，同时从所有 DNS transport 的响应中移除公网 IPv6 答案（以及公网 `ipv6hint`），公网 IPv6 拒绝规则保持不变。`dns.hosts` 中的公网 IPv6 会被忽略并给出警告，Fake IPv6 会关闭，AAAA 只问直连 DNS（保留 ULA 地址，其余回答为空；全局模式只查询 `dns.policy`、`fake_ip_filter` 和本地域名）；由 Linker 解析的域名同时有公网 IPv4 和 ULA 时，只按 IPv4 地址走规则；增强模式下旧版 Helper 因无法过滤公网 IPv6 会被拒绝。`ipv6: true` 和旧配置行为不变。设置接口 `GET`/`PUT`/`PATCH /v1/settings` 增加 `ipv6_allow_ula`，命令行 `linker settings set --ipv6-allow-ula on|off`，MCP `set_settings`，设置 → 高级网络里 IPv6 旁增加仅桌面端显示的开关。

## v0.3.15

**Downloads.** `Linker_v0.3.15_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.15_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.15_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.15_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.15_<os>_<arch>` archives hold the command-line tool alone, and the Linux ones can run Linker as a server (see below). `SHA256SUMS` lists checksums.

This release fixes Automatic (fastest) sending a site through a line that cannot reach it, and adds Linker as a headless Linux server managed from a browser.

- **Automatic notices lines that connect but never answer:** with many line types (Shadowsocks, VMess, VLESS, Trojan…) a connection "opens" as soon as the line's server accepts it, before the site is reached. Automatic now counts a connection that gets no reply after the app sends data, or no first byte of a secure connection within a few seconds, as a failure for that site. The site's next connection goes to other lines, and the site is checked again at once. The line stays in use for other sites; failures at three different sites take it out everywhere.
- **Sites keep the line that really works for them:** a site that a handshake check moved to a faster line is no longer pulled back to the line whose server merely answers fastest. Each `sslip.io`/`nip.io`-style name counts as its own site, long-lived connections and sites reached by IP address are checked too.
- **See which line is fastest for a site:** `linker group probe --group <group> --dest host:443` times a secure handshake with the site through every line of an automatic group, fastest first, and shows the line Automatic uses for it and why. Also `POST /v1/groups/probe` and the AI tool `probe_group`. With the log level at debug, the Logs page shows Automatic's choices, races, failures, checks and moves for each site (on this computer only).
- **Linux server with a web UI:** `sudo linker server install` runs Linker as a systemd service on a Linux server without a desktop (its own user, hardened, restarted on failure, started at boot), and you manage it in a browser at `http://<server>:9099/`. Installing asks for a web password and refuses without one; plain HTTP belongs on a trusted network, so for a server on the internet use `--web-addr 127.0.0.1:9099` behind an SSH tunnel or an HTTPS reverse proxy. Running install again upgrades in place; `linker server status` and `linker server uninstall [--purge]` do the rest. Desktop-only settings are hidden on a server. Tested on a real systemd machine for every change. See [Linux server](docs/linux-server.md).

**中文**

**下载。** `Linker_v0.3.15_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.15_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.15_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.15_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.15_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的可以把 Linker 装成服务器（见下文）。`SHA256SUMS` 是校验和。

这一版修复「自动（最快）」把网站交给连不上它的线路的问题，并新增 Linux 无界面服务端，用浏览器管理。

- **「自动」能发现连上了却没回应的线路：** 很多线路类型（Shadowsocks、VMess、VLESS、Trojan 等）只要线路服务器接受，连接就算「打开」，这时还没到达网站。现在应用发出数据后收不到回复、或安全连接几秒内收不到第一个字节，都算这条线对该网站失败：这个网站的下一个连接改走别的线路，并马上重新检测。这条线对其他网站照常使用；在三个不同网站都失败才会全局停用。
- **网站留在真正能用的线路上：** 网站经握手检测换到更快的线路后，不会再被拉回「服务器响应最快」的那条线。每个 `sslip.io`/`nip.io` 这类域名都算独立的网站，长连接和用 IP 访问的网站也会检测。
- **看某个网站走哪条线最快：** `linker group probe --group <分组> --dest host:443` 通过自动分组里的每条线路和网站做一次安全握手并计时，快的在前，并显示「自动」给它用的线路和原因。也有 `POST /v1/groups/probe` 和 AI 工具 `probe_group`。日志级别设为 debug 时，日志页会显示「自动」对每个网站的选线、竞速、失败、检测和换线（只保存在本机）。
- **Linux 服务端，网页管理：** `sudo linker server install` 把 Linker 装成没有桌面的 Linux 服务器上的 systemd 服务（独立用户、加固、出错自动重启、开机启动），在浏览器打开 `http://<服务器>:9099/` 管理。安装时要求设置网页密码，没有密码就不装；明文 HTTP 只适合可信网络，公网服务器请用 `--web-addr 127.0.0.1:9099` 配合 SSH 隧道或 HTTPS 反向代理。再次运行 install 即原地升级；`linker server status`、`linker server uninstall [--purge]` 查看和卸载。服务器上会隐藏只适用于桌面的设置。每次改动都在真实 systemd 机器上测试。见 [Linux 服务端](docs/linux-server.md)。

## v0.3.14

**Downloads.** `Linker_v0.3.14_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.14_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.14_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.14_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.14_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

This release makes Automatic (fastest) find a working, fast line from the first connection.

- **Automatic never starts on a line nobody tested:** right after Linker starts, Automatic uses the first line whose check succeeds instead of waiting for every line to be checked, and it never sends traffic through an untested line while a tested one works. Until one has answered, Home shows "Automatic" with no line named.
- **Up to four lines tried at once:** when a site is new, or its line is slow to connect or fails, Linker tries up to four lines a moment apart and uses the first that connects; a line that fails brings in the next one straight away. An app sees an error only when all four fail.
- **Each site finds its own fastest line:** for sites in use, Linker now and then compares the site's line with one other line, timing a secure handshake with that site through each, and keeps the faster. Over a few rounds every site settles on the line that is fastest for it, not the one that is fastest overall. At most two comparisons per site every five minutes, four at a time, none while you are not using the network; no app data is sent. The site sees these handshakes come from other lines' addresses. Diagnostics count how many sites moved, never which ones.

**中文**

**下载。** `Linker_v0.3.14_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.14_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.14_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.14_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.14_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

这一版让「自动（最快）」从第一个连接起就用上能连通、而且快的线路。

- **「自动」不再先用没测过的线路：** Linker 刚启动时，「自动」先用最早测通的线路，不再等所有线路测完；只要有测通的线路，就不会把流量交给没测过的线路。在有线路测通之前，主页显示「自动」但不写线路名。
- **最多同时试四条线路：** 访问新网站，或当前线路连得慢、连不上时，Linker 每隔一小会儿多试一条，最多四条，谁先连上就用谁；有一条失败就马上补下一条。四条都失败时应用才会看到错误。
- **每个网站找到自己最快的线路：** 对正在访问的网站，Linker 会不时拿它当前的线路和另一条线路比较，分别通过两条线路和这个网站做一次安全握手并计时，留下更快的那条。几轮之后，每个网站都会停在对它最快的线路上，而不是总体最快的那条。每个网站每五分钟最多比较两次，同时最多四个，不上网时不比较，也不发送任何应用数据。网站会看到这些握手来自其他线路的地址。诊断信息只统计有多少网站换了线路，不记录是哪些网站。

## v0.3.13

**Downloads.** `Linker_v0.3.13_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.13_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.13_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer); new in this release, `Linker_v0.3.13_linux_amd64.rpm` / `_arm64.rpm` are the same app packaged for Fedora. `linker_v0.3.13_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.13_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

This release adds subscription overrides, scheduled and WebDAV backups, a Logs page, service checks on the Lines page, an Automatic choice that stays fast for each site and a Linux package for Fedora. If you may go back to an older version, read the last two points first.

- **Subscription overrides:** keep your own changes apart from what a subscription or an imported Clash or Surge configuration brings, so they survive every update and import. An override can remove, change (such as SNI or a chain through another line, never passwords or the server) or add lines, change policy groups, and add or remove rules, for one subscription or for all. Manage them on the **Subscriptions** page ("Overrides" on each subscription, "Overrides for all subscriptions" above them): switch each on or off, reorder, edit by rules, lines, groups or as YAML. Saving always shows a preview of what changes first, with certificate checks turned off flagged as a security change, and the toast offers Undo. **Lines**, **Policy groups**, **Rules** and **Requests** tag what an override added, changed or removed. See [Overrides](docs/profile.md#overrides).
- **Overrides for scripts and AI tools:** `linker override list`, `set`, `enable`, `disable`, `move` and `remove`, and the MCP tools `list_overrides`, `preview_override`, `set_override` and the rest. Every change takes `--dry-run`, which shows lines added, removed and changed field by field, groups, rules and lines that lose their certificate checks. A change made after a preview can be tied to it (`expect_revision`), so it is refused if the profile changed in between; the app always does this, and `linker profile restore` takes `--expect-revision` for undo.
- **Import Clash Verge Rev overrides:** `linker override import-cvr --file Rules.yaml --dry-run`, the MCP tool `import_cvr_override`, or **Import from Clash Verge Rev** in the app turn a Clash Verge Rev override file (rules, proxies, groups or Merge) into one override, listing what could not come over. Scripts are refused: Linker does not run them.
- **One-click subscription import:** providers' "one-click import" buttons work with Linker. `linker://install-config?url=…&name=…` adds the subscription, or updates it when you already have that address. It always asks first, shows only the provider's domain, and warns when the address is plain `http`. Turn on **Open clash:// links** in Settings (off by default, desktop app only) to let Linker take the `clash://install-config` links most providers use; turning it off gives them back to the app that had them. See [Links](docs/links.md).
- **Scheduled backups:** Backup & restore can save a backup every 6 or 12 hours, daily or weekly (off until you turn it on), keep the newest 1 to 100 (default 7) apart from the recovery points saved before changes, and skip a run when nothing changed. A backup due while the computer slept runs soon after it wakes. After three failures in a row you get one notification. Also `linker autobackup show|set|run` and the MCP tools `get_auto_backup`, `set_auto_backup` and `run_auto_backup`. See [Backups](docs/backups.md).
- **Back up to WebDAV:** each scheduled backup (or **Upload now**) can also go to a WebDAV folder (`https`, or plain `http` only on this computer or your local network, with a warning). By default the upload leaves out passwords and subscription addresses; with **Include credentials** it holds everything and is always encrypted with your passphrase. Only this device's newest files are kept (default 30); other devices' files are never touched. **Restore from WebDAV…** lists every device's backups and opens the usual restore preview; a backup without credentials keeps this computer's password or key for a line that still goes to the same server. The WebDAV password and passphrase are kept in the macOS keychain, Windows' DPAPI or an encrypted file, never shown again, and forgotten when you point Linker at another server. Also `linker webdav show|set|test|upload|list|restore` and MCP tools.
- **Nodes restored without credentials:** a node restored from a backup without its password, UUID or key is now kept, marked `missing_credentials` in the profile, and blocked until you give them again. An older Linker drops that mark and refuses to load such a node: give the credentials before downgrading.
- **Logs:** a new **Logs** page (under Monitoring) shows the latest 2,000 lines from the proxy core and from Linker, with level, source and text filters, Pause and Copy; passwords, UUIDs, keys and subscription addresses are masked before a line is kept. Choose how much to keep there or with `linker settings set --log-level` (it applies at once, no reconnect). `linker log list` and `linker log tail` read it from the command line and MCP `get_logs` for AI tools. **Export report** (or `linker diag export`) saves a support report with versions, settings, the shape of your profile, recent events and logs, and no passwords, subscription addresses or tokens. In enhanced mode, the core's lines need an updated Linker Helper.
- **Which lines work with which services:** `linker node unlock` asks Netflix (full library or only its own titles), Disney+, YouTube Premium, ChatGPT, Claude and Gemini through your lines whether they work there, and in which region; `linker unlock list` shows the last results, and the AI tools `get_unlock` and `check_unlock` do the same. Checks run only when asked, spaced out so services do not block your lines, and results are reused for 6 hours. The list of services updates without a new Linker (`linker unlock update`); `--dry-run` previews a check and `linker unlock cancel` stops one. Desktop only. On the **Lines** page each line now shows tags such as "Netflix JP" or "Claude ✗", **Check services** checks the lines shown (up to 100), and the **Works with** filter keeps the lines that work with a service. In enhanced mode, checks need an updated Linker Helper. See [Service checks](docs/service-checks.md).
- **Rule sets and Geo data:** the Rules page has a **Rule sets and Geo data** card listing each rule list and GeoIP / GeoSite set your rules use, when it was updated, its size, the source's host and any error, with **Update** and **Update all**. Linker now downloads the GeoIP / GeoSite data itself and checks each download before using it; a bad download keeps the copy you had. New data replaces the old in place without cutting connections; only putting Linker's first copy of a set in use restarts the core, and the app asks before that. Also `linker ruleset list`, `linker ruleset update [--name …] [--dry-run]` and MCP `list_rule_sets`, `update_rule_sets`.
- **Silent start at login:** opened at login, the desktop app now starts in the menu bar or tray without its window (Settings, **Start silently at login**, on by default). If you already had **Open at login** on, Linker starts hidden from your next login; turn the new switch off to see the window as before. On a Linux desktop without tray icons the window still shows.
- **Free the window when closed:** with this switch on (Settings, off by default), closing the window gives back the memory its page uses, about 300 MB; the tray icon and the proxy keep running, and the window is built again when you open it.
- **Accent colours with more contrast:** in light mode the accent colours (mist, sage, mint and clay) are a little darker, so text on accent buttons and accent-coloured text and links reach WCAG AA contrast (4.5:1), also under the pointer, and the keyboard focus ring stands out more. The default is still mist; dark mode and mono look as before. See [Appearance](docs/appearance.md).
- **One accent colour for the app and the web page:** Linker now keeps the accent colour itself (Settings, **Accent colour**), so the desktop app and the LAN web UI use the same one, and a change shows in every open window within a couple of seconds. A colour picked earlier in a browser is handed to Linker the first time, unless Linker already has one. Also `linker settings set --accent sage` and the AI tool `set_settings`.
- **Separate SOCKS and HTTP ports:** Settings → **Advanced network** can open an extra port that speaks only SOCKS5 and one that speaks only HTTP, for programs that want one kind. The main port and the system proxy are unchanged. With **Allow devices on your network** on, these ports are open to the network too, without a password. A profile from before this works as it did.
- **IPv6 switch and enhanced-mode options:** Settings → **Advanced network** can turn IPv6 off (names resolve to IPv4 only; IPv6 connections are refused, never sent around the proxy) and set enhanced mode's network stack (mixed, system or gVisor), MTU and strict routing. Unset, everything works as before.
- **Fake IP filter:** Settings → **Advanced network** takes a list of names that keep their real address while Fake IP is on (enhanced mode), in Clash's syntax (`+.example.com` with its subdomains, `.example.com` subdomains only, `*.example.com`, `geosite:`, `rule-set:`). A Clash config's `dns.fake-ip-filter` comes over on import when you choose it.
- **Windows taskbar jump list:** right-click Linker's taskbar icon to switch to Rule, Global or Direct mode, open the window or quit, without opening the tray menu. The list is in the system's language and is refreshed at every start; the preview app keeps its own list. See [Windows builds](docs/windows-build.md#taskbar-jump-list).
- **Linux package for Fedora:** an `.rpm` for Fedora 39 or newer (`sudo dnf install ./Linker_v0.3.13_linux_amd64.rpm`), tested by installing and starting it in Fedora for every release. Enhanced mode is not yet verified with SELinux enforcing. Removing the `.deb` or `.rpm` now also removes the Linker Helper service that enhanced mode installs; upgrading keeps it.
- **Automatic (fastest) stays fast for each site:** apps and choices set to Automatic now pick the line that works best for each site they connect to, learned from real connections, instead of one line for everything. When the best line is slow to connect, a second line is tried at the same time and the first to answer is used. A line that fails for one site is avoided for that site at once; only failures on several different sites take it out for everything. A site keeps its line for a while so logins and sessions are not broken. Nothing to set up: the automatic groups Linker made are updated in place, and groups of your own keep their type. The first check after start tests every line. Statistics stay on this computer.
- **Surge import, more of it:** Surge VLESS policies over TCP with TLS or REALITY (including the Vision flow) now import, from full profiles and from policy lists; unsupported VLESS options are reported instead of changed. `include-all-proxies=1` and `=0` are accepted like `true` and `false`. Thanks @stevelee477.
- **Fixes:** the Apps page no longer fails to show when an app has open connections without a host name. Thanks @stevelee477.
- **Secrets kept out of public backups and listings (security fix):** a backup or export "without credentials" used to include SSH private keys and their passphrases, WireGuard private and pre-shared keys, ShadowTLS passwords, the lines an override adds and header values set by overrides. They are now left out, and restoring onto the same setup puts them back. Header values such as an `Authorization` token are also hidden (`***`) in the profile, node list, exports and MCP unless secrets are asked for. Public backups made by earlier versions still restore. A save that keeps a hidden password (`***`) is now refused when it would also send that line through another line or turn off its certificate checks; give the password again to do that.
- **Changes say what they touch:** every change answers `changed` (false when it was already in effect) and, for the profile, `changes`, the list of lines, groups, rules and settings it adds, removes or updates (names only, never secrets; the terminal shows `+ node us`, `~ setting mode`). `--dry-run` now works for `group select`, `core start`, `core stop`, `node speed`, `conn close` and `node export --output` too. Commands are safe to repeat: `node import` skips a line the profile already has, and `--if-exists` on `rule`, `group`, `node`, `sub`, `module` and `rulelist remove` turns "not found" into a no-op.
- **Secrets stay off the command line and out of private folders:** `sub add`, `module add` and `rulelist add` read the address from stdin (`--url -`) or a file (`--url-file`), so a subscription token does not show in `ps` or shell history. `node export --output`, `profile backup --file` and `diag export` refuse to write into `~/.ssh`, `~/.gnupg`, `~/.aws`, `~/.azure`, `~/.kube`, `~/.docker` and `~/.config/gcloud`.
- **The command line catches up with the app:** `linker settings set --browser-listen` and `--quick-links-trusted` (which can only take trust in `linker://` links back), on/off flags in short form (`--allow-lan`, `--no-allow-lan`), `linker node regions` (where each line exits, from earlier measurements) and `linker update download` (download and check an update without installing it). Security fix: an API client could mark `linker://` link kinds as trusted through the settings; trust is now given only in the app's own confirmation dialog.
- **Help and schema for people and agents:** command help starts with two or three real examples, and `linker --help` groups the commands by area. `linker profile show` and `linker profile backups` are new names for `profile get` and `profile list-backups`. `linker schema --brief`, `--noun sub` and `--command "node test"` return just the part asked for, with aliases, examples and a `schema_version`. Errors say `retryable: true` only when trying again later can help.
- **Before going back to an older Linker:** v0.3.12 and earlier do not know the new profile settings (overrides, the extra SOCKS and HTTP ports, the IPv6 and enhanced-mode options, the Fake IP filter): they ignore them, and drop them the next time they save the profile, for example when you change a rule there. From this version on, Linker keeps profile settings it does not know. An older Linker cannot load a node marked `missing_credentials`, which can stop it from loading the profile (see above). Older versions cannot read encrypted WebDAV backups, do not show scheduled backups, and ignore the log level and accent colour saved by this version.
- **Changes scripts may notice:** exit codes and error codes are unchanged, but `node import` of a line the profile already has now skips it (`changed: false`, exit 0) instead of adding a copy named `<name> 2`; errors that need you to act first (Linker not running, a stale profile revision, a busy port) now say `retryable: false`; `PATCH` / `PUT /v1/settings` refuses to add a trusted link kind; an export or backup path inside one of the folders above now fails with exit 2; an unknown `site route --category` is refused with exit 2 before reaching Linker; in `linker schema` the 12 on/off flags of `settings set` and `notification set` have type `on-off` (was `string`), `--url` of `sub add` and `rulelist add` is no longer marked required, and command help shows its examples before the flags. Every old flag form still works.

**中文**

**下载。** `Linker_v0.3.13_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.13_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.13_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）；这一版新增的 `Linker_v0.3.13_linux_amd64.rpm` / `_arm64.rpm` 是给 Fedora 用的同一个 App。`linker_v0.3.13_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.13_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

这一版新增订阅覆写、自动备份和 WebDAV 备份、日志页、线路页上的服务检测、按网站保持最快的「自动」，以及 Fedora 的 Linux 安装包。如果之后可能退回旧版本，请先看最后两条。

- **订阅覆写：** 把你自己的改动和订阅、导入的 Clash 或 Surge 配置分开保存，订阅更新、重新导入都不会冲掉。覆写可以删除、修改（比如 SNI、经由另一条线路的链式代理；密码和服务器不能改）或添加线路，调整策略组，在规则前后加规则或删掉规则，可以只作用于一个订阅，也可以作用于全部订阅。在 **订阅** 页管理（每个订阅上的「覆写」，以及上方的「所有订阅的覆写」）：逐条开关、调整顺序，按规则、线路、策略组编辑，或直接写 YAML。保存前一定先预览改了什么，关掉证书校验会作为「安全变更」标出来，保存后的提示里可以撤销。**线路**、**策略组**、**规则** 和 **请求** 页会标出哪些是覆写添加、修改或删除的。
- **脚本和 AI 工具也能管覆写：** `linker override list`、`set`、`enable`、`disable`、`move`、`remove`，以及 MCP 工具 `list_overrides`、`preview_override`、`set_override` 等。每个改动都支持 `--dry-run`，逐项列出新增、删除和按字段修改的线路、策略组、规则，以及会关掉证书校验的线路。预览后再应用的改动可以绑定那次预览（`expect_revision`），中间配置被改过就拒绝；App 始终这样做，`linker profile restore` 撤销时也支持 `--expect-revision`。
- **导入 Clash Verge Rev 的覆写：** 用 `linker override import-cvr --file Rules.yaml --dry-run`、MCP 工具 `import_cvr_override`，或 App 里的 **从 Clash Verge Rev 导入**，把一个 Clash Verge Rev 覆写文件（规则、节点、策略组或 Merge）变成一条覆写，并列出没能导入的部分。脚本类覆写会被拒绝：Linker 不运行脚本。
- **一键导入订阅：** 机场网站的「一键导入」按钮现在可以用 Linker。`linker://install-config?url=…&name=…` 会添加这个订阅；地址已经添加过的话就更新它。每次都会先询问，只显示机场的域名，地址是明文 `http` 时会提醒。在设置里打开 **接管 clash:// 链接**（默认关，仅桌面 App），多数机场用的 `clash://install-config` 链接也会交给 Linker；关掉后还给原来处理它的 App。
- **自动备份：** 配置备份页可以每 6 小时、12 小时、每天或每周自动备份一次（默认关，需要手动打开），保留最新的 1 到 100 份（默认 7 份），和改动前自动保存的恢复点分开计数；配置没变时跳过。电脑睡眠时错过的备份，醒来后很快补上。连续失败三次才通知一次。也可以用 `linker autobackup show|set|run` 和 MCP 工具 `get_auto_backup`、`set_auto_backup`、`run_auto_backup`。
- **备份到 WebDAV：** 每次自动备份（或点 **立即上传**）都可以同时传到 WebDAV 文件夹（必须是 `https`；明文 `http` 只允许本机或局域网地址，并会提醒）。默认上传的备份不含密码和订阅地址；勾选 **包含凭据** 时备份是完整的，并且一定用你的密码短语加密。只保留本设备最新的若干份（默认 30 份），其他设备的文件从不动。**从 WebDAV 恢复…** 列出所有设备的备份，进入熟悉的恢复预览；不含凭据的备份恢复时，仍连到同一台服务器的线路会沿用本机已有的密码或密钥。WebDAV 密码和密码短语存在 macOS 钥匙串、Windows DPAPI 或加密文件里，保存后不再显示，换了服务器地址就会被清掉。也可以用 `linker webdav show|set|test|upload|list|restore` 和对应的 MCP 工具。
- **恢复后缺凭据的节点：** 从不含凭据的备份恢复的节点现在会保留下来，在配置里标记为 `missing_credentials`，在重新填写密码、UUID 或密钥之前不会连接。旧版 Linker 不认识这个标记，会拒绝加载这样的节点；降级前请先补填凭据。
- **日志：** 新的 **日志** 页（在「监控」下）显示代理内核和 Linker 自己最近 2000 行日志，可以按级别、来源和文字筛选，也能暂停和复制；密码、UUID、密钥和订阅地址在写入前就已打码。记录级别可以在页面上选，也可以用 `linker settings set --log-level`，立即生效，不会断开连接。命令行用 `linker log list` 和 `linker log tail`，AI 工具用 MCP `get_logs`。**导出诊断**（或 `linker diag export`）会生成一份给客服看的报告：版本、设置、配置的大致结构、最近的事件和日志，不含密码、订阅地址和令牌。增强模式下要看到内核日志，需要先更新 Linker Helper。
- **哪些线路能用哪些服务：** `linker node unlock` 通过你的线路去问 Netflix（完整片库还是只有自制剧）、Disney+、YouTube Premium、ChatGPT、Claude 和 Gemini 能不能用、在哪个地区；`linker unlock list` 显示上次的结果，AI 工具 `get_unlock` 和 `check_unlock` 也一样。只在你要求时检测，请求会错开，避免线路被服务封掉，结果 6 小时内复用。服务列表无需更新 Linker 就能更新（`linker unlock update`）；`--dry-run` 预览一次检测，`linker unlock cancel` 停止检测。仅桌面版。**线路** 页上每条线路会显示「Netflix JP」「Claude ✗」这样的标签，**检测服务** 会检测当前显示的线路（最多 100 条），筛选里的 **可用服务** 只留下能用某个服务的线路。增强模式下检测需要先更新 Linker Helper。
- **规则集与 Geo 数据：** 规则页新增 **规则集与 Geo 数据** 卡片，列出规则用到的每个规则集和 GeoIP / GeoSite 数据：上次更新时间、大小、来源的域名和出错原因，可以逐个 **更新** 或 **全部更新**。GeoIP / GeoSite 数据现在由 Linker 自己下载，用之前先检查；下载坏了就继续用原来那份。新数据原地替换，不会断开连接；只有第一次启用 Linker 下载的某份数据时内核才会重启，App 会先问你。也可以用 `linker ruleset list`、`linker ruleset update [--name …] [--dry-run]` 和 MCP `list_rule_sets`、`update_rule_sets`。
- **登录时静默启动：** 登录时打开的桌面 App 现在只出现在菜单栏或托盘里，不弹出窗口（设置 → **登录时静默启动**，默认开）。原来开了 **开机启动** 的，下次登录起 Linker 会在后台启动；想像以前一样弹出窗口，关掉这个新开关即可。没有托盘图标的 Linux 桌面上仍会显示窗口。
- **关闭窗口时释放内存：** 打开这个开关（设置里，默认关）后，关闭窗口会释放页面占用的内存（约 300 MB），只留托盘图标和代理在运行，再打开时重新建立窗口。
- **主题色对比度更高：** 浅色模式下的主题色（雾蓝、鼠尾草绿、薄荷青、陶土）稍微加深，主题色按钮上的文字、主题色的文字和链接都达到 WCAG AA 对比度（4.5:1），鼠标悬停时也一样，键盘焦点框也更明显。默认仍是雾蓝；深色模式和“只要黑白”不变。
- **App 和网页共用一个主题色：** 主题色现在由 Linker 保存（设置 → **主题色**），桌面 App 和局域网网页用同一个，改了之后所有打开的窗口两秒左右就跟着变。以前在浏览器里选过的颜色，第一次会交给 Linker，除非 Linker 已经有了。也可以用 `linker settings set --accent sage` 和 AI 工具 `set_settings`。
- **单独的 SOCKS 和 HTTP 端口：** 设置 → **高级网络** 可以额外开一个只走 SOCKS5 的端口和一个只走 HTTP 的端口，给只认一种协议的程序用。主端口和系统代理不变。开启 **允许局域网设备连接** 时，这些端口也对局域网开放，且无需密码。以前的配置照常工作。
- **IPv6 开关和增强模式选项：** 设置 → **高级网络** 可以关闭 IPv6（域名只解析为 IPv4，IPv6 连接被拒绝，不会绕过代理），并设置增强模式的网络栈（混合、系统或 gVisor）、MTU 和严格路由。不设置时与以前一样。
- **Fake IP 过滤：** 设置 → **高级网络** 可以填写一份在开启 Fake IP（增强模式）时仍返回真实地址的域名列表，语法与 Clash 相同（`+.example.com` 含域名本身及子域名，`.example.com` 仅子域名，`*.example.com`、`geosite:`、`rule-set:`）。导入 Clash 配置时可以选择带上其中的 `dns.fake-ip-filter`。
- **Windows 任务栏跳转列表：** 右键点 Linker 的任务栏图标，就能切换到规则、全局或直连模式，打开窗口或退出，不用打开托盘菜单。列表跟随系统语言，每次启动时更新；预览版有自己的列表。
- **Fedora 安装包：** 新增适用于 Fedora 39 及更新版本的 `.rpm`（`sudo dnf install ./Linker_v0.3.13_linux_amd64.rpm`），每次发布都会在 Fedora 里实际安装并启动一遍。SELinux 强制模式下的增强模式还没验证过。卸载 `.deb` 或 `.rpm` 时，现在会一并移除增强模式装的 Linker Helper 服务；升级时保留。
- **「自动（选最快的）」按网站保持最快：** 设为自动的应用和选择，现在会根据真实连接的表现，为它连接的每个网站分别选最合适的线路，而不是所有网站共用一条。首选线路连得慢时，会同时尝试第二条，谁先连上用谁。某条线路对某个网站连不上，只对这个网站立即换线；要在好几个不同网站上都失败才会对所有网站停用。同一个网站会保持一段时间同一条线路，不打断登录和会话。无需设置：Linker 自己建的自动策略组会原地升级，你自己的策略组类型不变。启动后的第一次检测会测试所有线路。统计只保存在本机。
- **Surge 导入支持更多：** Surge 里基于 TCP、带 TLS 或 REALITY（含 Vision 流控）的 VLESS 策略现在可以导入，完整配置和策略列表都支持；不支持的 VLESS 选项会提示，而不是被改掉。`include-all-proxies=1` 和 `=0` 与 `true`、`false` 同样识别。感谢 @stevelee477。
- **修复：** 应用页在某个应用有没有主机名的连接时不再显示失败。感谢 @stevelee477。
- **公开备份和列表不再带出密钥（安全修复）：** 以前「不含凭据」的备份或导出仍会带上 SSH 私钥及其密码短语、WireGuard 私钥和预共享密钥、ShadowTLS 密码、覆写添加的线路，以及覆写里设置的请求头值。现在这些都会去掉，恢复到同一套配置时再补回来。`Authorization` 令牌这类请求头值，在配置、节点列表、导出和 MCP 里也会显示为 `***`，除非明确要求显示密钥。旧版本做的公开备份照样能恢复。保存时沿用隐藏的密码（`***`）的同时，如果要让这条线路改走另一条线路、或关掉它的证书校验，现在会被拒绝，需要重新填写密码。
- **改动会说清动了什么：** 每个改动都会返回 `changed`（本来就是这样时为 false）；改配置时还会返回 `changes`，列出新增、删除或修改的线路、策略组、规则和设置（只有名称，不含密钥；终端里显示为 `+ node us`、`~ setting mode`）。`group select`、`core start`、`core stop`、`node speed`、`conn close` 和 `node export --output` 现在也支持 `--dry-run`。命令可以放心重复执行：`node import` 会跳过配置里已有的线路；`rule`、`group`、`node`、`sub`、`module`、`rulelist` 的 `remove` 加上 `--if-exists` 后，找不到也不算出错。
- **密钥不进命令行，也不写进敏感目录：** `sub add`、`module add` 和 `rulelist add` 可以从标准输入（`--url -`）或文件（`--url-file`）读地址，订阅令牌不会出现在 `ps` 或 shell 历史里。`node export --output`、`profile backup --file` 和 `diag export` 不再往 `~/.ssh`、`~/.gnupg`、`~/.aws`、`~/.azure`、`~/.kube`、`~/.docker`、`~/.config/gcloud` 里写文件。
- **命令行补齐 App 的功能：** `linker settings set --browser-listen` 和 `--quick-links-trusted`（只能收回对 `linker://` 链接的信任），开关类参数支持简写（`--allow-lan`、`--no-allow-lan`），`linker node regions`（根据之前的测量显示每条线路的出口地区），`linker update download`（只下载并校验更新，不安装）。安全修复：以前 API 客户端可以通过设置把某类 `linker://` 链接设为信任；现在只能在 App 自己的确认对话框里给出信任。
- **帮助和 schema 对人和 agent 都更好用：** 命令帮助一开头就是两三个真实示例，`linker --help` 按用途分组。新增 `linker profile show` 和 `linker profile backups`，分别等同于 `profile get` 和 `profile list-backups`。`linker schema --brief`、`--noun sub`、`--command "node test"` 只返回需要的那一部分，并带上别名、示例和 `schema_version`。只有稍后重试确实可能成功时，错误才会标 `retryable: true`。
- **退回旧版 Linker 之前：** v0.3.12 及更早的版本不认识这一版新增的配置项（覆写、额外的 SOCKS 和 HTTP 端口、IPv6 和增强模式选项、Fake IP 过滤）：会忽略它们，并在下次保存配置时（比如在旧版里改了一条规则）把它们丢掉。从这一版起，Linker 会保留自己不认识的配置项。旧版无法加载标记了 `missing_credentials` 的节点，可能因此无法加载整个配置（见上文）。旧版读不了加密的 WebDAV 备份，看不到自动备份，也会忽略这一版保存的记录级别和主题色。
- **脚本可能注意到的变化：** 退出码和错误码不变，但：`node import` 遇到配置里已有的线路会跳过（`changed: false`，退出码 0），不再添加名为 `<名称> 2` 的副本；需要你先处理的错误（Linker 没运行、配置版本过期、端口被占用）现在标为 `retryable: false`；`PATCH` / `PUT /v1/settings` 不再接受新增信任的链接类型；导出或备份路径落在上面那些目录里时会失败，退出码 2；`site route --category` 填了未知取值会在发给 Linker 之前就以退出码 2 拒绝；`linker schema` 里 `settings set` 和 `notification set` 的 12 个开关参数类型变为 `on-off`（原来是 `string`），`sub add` 和 `rulelist add` 的 `--url` 不再标为必填，命令帮助改为先列示例再列参数。所有旧的参数写法仍然可用。

## v0.3.12

**Downloads.** `Linker_v0.3.12_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.12_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.12_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.12_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.12_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

This release makes Linker easier for AI agents to drive.

- **More for AI tools:** the MCP server can now switch router mode, read and check the profile, import a Clash config and cancel an update download, so everything the app does can also be done by an agent.
- **Small answers from big lists:** `linker node list` takes `--source` (`manual` or a subscription name), `--q` (part of a name) and `--limit`, and says how many lines matched; `linker status --brief` leaves out each group's member list. The AI tools take the same options, so an agent no longer reads thousands of lines to find one.
- **Clearer command-line mistakes:** a wrong value for a flag with fixed choices (such as `--mode turbo`) is refused at once with the allowed values and exit code 2, and `linker schema` lists those values. A mistyped global flag is reported as JSON too. Scripts that checked for exit code 5 after a bad `--mode` should check for 2.
- **Help everywhere:** `linker <noun> --help` and `linker help <noun> [verb]` list a group's commands, a noun with no verb says which verbs it has, and `linker --version` prints the version.
- **Router fixes:** the router's web sign-in limits how many tries run at once, and the Devices page no longer fails on unusual DHCP entries.

**中文**

**下载。** `Linker_v0.3.12_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.12_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.12_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.12_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.12_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

这一版让 AI agent 用 Linker 更顺手。

- **AI 工具能做的更多：** MCP 新增切换路由器模式、读取和检查配置、导入 Clash 配置、取消更新下载，App 里能做的事 agent 也都能做。
- **大列表也能只取一小段：** `linker node list` 支持 `--source`（`manual` 或订阅名）、`--q`（名称包含）和 `--limit`，并告诉你一共匹配了多少条；`linker status --brief` 不再列出每个策略组的全部成员。AI 工具支持同样的参数，agent 不用为了找一条线路读完几千条。
- **命令行出错更清楚：** 有固定取值的参数填错（比如 `--mode turbo`）会马上拒绝，列出可选值，退出码为 2；`linker schema` 里也列出这些取值。全局参数写错同样以 JSON 报错。以前在 `--mode` 填错时判断退出码 5 的脚本，请改为判断 2。
- **到处都有帮助：** `linker <名词> --help` 和 `linker help <名词> [动词]` 列出一组命令；只写名词不写动词时会提示有哪些动词；`linker --version` 显示版本。
- **路由器版修复：** 网页登录限制同时进行的尝试次数；设备页遇到不常见的 DHCP 记录不再出错。

## v0.3.11

**Downloads.** `Linker_v0.3.11_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.11_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.11_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). New: `linker_v0.3.11_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.11_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Current subscription:** the Lines page has a "Subscription" switch (All, Added by hand, or one subscription). With one chosen, picking a line and Automatic (fastest) use only that subscription's lines; rules and other policy groups don't change. The tray menu has the same switch, and so do the CLI (`linker sub use --name <name|manual|all>`) and the AI tools. If the line in use isn't in that subscription, Linker moves to its fastest tested line and says which. The choice is kept across restarts and imports.
- **Linker for routers (preview):** Linker now runs on OpenWrt 23.05/24.10 routers (arm64, armv7 and x86-64; 256 MB of memory or more recommended) and proxies every device on the LAN, with no setting on the devices. Devices can be left to connect directly by MAC address. Manage it from a browser on the LAN at `http://<router>:9099`, behind a password you set on the router (`linker web password`); the Devices page lists the router's DHCP clients. LAN DNS falls back to the router's usual upstream whenever Linker is not running. See `docs/openwrt.md`. This is a first version: tell us how it works on your router.
- **Large rule lists use far less memory:** converted rule lists are stored in sing-box's compact binary format. A 108,000-rule list starts with about 8 MB of allocations instead of about 300 MB, on every computer as well as on routers.

**中文**

**下载。** `Linker_v0.3.11_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.11_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.11_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。新增：`linker_v0.3.11_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.11_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **当前订阅：** 线路页新增「订阅」切换（全部、手动添加，或某一个订阅）。选中某个订阅后，选线路和「自动（选最快的）」只在这个订阅的线路里选，规则和其他策略组不变。托盘菜单、命令行（`linker sub use --name <名称|manual|all>`）和 AI 工具也能切换。正在用的线路不在这个订阅里时，会换到测过的最快线路并告诉你换到了哪条。选择在重启和导入后保留。
- **路由器版（预览）：** Linker 可以装在 OpenWrt 23.05/24.10 路由器上（arm64、armv7、x86-64，建议 256MB 以上内存），给局域网里所有设备代理，设备上不用做任何设置；可以按 MAC 地址让某些设备直连。在局域网里用浏览器打开 `http://<路由器地址>:9099` 管理，密码在路由器上用 `linker web password` 设置；设备页会列出路由器 DHCP 分配过地址的设备。Linker 不在运行时，局域网 DNS 会自动回到路由器原来的上游。说明见 `docs/openwrt.md`。这是第一版，欢迎反馈在你的路由器上用得怎么样。
- **大规则列表省内存：** 转换后的规则列表改存成 sing-box 的紧凑二进制格式。10.8 万条的列表，启动时的内存分配从约 300MB 降到约 8MB，电脑和路由器都受益。

## v0.3.10

**Downloads.** `Linker_v0.3.10_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.10_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.10_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). The `linker_v0.3.10_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Updates, clearer:** the version in Settings is one line with one button that follows the state: check for updates, update, a download bar you can cancel, restart to update, or why it failed with a retry. Updating downloads first and waits for you to restart, since restarting briefly drops the connection. "What's new" opens a dialog with the release notes in your language, from Settings, the sidebar card or the notification.
- **Temporary routes, where you choose:** the "duration" switch at the top of the Sites page is gone. When you choose a line for a site or a category, the menu offers "Always" or "Temporary" (1 hour, 4 hours, until tonight); a temporary route shows the time left on its row, with "+1 hour" and "End now".
- **Fixes:** menus and filters take keyboard focus as soon as they open.

**中文**

**下载。** `Linker_v0.3.10_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.10_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.10_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.10_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **更新更清楚：** 设置里的版本收成一行，右边一个按钮随状态变化：检查更新、更新、可取消的下载进度、重启以更新，或失败原因加重试。点「更新」只下载，等你自己选时机重启（重启会短暂断网）。「更新内容」改成弹框，只显示你界面语言的更新说明，设置页、侧边栏卡片和系统通知都能打开。
- **临时线路在选线路时设置：** 网站页顶部的「时长」开关去掉了。给网站或类别选线路时，菜单里可以选「一直」或「临时」（1 小时、4 小时、到今晚）；临时线路在那一行显示剩余时间，可以「+1 小时」或「立即结束」。
- **修复：** 菜单和筛选弹层打开后立刻获得键盘焦点。

## v0.3.9

**Downloads.** `Linker_v0.3.9_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.9_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.9_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). The `linker_v0.3.9_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Lines page, simpler:** one row of controls instead of five. The most-used regions stay as chips; source, grouping and sort are in a Filter menu (with a count when one is on); search is an icon (or press `/` or `⌘F`/`Ctrl+F`). The bar showing the current line at the top is gone: the line in use is marked in the list, a button finds it, and the page scrolls to it when it opens.
- **Card view:** show lines as a list or as cards; Linker remembers which.
- **Requests and Policy groups pages** use the same quieter toolbar; the Requests page keeps its status filters (all, active, ended, failed) in view.
- **Why a connection failed:** the Requests page now says why a connection failed (refused, timed out, DNS, TLS, unreachable, closed), with the line it used, and its Failed filter counts them. Direct connections show the address they reached.
- **Smart groups:** the success rate shown is the real one; a member with only a few results says "just started", one that is down says why, and no average time is shown when nothing worked.

**中文**

**下载。** `Linker_v0.3.9_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.9_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.9_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.9_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **线路页更简洁：** 五行控件收成一行。常用地区留作快捷筛选；来源、分组、排序放进「筛选」菜单（有条件生效时显示数量）；搜索收成图标（也可以按 `/` 或 `⌘F`/`Ctrl+F`）。顶部的当前线路条去掉了：正在用的线路在列表里标出，有按钮可以定位，打开页面时会自动滚到它。
- **卡片视图：** 线路可以按列表或卡片显示，会记住你的选择。
- **请求页和策略组页**用同样简洁的工具栏；请求页的状态筛选（全部、进行中、已结束、失败）保持常驻。
- **连接失败的原因：** 请求页会写明连接为什么失败（拒绝、超时、DNS、TLS、不可达、被断开）以及用的哪条线路，「失败」筛选也有了计数。直连会显示实际连到的地址。
- **智能策略组：** 显示的成功率是真实的；结果太少的成员显示「刚开始统计」，不可用的成员写明原因，一次都没成功时不显示平均耗时。

## v0.3.8

**Downloads.** `Linker_v0.3.8_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.8_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.8_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). The `linker_v0.3.8_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Lines page:** a search box and filters by subscription (or added by hand) and region, remembered on this device; a Current card shows the line in use, its latency and the path through nested groups, and the line is marked in the list; latency results stay when you leave the page and after a restart (results older than a day are greyed out).
- **Requests and Policy groups pages:** the same search and filters, and the current member of each group is marked.
- **Smart groups:** a new group type that uses the member that has worked best lately, from real connections and regular checks. It leaves a member at once when it stops answering, and otherwise moves only to one that is clearly better, so it does not flip between similar lines. The Policy groups page shows each member's score and the latest switch with its reason. Clash (mihomo Smart) and Surge smart groups import as this type.
- **Security fix (macOS and Linux enhanced mode):** the Linker Helper now checks every file it is given (including lists of rule files) and copies it before use, so another local program cannot swap a file in between. The Helper is updated the next time you turn enhanced mode on (your system asks for your password).
- **Fixes:** quitting waits for background work (subscription updates, latency tests) to stop; fallback groups notify with the group, the member that stopped answering and the one now in use; url-test groups with long intervals no longer go idle between tests.

**中文**

**下载。** `Linker_v0.3.8_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.8_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.8_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.8_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **线路页：** 有搜索框，可以按订阅（或手动添加）和地区筛选，筛选条件会记住；顶部「当前」卡片显示正在使用的线路、延迟和经过的嵌套策略组，列表里也会标出；测速结果离开页面或重启后都还在（超过一天的结果会变灰）。
- **请求页和策略组页：** 同样的搜索和筛选，每个策略组标出当前成员。
- **智能策略组：** 新的策略组类型，根据真实连接和定期测速，选用最近表现最好的成员。成员不可用时立即切走；否则只在新成员明显更好时才切换，避免在相近的线路之间来回跳。策略组页显示每个成员的分数和最近一次切换的原因。Clash（mihomo Smart）和 Surge 的 smart 组会导入成这个类型。
- **安全修复（macOS 和 Linux 增强模式）：** Linker Helper 现在会检查收到的每个文件（包括规则文件列表），并在使用前先复制一份，其他本地程序无法在中途替换文件。下次打开增强模式时会更新 Helper（系统会要求输入密码）。
- **其他修复：** 退出时会等后台任务（订阅更新、测速）停下；自动回退组的通知会写明策略组、不可用的成员和现在使用的成员；测速间隔较长的自动测速组不再在两次测速之间闲置。

## v0.3.7

**Downloads.** `Linker_v0.3.7_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.7_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.7_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). The `linker_v0.3.7_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Fix (Mac):** the Apple-silicon and Intel zips (`_macos_arm64.zip`, `_macos_amd64.zip`) of v0.3.4 to v0.3.6 held an app that was signed but not notarized, so macOS blocked it on first open. Every Mac download is now notarized and stapled, and the release stops if Gatekeeper does not accept each one. The DMG, the universal zip and in-app updates were not affected.
- **Modules:** sets of rules, hosts and DNS servers that you switch on and off as a whole, from a file or an https address, including the rule parts of Surge `.sgmodule` files (MITM, scripts and rewrites are skipped and listed). Adding or updating one shows what changes first. `linker module ...`.
- **Data usage over time:** by app, by line and by device, for today (by hour), 7 or 30 days, with a ranking and a small chart for each.
- **Traditional Chinese:** the app, the tray menu and notifications in 繁體中文 (Taiwan wording), chosen from the system language or in Settings. On Windows the tray and notifications now follow the system language too.
- **Backups** include modules. Backups made by v0.3.7 or later cannot be read by older versions.
- **Fixes:** each temporary rule that ends sends its own notification; Linux packages use a pinned AppImage runtime.

**中文**

**下载。** `Linker_v0.3.7_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.7_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.7_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.7_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **修复（Mac）：** v0.3.4 到 v0.3.6 的 Apple 芯片和 Intel 压缩包（`_macos_arm64.zip`、`_macos_amd64.zip`）里的 App 签了名但没有公证，第一次打开会被 macOS 拦下。现在所有 Mac 下载都经过公证并钉上票据，任何一个没通过 Gatekeeper 检查，发版就会中止。DMG、universal 压缩包和应用内更新不受影响。
- **模块：** 一组可以整体开关的规则、hosts 和 DNS 服务器，可以从文件或 https 地址添加，也能导入 Surge `.sgmodule` 里的规则部分（MITM、脚本、重写等会跳过并列出）。添加或更新前会先显示改动。命令行 `linker module ...`。
- **流量统计曲线：** 按 App、线路、设备查看今天（按小时）、7 天、30 天的用量，带排行和每一项的小曲线。
- **繁體中文：** App、托盘菜单和系统通知都有繁體中文（台湾用语），按系统语言自动选择，也可以在设置里切换。Windows 上的托盘和通知现在也会跟随系统语言。
- **配置备份**会包含模块。v0.3.7 及以后的备份，旧版本无法读取。
- **其他修复：** 每条临时规则到期都会单独通知；Linux 包使用固定版本的 AppImage 运行时。

## v0.3.6

**Downloads.** `Linker_v0.3.6_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.6_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. New: `Linker_v0.3.6_linux_amd64.deb` / `_arm64.deb` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer: it needs GTK 4 and WebKitGTK 6.0). The `linker_v0.3.6_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Linux app:** the desktop app with the tray, the system proxy on GNOME and KDE, launch at login, and enhanced mode with the Linker Helper as a systemd service (the system's password prompt installs it). The AppImage updates itself; the .deb tells you when a new version is out.
- **Temporary rules:** send a site, an app or a rule somewhere for an hour, four hours or until tonight; it ends by itself and never changes your profile. The Rules page lists them with the time left. `--ttl` / `--for` on the command line, and in the agent tools.
- **Quick links:** `linker://` links switch the mode, choose a line, route a site for a while or open a page, from Shortcuts, AppleScript, Raycast, Alfred or a terminal. Anything that changes something asks you first.
- **Notifications:** a subscription about to expire or run out, enhanced mode failing or the Helper stopping, and a new version; route switches and network policies can be turned on in Settings.
- **Fallback groups** now use the first working member in order and switch back when it recovers (they were approximated by url-test before).
- **First run:** a three-step guide (import, choose a line, turn on), suggesting configurations found from other proxy apps.
- **Safer:** the Profile page hides node passwords, UUIDs, keys and subscription addresses until you confirm; importing a whole Clash or Surge file keeps this computer's settings (mode, DNS, test URL...) unless you choose to replace them.
- **Clearer:** results and errors are shown in your language; failed latency tests say why (timed out, refused, DNS, TLS); when Linker's background process stops answering, the window says it is reconnecting and offers a restart; Tunnel audit only shows where it works (macOS); consistent wording and many layout fixes across all pages.

**中文**

**下载。** `Linker_v0.3.6_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.6_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。新增：`Linker_v0.3.6_linux_amd64.deb` / `_arm64.deb` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本，需要 GTK 4 和 WebKitGTK 6.0）。`linker_v0.3.6_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **Linux 桌面版：** 带托盘的桌面 App，GNOME 和 KDE 下的系统代理，开机启动，增强模式（Linker Helper 作为 systemd 服务，用系统自己的密码框安装）。AppImage 能自动更新，deb 版会提示有新版本。
- **临时规则：** 让某个网站、App 或某条规则在 1 小时、4 小时或今晚结束前走指定线路，到时间自动结束，不改你的配置。规则页列出每条还剩多久。命令行用 `--ttl` / `--for`，agent 工具也能用。
- **快捷链接：** `linker://` 链接可以切模式、选线路、临时给网站换线路、打开某个页面，能从快捷指令、AppleScript、Raycast、Alfred 或终端调用。会改设置的操作都会先问你。
- **系统通知：** 订阅快到期或流量快用完、增强模式出错或 Helper 停止、有新版本时提醒你；线路自动切换和网络策略生效的提醒可以在设置里打开。
- **备用（fallback）策略组：** 现在按顺序用第一个能用的成员，恢复后自动切回（以前是用自动测速近似）。
- **新手引导：** 三步引导（导入、选线路、开启），会推荐从本机其他代理软件迁移配置。
- **更安全：** 配置文件页默认遮住节点密码、UUID、密钥和订阅地址，确认后才显示；整份导入 Clash 或 Surge 配置时，保留这台电脑的设置（模式、DNS、测速地址等），除非你选择覆盖。
- **更清楚：** 操作结果和报错按你的语言显示；测速失败会说明原因（超时、拒绝连接、DNS、TLS）；Linker 后台没响应时，窗口会提示正在重连，并提供重启按钮；隧道体检只在支持的系统（macOS）上显示；所有页面的用词统一，并修了许多排版问题。

## v0.3.5

**Downloads.** `Linker_v0.3.5_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.5_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.5_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Fix:** a site given its own DNS server (DNS policy) failed with a 502 error when its rule sent it direct. Direct connections to those sites now use the server you chose; connections through a proxy still send the domain name.
- **Move from another app:** Linker finds your Surge, ClashX, Clash Verge and Mihomo Party configurations (read-only, without changing them) and imports one after a preview. A restore point is saved first. `linker profile detect|migrate`.
- **Share and export nodes:** a share link and QR code for a node; export all nodes as Clash, sing-box or a list of links. Passwords are left out unless you ask for them and confirm. Subscription addresses are never exported. `linker node share|export`.
- **Getting started:** after importing nodes or a subscription, Linker picks a line instead of staying on Direct; importing a whole Clash or Surge file shows what it adds and replaces, and keeps your subscriptions' lines in a group; when the port is taken, one click switches to a free one; the network check on Home says plainly when the line does not answer.

**中文**

**下载。** `Linker_v0.3.5_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.5_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.5_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **修复：** 给某个网站单独指定了 DNS 服务器（DNS 分流）后，规则让它直连时会出现 502 错误。现在直连这些网站会用你指定的服务器解析，走代理的连接仍然把域名交给代理。
- **从其他软件迁移：** Linker 会找到本机 Surge、ClashX、Clash Verge、Mihomo Party 的配置（只读，不会改动它们），预览后一键导入，导入前先存恢复点。命令行 `linker profile detect|migrate`。
- **分享和导出节点：** 单个节点可以生成分享链接和二维码；全部节点可以导出成 Clash、sing-box 或链接列表。默认不带密码，要带需要明确勾选并确认；订阅地址永远不会导出。命令行 `linker node share|export`。
- **新手上手：** 导入节点或订阅后，Linker 会自动选好线路，不再停在直连；整份导入 Clash 或 Surge 文件时会显示会新增和替换什么，订阅里的线路也会放进策略组；端口被占用时一键换到空闲端口；首页的网络体检在线路没有回应时会直接说明。

## v0.3.4

**Downloads.** `Linker_v0.3.4_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.4_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.4_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Fix:** the whole window could scroll up when the sidebar was taller than the window, pushing the title bar out of view. Now only the sidebar list and the page scroll. Advanced opens into three short groups (Routing, Monitoring, Configuration).
- **Menu bar:** switch mode, turn the system proxy and enhanced mode on or off, change the line of the main groups with their latency, see the speed, and copy a terminal proxy command, without opening the window. The speed next to the icon can be turned off in Settings.
- **Import from Surge:** import a Surge `.conf` (proxies, groups, rules, rule sets, DNS and hosts), with a preview of what is not supported. A restore point is saved first. `linker profile import-surge`.
- **More protocols:** AnyTLS, WireGuard, SSH, Hysteria v1, Snell v4 to v6, ShadowTLS v2/v3, ECH and port hopping for Hysteria, from share links, base64 lists and Clash configs. Unsupported nodes are skipped with the reason.
- **Getting started:** a subscription address pasted into the link box is recognised; a subscription no longer needs a name first; errors for a bad address, a busy port or no system proxy say what happened and what to do; Home says when traffic goes direct instead of naming a region, and offers another line when the current one fails.
- **Latency** measured anywhere (window, menu bar, agents) is shown on the Lines and Policy groups pages with its age, for ten minutes.
- **For agents:** the CLI and MCP can now do what the app does: create, change and remove policy groups, change single settings, save a restore point before a change, read latency and regions, manage subscriptions, rule lists and DNS hosts one at a time. MCP has 66 tools, and the skill is organised by task.
- **Fixes:** a load-balance or url-test group tested less often than every 30 minutes (for example hourly) no longer stops Linker from starting; checking a configuration with a WireGuard node no longer leaks memory; renaming nodes in a subscription keeps proxy chains; editing a single rule no longer uses up a restore point; backups leave out more private fields, and their previews are translated. Where Linker cannot install the Helper itself (Linux, the command-line daemon), it shows the command to run.

**中文**

**下载。** `Linker_v0.3.4_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.4_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.4_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **修复：** 侧边栏比窗口高时，整个窗口会往上滑，把标题栏推出去。现在只有侧边栏列表和页面内容自己滚动。「高级」展开后分成三组：线路与规则、监控与诊断、配置。
- **菜单栏：** 不打开主窗口就能切换模式、开关系统代理和增强模式、给主要策略组换线路（带延迟）、看网速、复制终端代理命令。图标旁的网速可以在设置里关掉。
- **从 Surge 导入：** 导入 Surge 的 `.conf`（节点、策略组、规则、规则集、DNS 和 hosts），并列出不支持的项目；导入前会先存恢复点。命令行 `linker profile import-surge`。
- **更多协议：** 支持 AnyTLS、WireGuard、SSH、Hysteria v1、Snell v4 到 v6、ShadowTLS v2/v3、ECH，以及 Hysteria 端口跳跃；分享链接、base64 列表和 Clash 配置都能导入。不支持的节点会跳过并说明原因。
- **新手上手：** 把订阅地址粘进链接框时能认出来；添加订阅不用先起名；订阅地址错误、端口被占用、不支持系统代理时，提示会说清楚出了什么问题、下一步怎么做；首页在直连时直接说「直连」，不再显示成某个地区；当前线路连不上时提示换一条。
- **延迟：** 在任何地方测的延迟（主窗口、菜单栏、agent）都会在线路页和策略组页显示，并标出是多久前测的，保留 10 分钟。
- **给 agent：** 命令行和 MCP 现在能做 App 能做的事：新建、修改、删除策略组，单独改某一项设置，改动前先存恢复点，读延迟和地区，管理订阅、规则列表，以及逐条增删 DNS hosts。MCP 共 66 个工具，skill 按任务重新组织。
- **其他修复：** 负载均衡或自动测速策略组的测速间隔超过 30 分钟（比如每小时一次）时，Linker 会启动失败，现在修好了；检查带 WireGuard 节点的配置不再泄漏内存；订阅里节点改名后，代理链也会跟着改；只改一条规则不再占用一个恢复点；备份会去掉更多隐私字段，预览也翻译好了；在 Linker 不能自己安装 Helper 的地方（Linux、命令行 daemon），会给出要运行的命令。

## v0.3.3

**Downloads.** `Linker_v0.3.3_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.3_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.3_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Security fix:** a subscription that failed to update could show its full address, including the provider's token, in error messages, the API and the app. Errors now leave the address out, the API masks it unless `?secrets=true`, and old cached errors are cleaned. Failed updates also back off (5 minutes, doubling, up to the subscription's interval) instead of retrying every minute.
- **Subscriptions:** see each plan's usage and expiry date (from the provider), with a warning when it is nearly used up or about to expire; set each subscription's update interval; keep, drop and rename nodes with patterns, or add country flags, with a live preview. Renaming keeps rules, groups and selections pointing at the right nodes. `linker sub set|preview`.
- **Rules:** a form to add and edit rules, including AND/OR/NOT; a test bar that shows which rule a site or app hits; where each rule came from; device rules always first. New rule types: `IP-ASN`, `SUBNET`, `SRC-PORT` and `PROTOCOL`. `linker rule types|check|set`.
- **Switch by network:** network policies set the mode or a line when you are on a given Wi-Fi, router or subnet, without changing your saved settings; leaving the network restores them. `linker network show`, `linker netpolicy set|remove`.
- **Load balancing and proxy chains:** load-balance groups (round-robin, or the same line for the same site); a node can connect through another node or group. Clash configs keep both on import. `linker node via`.
- **DNS:** local hosts mappings (also `*.domain`), per-domain DNS servers, a DNS section in Settings, and `linker dns query` to see which server answers a name and whether it is a Fake IP.
- **Backups:** export your configuration (without passwords and subscription addresses unless you ask), preview the differences before restoring, and roll back to one of the last 10 automatic restore points. `linker profile backup|restore|list-backups`.
- **Windows:** the app and the command-line tool have an icon and version information.

**中文**

**下载。** `Linker_v0.3.3_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.3_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.3_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **安全修复：** 订阅更新失败时，错误信息、API 和界面里可能会出现完整的订阅地址（含机场的 token）。现在错误信息不再包含地址，API 默认遮挡（`?secrets=true` 才显示），旧的缓存错误也会被清理。更新失败后改为逐步延后重试（5 分钟起，每次翻倍，最多到订阅的更新间隔），不再每分钟重试。
- **订阅：** 显示每个套餐的用量和到期时间（来自机场），快用完或快到期时提醒；每个订阅可以单独设更新间隔；用正则保留、去掉、改名节点，或加上国旗，并能实时预览。改名后规则、策略组和已选的节点都会跟着改。命令行 `linker sub set|preview`。
- **规则：** 用表单添加和修改规则（包括 AND/OR/NOT）；测试栏能看某个网站或 App 会命中哪条规则；每条规则标出来源；设备规则始终排在最前。新增规则类型 `IP-ASN`、`SUBNET`、`SRC-PORT`、`PROTOCOL`。命令行 `linker rule types|check|set`。
- **按网络自动切换：** 连上指定的 Wi-Fi、路由器或网段时，自动切换模式或线路，不改动你保存的设置；离开这个网络就恢复。命令行 `linker network show`、`linker netpolicy set|remove`。
- **负载均衡和代理链：** 负载均衡策略组（轮询，或同一网站固定走同一条线路）；节点可以经由另一个节点或策略组连接。导入 Clash 配置时两者都会保留。命令行 `linker node via`。
- **DNS：** 本地 hosts 映射（支持 `*.domain`）、按域名指定 DNS 服务器、设置里新增 DNS 一节，以及 `linker dns query`，可以查看某个域名由哪个服务器解析、拿到的是不是 Fake IP。
- **配置备份：** 导出配置（默认不含节点密码和订阅地址），恢复前预览差异，并可以回滚到最近 10 份自动恢复点中的任意一份。命令行 `linker profile backup|restore|list-backups`。
- **Windows：** App 和命令行工具都有了图标和版本信息。

## v0.3.2

**Downloads.** `Linker_v0.3.2_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.2_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.2_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Smooth updates:** when the Linker Helper is installed, updating Linker from inside the app keeps the proxy working: the core keeps running in the Helper while Linker is replaced, and the new Linker takes it over (measured on a Mac: under a second without a working proxy). From v0.3.2 on; the update to v0.3.2 itself still pauses for a few seconds.
- **Devices:** a new page lets phones, TVs and other computers on the same network use this Mac's proxy: allow LAN connections, then show them the address, port and a QR code. Devices that use it are listed with their traffic and recent connections, and each can get its own route (follow the rules, a line, direct or blocked). `linker device list|route`, API `/v1/lan`, `/v1/devices`.
- **Tunnel audit (macOS):** a read-only check of who else steers this computer's traffic (other VPNs, Tailscale), its routes and DNS, and what enhanced mode changed, with a redacted report to share. Before enhanced mode turns on, Linker warns when another tunnel could clash. `linker net audit`, MCP `audit_network`.
- **Safer DNS recovery:** turning enhanced mode off restores DNS only where Linker's setting is still in place, keeps changes made by other software, checks the result and reports failures. Needs the updated Helper (macOS asks for the password once).
- **Tailscale (optional):** a setting keeps Tailscale's network and the Tailscale app out of enhanced mode. Using a Tailscale exit node at the same time is not supported.
- **Fixes:** the update card fits the sidebar; files under a home folder reached through a symlink are no longer refused by the Helper.

**中文**

**下载。** `Linker_v0.3.2_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.2_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.2_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **平滑更新：** 装了 Linker Helper 时，在 App 里更新不再断网：替换 Linker 的过程中内核在 Helper 里继续运行，新版本打开后直接接管（Mac 实测断网不到 1 秒）。从 v0.3.2 开始生效；更新到 v0.3.2 这一次仍会断几秒。
- **设备：** 新页面让同一网络里的手机、电视和其他电脑使用这台 Mac 的代理：打开「允许局域网连接」后，页面显示地址、端口和二维码。正在使用的设备会列出来，能看到流量和最近的连接，每台设备都能单独选线路（跟随规则、某条线路、直连或拦截）。命令行 `linker device list|route`，API `/v1/lan`、`/v1/devices`。
- **隧道体检（macOS）：** 只读地检查还有谁在接管这台电脑的流量（其他 VPN、Tailscale）、路由和 DNS，以及增强模式改了什么，可以导出去掉敏感信息的报告。开启增强模式前，如果发现别的隧道可能冲突，会先提醒。命令行 `linker net audit`，MCP `audit_network`。
- **更安全的 DNS 恢复：** 关闭增强模式时，只在 Linker 的设置还在时才恢复 DNS，保留其他软件做的改动，恢复后复查结果，失败会报告。需要更新 Helper（macOS 会请你输入一次密码）。
- **Tailscale（可选）：** 有一个设置可以让 Tailscale 的网络和 Tailscale 应用不经过增强模式。不支持同时使用 Tailscale 出口节点。
- **修复：** 更新卡片在侧边栏里不再被截断；Helper 不再拒绝通过符号链接访问的 home 目录下的文件。

## v0.3.1

**Downloads.** `Linker_v0.3.1_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.1_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.1_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **In-app updates:** Linker checks for new releases now and then. When one is out, a card at the foot of the sidebar shows it; Update downloads it, checks it against the release's checksums, installs it and reopens Linker. Settings › Version shows what changed. `linker update check|install` does the same from the command line.
- **Request history:** the Requests page lists recent connections, open and closed, with their app, rule, line, traffic and duration; from any of them, choose where that site goes from now on. `linker request list`, MCP `list_requests`.
- **Data usage:** a new page shows how much data each app and each line used, per day and per month (kept for 90 days). `linker stats show`, MCP `get_stats`.
- **Combined rules:** `AND`, `OR` and `NOT` rules, as in Surge and Clash, for example `AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT`. Clash configs keep them on import, and `linker route explain` follows them.
- **Enhanced mode answers DNS with Fake IP:** apps get an address at once and the real lookup happens through the chosen line, so sites open faster and DNS no longer leaks. Local names and direct sites still get real addresses. Turn it off with `fake_ip: false` in the profile.
- **Turning enhanced mode off is instant:** it used to wait about 30 seconds for macOS to free the proxy port. The switch now says "Turning off…" while it works.
- **Speed checks:** a check that was running while the core stopped or switched lines is discarded instead of marking lines as down.

**中文**

**下载。** `Linker_v0.3.1_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.1_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.1_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **应用内更新：** Linker 会不时检查新版本。有新版本时，侧边栏底部会出现一张小卡片；点「更新」会下载、按发布的校验和核对、安装并重新打开 Linker。设置 › 版本里能看到改了什么。命令行用 `linker update check|install`。
- **请求记录：** 「请求」页列出最近的连接（进行中和已结束），能看到是哪个 App、命中哪条规则、走哪条线路、流量和时长；在任意一条上都能直接设置「以后这个网站走…」。命令行 `linker request list`，MCP `list_requests`。
- **流量统计：** 新的页面按天、按月显示每个 App 和每条线路用了多少流量（保留 90 天）。命令行 `linker stats show`，MCP `get_stats`。
- **组合规则：** 支持 `AND`、`OR`、`NOT` 规则，写法同 Surge 和 Clash，例如 `AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT`。导入 Clash 配置时会保留它们，`linker route explain` 也能解释它们。
- **增强模式用 Fake IP 回答 DNS：** App 立刻拿到地址，真正的解析经由所选线路完成，网站打开更快，DNS 也不再泄露。本地名称和直连网站仍然拿到真实地址。在配置里写 `fake_ip: false` 可以关掉。
- **关闭增强模式不再要等：** 以前要等 macOS 释放代理端口，大约 30 秒；关闭时开关显示「正在关闭…」。
- **测速：** 测速途中内核停止或切换线路时，这次结果会被丢弃，不再把线路误判为不可用。

## v0.3.0

**Downloads.** `Linker_v0.3.0_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.0_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. The `linker_v0.3.0_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Enhanced mode (macOS):** a virtual network interface (TUN) takes every app's traffic, including apps that ignore the system proxy (games, command-line tools, Docker), so per-app routing covers them too and connections show which app made them. Turn it on from Home or Settings; the first time, macOS asks for your password once to install the Linker Helper, a small service that runs the core with administrator rights. While it runs, Linker answers DNS itself and puts your DNS settings back when you turn it off. If it cannot start, Linker goes back to normal mode instead of leaving you offline. See docs/enhanced-mode.md.
- **The Linker Helper is careful:** only the user who installed it can use it, its files are root-owned, it refuses configs that name files outside your home folder, and an updated Linker updates it in place.
- **Desktop sidebar:** the selection slides smoothly between pages (it respects Reduce Motion).
- **Page recovery:** if a page fails to render, it offers a retry and the sidebar keeps working.
- **For agents:** `linker tun on|off`, `linker helper install|uninstall|status`; MCP `set_enhanced_mode`; API `POST /v1/tun`.

**中文**

**下载。** `Linker_v0.3.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.0_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`linker_v0.3.0_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **增强模式（macOS）：** 用虚拟网卡接管所有 App 的流量，包括不认系统代理的游戏、命令行工具和 Docker，按应用分流也能覆盖到它们，连接列表里能看到是哪个 App。在首页或设置里打开；第一次会请你输入一次密码来安装 Linker Helper，这是一个以管理员权限运行内核的小服务。增强模式运行期间由 Linker 回答 DNS，关闭时恢复你原来的 DNS 设置。如果开不起来，Linker 会自动回到普通模式，不会让你断网。详见 docs/enhanced-mode.md。
- **Linker Helper 的安全设计：** 只有安装它的用户能使用；文件归 root 所有；拒绝读取你主目录以外的文件；Linker 升级时它会原地更新。
- **侧边栏：** 选中项在页面之间平滑滑动（遵循系统的「减弱动态效果」设置）。
- **页面恢复：** 某个页面出错时会显示「重试」，侧边栏照常可用。
- **给 agent 用：** `linker tun on|off`、`linker helper install|uninstall|status`；MCP 的 `set_enhanced_mode`；API `POST /v1/tun`。

## v0.2.0

**Downloads.** `Linker_v0.2.0_macos.dmg` is the Mac app for Apple silicon and Intel: open it and drag Linker to Applications. The same app is also zipped as `_macos_universal.zip`, and per chip as `_macos_arm64.zip` (Apple silicon) and `_macos_amd64.zip` (Intel). `Linker_v0.2.0_windows_amd64.exe` (most PCs) and `_windows_arm64.exe` (ARM laptops) are the Windows app; it needs WebView2, which Windows 10 and 11 include, and is not code-signed yet, so SmartScreen may ask you to confirm. The `linker_v0.2.0_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Sites page:** choose where kinds of sites go — AI tools, Google, video and music, social, Telegram, GitHub, Microsoft, Apple services, Steam, ads (block them), mainland sites and everything else — through the Home choice, the fastest line, a country, one line, directly, or blocked. Add your own sites by typing a name or pasting a link; they win over the categories.
- **Rule subscriptions:** paste the link of a Surge list, a Clash rule-provider or a sing-box rule set. Linker checks it, converts it and updates it every day. Importing a Clash config brings its rule-providers along.
- **Mac installer:** one DMG for Apple silicon and Intel Macs; signed and notarized when the release is built with a Developer ID.
- **Windows app:** the desktop app for Windows (x64 and ARM), with its icon in the tray: left click opens the window, right click the menu.
- **Modes are named Rule, Global and Direct** again, and the Apps and Sites pages say when Global or Direct mode sets per-app and per-site choices aside.
- **Faster switching:** changing an app's route switches in place without reloading, so other apps' connections are untouched; lower idle CPU.
- **Fastest is fastest:** automatic groups never fall back to their first member, and Linker's choices win over the core's cache after a reload. An event log (`linker event list`) says why traffic went where it did.
- **For agents:** `linker site list`, `linker site route`, `linker rulelist add|update|remove`; MCP `list_sites`, `route_site`, `add_rule_list`; API `/v1/sites` and `/v1/rulelists`.

**中文**

**下载。** `Linker_v0.2.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用：打开后把 Linker 拖进「应用程序」。同一个 App 也有 zip：通用版 `_macos_universal.zip`，以及按芯片分的 `_macos_arm64.zip`（Apple 芯片）和 `_macos_amd64.zip`（Intel）。`Linker_v0.2.0_windows_amd64.exe`（大多数电脑）和 `_windows_arm64.exe`（ARM 笔记本）是 Windows 版，需要 WebView2（Windows 10/11 自带）；暂时没有代码签名，SmartScreen 可能会让你确认一下。`linker_v0.2.0_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **「网站」页：** 按类别设置网站走哪里——AI 工具、Google、海外影音、海外社交、Telegram、GitHub、微软、苹果服务、Steam、广告（拦截）、国内网站和其他所有网站——可以跟首页、自动最快、指定地区、指定线路、直连或拦截。也能输入网站名或粘贴链接添加自己的网站，优先于分类。
- **规则订阅：** 粘贴 Surge 列表、Clash 规则集或 sing-box 规则集的链接，Linker 会检查、转换并每天自动更新。导入 Clash 配置时，里面的规则集也会一起带过来。
- **Mac 安装包：** 一个 DMG 同时支持 Apple 芯片和 Intel；用 Developer ID 打包时会签名并经过 Apple 公证。
- **Windows 版：** Windows 桌面 App（x64 和 ARM），托盘里有图标：左键打开窗口，右键打开菜单。
- **模式改回「规则 / 全局 / 直连」**；在全局或直连模式下，应用页和网站页会提示单独设置暂不生效。
- **切换更快：** 改某个 App 的线路时直接原地切换，不重载，不影响其他 App 的连接；空闲时更省 CPU。
- **「自动最快」更可靠：** 自动组不会再退回第一条线路，重载后以 Linker 的选择为准；新增事件记录（`linker event list`），说明流量为什么走了某条线路。
- **给 agent 用：** `linker site list`、`linker site route`、`linker rulelist add|update|remove`；MCP 的 `list_sites`、`route_site`、`add_rule_list`；API `/v1/sites` 和 `/v1/rulelists`。

## v0.1.0

The first release of Linker: an agent-friendly proxy client for macOS (and a CLI for macOS, Windows and Linux), built on the sing-box core.

**Downloads.** `Linker_v0.1.0_macos_arm64.zip` is the desktop app for Apple Silicon Macs. It is signed ad hoc, not notarized: the first time, right-click Linker.app and choose Open (or run `xattr -dr com.apple.quarantine /Applications/Linker.app`). The `linker_v0.1.0_<os>_<arch>` archives hold the command-line tool alone. `SHA256SUMS` lists checksums.

- **Desktop app (macOS):** a Home page with live traffic, the network in use and a network check; Locations grouped by country or subscription, sorted by speed, with nicknames and each line's real exit IP; per-app routing; light and dark themes with a choice of soft accent colours; Chinese and English; menu bar icon with live speed; starts at login if you want.
- **Where lines really exit:** Linker measures each line's exit IP (country and city) instead of trusting its name.
- **Per-app routing:** each app can follow the home page, take the fastest line, leave from one country, use one specific line, or go direct; this covers every process of an app (for example ChatGPT Helper).
- **Fastest means fastest:** automatic groups pick by real download speed among the quickest lines, not by latency alone, and re-check hourly.
- **Network check:** tells whether slowness comes from your own Wi-Fi or mobile network or from the line.
- **Route changes take effect at once:** switching lines moves open connections too, so long-lived connections do not stay on the old line.
- **Subscriptions and imports:** share links, base64 lists, Clash/mihomo YAML subscriptions and whole Clash configs; VLESS (REALITY/Vision), VMess, Shadowsocks, Trojan, Hysteria2, TUIC, SOCKS5 and HTTP(S).
- **System proxy** on macOS and Windows, restored when Linker stops and turned back on when it starts again.
- **For agents:** the `linker` CLI (JSON output, structured errors, `--dry-run`), a local HTTP API, an MCP server (`linker mcp`) and an installable skill (`linker skill install`).

**中文**

Linker 的第一个版本：一个对 agent 友好的代理客户端，基于 sing-box 内核。桌面 App 支持 macOS，命令行工具支持 macOS、Windows 和 Linux。

**下载。** `Linker_v0.1.0_macos_arm64.zip` 是 Apple 芯片 Mac 的桌面 App。它是 ad hoc 签名，没有经过 Apple 公证：第一次打开时请右键点 Linker.app 选「打开」（或运行 `xattr -dr com.apple.quarantine /Applications/Linker.app`）。`linker_v0.1.0_<系统>_<架构>` 压缩包里只有命令行工具。`SHA256SUMS` 是校验和。

- **桌面 App（macOS）：** 首页显示实时流量、正在用的线路和网络体检；线路页可按地区或订阅分组、按速度排序，能起昵称，并显示每条线路的实际出口 IP；按应用分流；深浅色和多种低饱和主题色；中英文；菜单栏图标显示实时速度；可开机自动打开。
- **按实际出口识别地区：** Linker 实测每条线路的出口 IP（国家和城市），不靠线路名字猜。
- **按应用分流：** 每个 App 可以跟首页、自动最快、固定某个地区、固定某条线路或直连；规则覆盖 App 的所有进程（比如 ChatGPT Helper）。
- **「自动最快」按真实速度选：** 在延迟最低的几条线路里按实际下载速度挑最快的，每小时重新测一次。
- **网络体检：** 告诉你变慢是自己的 Wi-Fi/移动网络不稳，还是线路不稳。
- **切换立即生效：** 切换线路时，已经打开的连接也会一起迁移，长连接不会留在旧线路上。
- **订阅和导入：** 分享链接、base64 列表、Clash/mihomo 订阅和完整的 Clash 配置；支持 VLESS（REALITY/Vision）、VMess、Shadowsocks、Trojan、Hysteria2、TUIC、SOCKS5、HTTP(S)。
- **系统代理：** 支持 macOS 和 Windows；Linker 停止时恢复原设置，再启动时自动重新接管。
- **给 agent 用：** `linker` 命令行（JSON 输出、结构化错误、`--dry-run`）、本地 HTTP API、MCP 服务（`linker mcp`）和可安装的 skill（`linker skill install`）。

# Changelog

## Unreleased (fork)

The built-in tailnet (profile `tailscale`) can now be driven from the API, the CLI and MCP tools, and its peers show up on the Devices page.

- **Based on upstream v0.7.23:** this fork now contains upstream Linker up to v0.7.23 (its changes are listed under their versions below), with the fork's own window, pages, menu-bar menu, built-in Tailscale, named DNS servers and rule management kept.
- **No self-update:** this build does not look for, offer or install upstream releases; install a new build of the fork by hand.
- **Russian and Persian removed:** the interface is in English, Simplified Chinese and Traditional Chinese. The rules, lists and checks for Russia and Iran stay.
- **Linker Helper:** the merge changes the code that runs in the Helper. Linker shows the installed one as outdated and offers to update it.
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
- **Rule lists change without a restart in enhanced mode (macOS, Linux):** a rule list with new contents used to restart the core there, which ended every open connection. Linker now hands the contents to the Linker Helper and the core loads them in place, usually within 0.2 seconds; open connections stay. GeoIP / GeoSite data from a background update no longer waits for the next restart either. It needs the Helper of this version (Overview offers the update); with an older one a changed list restarts the core as before, and the Rules page and `linker ruleset list` say so (`helper_outdated` in `GET /v1/rulesets`). When the running core cannot take a list it still restarts once, and `reload_reason` says why. A Helper that crashed no longer leaves `config-inputs-*` folders behind.
- **File handles no longer leak on every core restart (macOS):** the library that watches rule-set files kept its handles open after the core stopped, about 1,900 per restart with 43 lists. fsnotify 1.10.1 closes them.

**中文**

内置 tailnet（配置里的 `tailscale` 块）现在可以通过 API、命令行和 MCP 工具操作，它的设备也会出现在「设备」页。

- **基于上游 v0.7.23：** 本分支已合入上游 Linker 到 v0.7.23（各版本的改动见下文对应版本），保留本分支自己的窗口、页面、菜单栏菜单、内置 Tailscale、命名 DNS 服务器和规则管理。
- **不再自动更新：** 这个版本不检查、不提示也不安装上游发布的版本；新版本需要手动安装。
- **移除俄语和波斯语：** 界面提供英语、简体中文和繁体中文。针对俄罗斯和伊朗的规则、列表和检查保留不变。
- **Linker Helper：** 这次合并改动了 Helper 里运行的代码，Linker 会提示已安装的 Helper 需要更新。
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
- **增强模式下更新规则列表不再重启内核（macOS、Linux）：** 以前规则列表内容有变化时会重启内核，所有已打开的连接都会断开。现在 Linker 把新内容递给 Linker Helper，内核原地载入，通常 0.2 秒内生效，已有连接不断。后台更新的 GeoIP / GeoSite 数据也不用再等下次重启。需要更新到这个版本的 Helper（概览页会提示）；Helper 还是旧版时照旧重启，规则页和 `linker ruleset list` 会说明（`GET /v1/rulesets` 的 `helper_outdated`）。内核没法原地接受某个列表时仍会重启一次，原因写在 `reload_reason` 里。Helper 异常退出后也不再留下 `config-inputs-*` 目录。
- **内核重启不再漏文件句柄（macOS）：** 监视规则集文件的库在内核停止后没有关闭句柄，43 个列表时每次重启约漏 1,900 个。升级到 fsnotify 1.10.1 后会正常关闭。

## v0.7.23

**Downloads.**
- **Windows:** [`Linker_v0.7.23_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.23_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_macos.dmg)
- **Android:** [`Linker_v0.7.23_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.23_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.23_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.23_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.23_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.23_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.23_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.23_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes subscriptions that wouldn't import, and Android says why a line failed.

- **Subscriptions with `tls` on a Shadowsocks or SOCKS5 line:** one such line in a Clash subscription stopped the whole subscription with `unknown field "tls"`. Now `tls` on a Shadowsocks line is ignored, as Clash Meta does. A SOCKS5 line over TLS is skipped with the reason shown, because Linker can't connect with it yet; the other lines import as usual. Share links with `security=tls` on SOCKS lines are handled the same way.
- **Android: why a line failed:** a line that timed out says **Timed out**; a line that fails another way still says **Not reachable** and names the cause on the next line, such as **TLS handshake failed** or **Connection refused**. This shows on the **Lines** page, in policy groups and on the **Home** line card, as on desktop and iPhone.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.23_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.23_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_macos.dmg)
- **安卓：** [`Linker_v0.7.23_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.23/Linker_v0.7.23_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.23_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.23_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.23_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.23_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.23_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.23_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.23_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了导入不了的订阅，安卓会显示线路为什么连不上。

- **Shadowsocks 或 SOCKS5 线路带 `tls` 的订阅：** Clash 订阅里只要有一条这样的线路，整个订阅就会报 `unknown field "tls"` 加不上。现在 Shadowsocks 线路上的 `tls` 会和 Clash Meta 一样忽略；走 TLS 的 SOCKS5 线路暂时连不了，会跳过并显示原因，其余线路照常导入。分享链接里 SOCKS 线路带 `security=tls` 的也一样处理。
- **安卓：线路为什么连不上：** 超时的线路显示**超时**；其他原因的仍显示**连不上**，下一行写明原因，比如 **TLS 握手失败**、**拒绝连接**。**线路**页、策略组和**首页**线路卡片都会显示，和桌面版、iPhone 一致。

## v0.7.22

**Downloads.**
- **Windows:** [`Linker_v0.7.22_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.22_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_macos.dmg)
- **Android:** [`Linker_v0.7.22_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.22_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.22_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.22_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.22_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.22_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.22_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.22_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes AnyTLS lines that pin their server's certificate, and shows long line names in full.

- **AnyTLS lines with a certificate fingerprint:** lines whose subscription pins the server's own certificate (mihomo's `fingerprint`, often with a cover name such as `addons.mozilla.org`) failed with "TLS handshake failed" on every device, while Clash Meta connected. Linker now checks the certificate against that fingerprint, as mihomo does; a wrong fingerprint is still refused. Update the subscription after updating Linker. For now this covers AnyTLS lines; on a Mac or Linux in **Enhanced mode** it needs the updated **Linker Helper**: choose **Update now** when Linker says **The Linker Helper is from an older version**.
- **Long line names:** the **Lines** page and policy group pages show line names in full. **Fastest lines** and the line card on **Home** shorten a long name in the middle, so its start and end both stay visible. This applies on desktop, Android, iPhone and iPad.
- **iPhone and iPad:** the **Automatic (fastest)** group page wraps better, and the reason for a switch reads "was fastest in a speed test".
- **Android:** WireGuard and AmneziaWG lines use far less memory: about 1.5 MB per idle line instead of 17.6 MB. Checking a profile with AmneziaWG lines no longer leaks memory.
- **Web page:** when Linker's web page stops listening on an address (the network changed), browsers still connected to that address are disconnected too, instead of going on being served there.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.22_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.22_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_macos.dmg)
- **安卓：** [`Linker_v0.7.22_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.22/Linker_v0.7.22_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.22_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.22_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.22_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.22_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.22_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.22_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.22_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了固定服务器证书的 AnyTLS 线路，并完整显示长线路名。

- **带证书指纹的 AnyTLS 线路：** 订阅里用 mihomo 的 `fingerprint` 固定服务器自有证书的线路（常配一个伪装域名，如 `addons.mozilla.org`），以前在所有设备上都报「TLS 握手失败」，而 Clash Meta 能连上。现在 Linker 和 mihomo 一样按这个指纹核对证书；指纹不对照样拒绝。更新 Linker 后请更新一次订阅。目前只支持 AnyTLS 线路；Mac 或 Linux 上用**增强模式**时需要更新 **Linker Helper**：Linker 提示 **Linker Helper 是旧版本** 时选 **立即更新**。
- **长线路名：** **线路**页和策略组页面完整显示线路名。**最快的线路**和**首页**的线路卡片把过长的名字从中间省略，开头和结尾都看得到。桌面、安卓、iPhone 和 iPad 都一样。
- **iPhone 和 iPad：** **自动（选最快的）** 组页面换行更合理，切换原因显示为「在测速中最快」。
- **安卓：** WireGuard 和 AmneziaWG 线路占用的内存大幅减少：每条空闲线路约 1.5 MB，原来是 17.6 MB。检查含 AmneziaWG 线路的配置不再泄漏内存。
- **网页版：** Linker 的网页不再监听某个地址时（网络变了），仍连在那个地址上的浏览器也会断开，而不是继续在旧地址上提供服务。

## v0.7.21

**Downloads.**
- **Windows:** [`Linker_v0.7.21_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.21_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_macos.dmg)
- **Android:** [`Linker_v0.7.21_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.21_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.21_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.21_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.21_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.21_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.21_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.21_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds AmneziaWG lines.

- **AmneziaWG lines:** AmneziaWG, a WireGuard variant made harder to block, now works. Settings from AmneziaWG 1.0, 2.0 and 3.x are accepted. Import an AmneziaWG `.conf` file exported from the Amnezia app, or a Clash config with `amnezia-wg-option`; plain WireGuard files still import as before. Lines that use the 1.5-only settings are skipped and say why: ask for a 2.0 or newer config. `vpn://` keys can't be read yet, because their format isn't published; share a `.conf` from the Amnezia app instead. The 3.x header key is kept secret like a password.
- **Windows:** fixed a rare crash when a WireGuard line closed while a packet was arriving.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.21_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.21_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_macos.dmg)
- **安卓：** [`Linker_v0.7.21_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.21/Linker_v0.7.21_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.21_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.21_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.21_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.21_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.21_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.21_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.21_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版加入了 AmneziaWG 线路。

- **AmneziaWG 线路：** 现在可以用 AmneziaWG（更难被封锁的 WireGuard 变种），支持 AmneziaWG 1.0、2.0 和 3.x 的设置。导入从 Amnezia App 导出的 AmneziaWG `.conf` 文件，或含 `amnezia-wg-option` 的 Clash 配置即可；普通 WireGuard 文件照旧可以导入。只用了 1.5 版设置的线路会跳过并说明原因：请向服务商要 2.0 或更新版本的配置。`vpn://` 密钥暂时读不了，因为它的格式没有公开；请从 Amnezia App 分享 `.conf` 文件。3.x 的头部密钥会像密码一样保密。
- **Windows：** 修复了 WireGuard 线路关闭时恰好有数据包到达导致的偶发崩溃。

## v0.7.20

**Downloads.**
- **Windows:** [`Linker_v0.7.20_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.20_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_macos.dmg)
- **Android:** [`Linker_v0.7.20_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.20_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.20_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.20_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.20_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.20_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.20_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.20_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds XHTTP lines, Russian and Persian, and default rules for Russia and Iran.

- **XHTTP lines:** VLESS lines over the XHTTP transport, with REALITY or TLS, now work. They are common in Russia and Iran. Paste their `vless://` links or import a Clash/mihomo config that has them, as for any other line. Rules, policy groups, speed tests and traffic stats work for them too. Linker runs them with Xray (MPL-2.0) built in, with no extra local port. On iPhone and iPad its memory is kept small enough for iOS. VMess and Trojan over XHTTP are still skipped, with the reason shown. On a Mac in **Enhanced mode**, XHTTP lines need the updated **Linker Helper**: choose **Update now** when Linker says **The Linker Helper is from an older version**. The router (OpenWrt) build does not include XHTTP.
- **Russian and Persian:** choose them in **Settings** › **Language**, or Linker uses them when the system is set to one of them. Persian reads right to left. They are machine-assisted translations; corrections are welcome. The phone apps follow later.
- **Default rules for Russia and Iran:** a new Linker sends local sites directly for the country the device is set to: China as before, or Russia, or Iran. When the country is none of these, the app language decides. Your existing rules do not change. **Sites** has **Russian sites** and **Iranian sites** next to **Mainland China sites**. The check on **Sites** and the network diagnosis now try local sites of your country.
- **Adding lines:** a line Linker skips is named by its name or its server, never by its link, which holds its password. Each skipped line says why, in your language. Plain WireGuard `.conf` files import as one line; AmneziaWG files are recognised and named.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.20_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.20_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_macos.dmg)
- **安卓：** [`Linker_v0.7.20_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.20/Linker_v0.7.20_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.20_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.20_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.20_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.20_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.20_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.20_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.20_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版加入了 XHTTP 线路、俄语和波斯语，以及俄罗斯、伊朗的默认规则。

- **XHTTP 线路：** 现在可以用走 XHTTP 传输的 VLESS 线路（REALITY 或 TLS），俄罗斯和伊朗常用。和其他线路一样，粘贴 `vless://` 链接或导入含有它的 Clash/mihomo 配置即可。规则、策略组、测速和流量统计都照常可用。Linker 内置 Xray（MPL-2.0）来连接，不额外开本地端口。在 iPhone 和 iPad 上，内存占用控制在 iOS 允许的范围内。走 XHTTP 的 VMess 和 Trojan 仍会跳过，并说明原因。Mac 上用「增强模式」时，XHTTP 线路需要更新「Linker Helper」：在提示「Linker Helper 是旧版本」时点「立即更新」。路由器（OpenWrt）版不含 XHTTP。
- **俄语和波斯语：** 在「设置」›「语言」里选择，系统是这两种语言时也会自动使用。波斯语从右往左排。这两种语言是机器辅助翻译，欢迎指正。手机 App 稍后跟上。
- **俄罗斯和伊朗的默认规则：** 新装的 Linker 会按设备所在国家让本地网站直连：中国照旧，或者俄罗斯、伊朗。国家不是这三个时按界面语言决定。已有的规则不会改。「网站」里在「中国大陆网站」旁边新增了「俄罗斯网站」和「伊朗网站」。「网站」里的检查和网络诊断也会测试你所在国家的本地网站。
- **添加线路：** 被跳过的线路只显示名字或服务器，不再显示链接（链接里有密码）。每条被跳过的线路都会用你的语言说明原因。普通 WireGuard `.conf` 文件可以作为一条线路导入；AmneziaWG 文件会被识别并说明。

## v0.7.19

**Downloads.**
- **Windows:** [`Linker_v0.7.19_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.19_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_macos.dmg)
- **Android:** [`Linker_v0.7.19_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.19_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.19_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.19_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.19_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.19_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.19_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.19_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes **Automatic (fastest)** follow the speed test you just ran.

- **Automatic uses the fastest line of a speed test:** after **Test speed**, the lines' new times were only shown. Automatic kept the line its own last check had chosen, up to minutes old, and it moves only when a line is clearly better. So the line in use was often not the fastest one on the screen. Now a speed test you start (on the Lines page, in the phone apps or with `linker test`) moves Automatic to the fastest line it measured, when the test included the line in use; a tie stays. The reason reads, for example, "B was fastest in a speed test (B 80 ms, A 300 ms)". Groups that pick by test results choose again from the same numbers. Linker's own background checks still switch only for a clearly better line, so it does not hop between lines. On a Mac in **Enhanced mode**, this needs the updated **Linker Helper**: choose **Update now** when Linker says **The Linker Helper is from an older version**.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.19_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.19_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_macos.dmg)
- **安卓：** [`Linker_v0.7.19_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.19/Linker_v0.7.19_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.19_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.19_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.19_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.19_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.19_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.19_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.19_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让「自动（选最快的）」跟上你刚做的测速。

- **「自动」会用测速最快的线路：** 以前点「测速」后，新的延迟只是显示出来。「自动」还用它自己上次检查选的线路（可能是几分钟前的），而且只在别的线路明显更好时才换。所以正在用的线路常常不是屏幕上最快的那条。现在你发起的测速（「线路」页、手机 App 或 `linker test`）测了当前线路时，「自动」会换到这次测得最快的线路；一样快就不换。原因会写成比如「B 在测速中最快（B 80 ms，A 300 ms）」。按测速结果选线的策略组也会用同一次的结果重新选。Linker 自己在后台的检查仍然只在明显更好时才换，不会来回跳。Mac 上用「增强模式」时需要更新「Linker Helper」：在提示「Linker Helper 是旧版本」时点「立即更新」。

## v0.7.18

**Downloads.**
- **Windows:** [`Linker_v0.7.18_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.18_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_macos.dmg)
- **Android:** [`Linker_v0.7.18_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.18_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.18_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.18_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.18_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.18_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.18_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.18_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes several problems reported on V2EX: backups to 坚果云 (Jianguoyun), slow in-app updates, Windows going back to an old version, and AI assistant model ids. It also adds a choice of how each subscription is updated.

- **WebDAV backups with 坚果云 (Jianguoyun):** every refusal from the server was reported as a wrong user name or password, but 坚果云 also refuses (403) a file written straight into its `/dav/` root, which holds only folders. A wrong password and a refusal now say different things, each with what to check. Given the bare root `https://dav.jianguoyun.com/dav/`, Linker uses a `linker` folder inside it. 坚果云 needs an app password (Account info › Security › Third-party apps), not the account password.
- **Faster in-app updates:** checking for and downloading an update went by your rules, which could send GitHub out directly on a network where it is slow or blocked. Updates now go through the line chosen on Home first, then through Linker by the rules, then directly.
- **Windows: no more going back to an old version:** a desktop shortcut or taskbar pin that still opened the file you first downloaded copied that old version over the newer installed Linker. An older copy now starts the installed Linker instead and says so once. A download from before this release still does it, so delete that old file or its shortcut once, and pin Linker again from the Start menu.
- **AI assistant model ids:** **Model** takes several ids separated by commas. A chat uses the first one the service has. The message now says whether Linker refused an id or the service has no model by that name, with the service's own words (your key removed).
- **Update via, per subscription:** in a subscription's settings (and under **More options** when adding one), **Update via** is **Automatic** (as before) or **System proxy**: through this computer's proxy settings, for example another app's proxy. If the system proxy is Linker itself or not set, the subscription updates automatically and says why.
- **Choose a configuration file:** the button in the import dialog no longer greys out files without a `.conf`, `.yaml`, `.yml` or `.txt` name, such as a sing-box `.json` or a subscription saved without an extension. What is in the file decides how it is read.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.18_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.18_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_macos.dmg)
- **安卓：** [`Linker_v0.7.18_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.18/Linker_v0.7.18_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.18_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.18_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.18_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.18_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.18_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.18_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.18_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修好了 V2EX 上反馈的几个问题：坚果云备份、应用内更新慢、Windows 退回旧版本、AI 助手模型 ID。还可以为每个订阅选更新方式。

- **坚果云 WebDAV 备份：** 以前服务器的任何拒绝都被说成用户名或密码错误。但坚果云的 `/dav/` 根目录只能放文件夹，往里直接写文件也会被拒绝（403）。现在密码错误和被拒绝会分别说明，并提示要检查什么。地址只填根目录 `https://dav.jianguoyun.com/dav/` 时，Linker 会用里面的 `linker` 文件夹。坚果云要用第三方应用密码（账户信息 › 安全选项 › 第三方应用管理），不是账户登录密码。
- **应用内更新更快：** 以前检查和下载更新按你的规则走，在 GitHub 慢或被屏蔽的网络上可能被送去直连。现在先走首页选的线路，再按规则经 Linker，最后直连。
- **Windows 不再退回旧版本：** 以前桌面快捷方式或任务栏图标如果还指向最早下载的文件，打开时会把这个旧版本复制到已安装的新版上。现在旧文件会改为打开已安装的 Linker，并提示一次。这一版之前下载的文件仍会覆盖，请删掉那个旧文件或它的快捷方式，再从开始菜单重新固定 Linker。
- **AI 助手模型 ID：**「模型」可以填多个 ID，用逗号分隔，对话会用服务商有的第一个。出错时会说明是 Linker 不接受这个 ID，还是服务商没有这个模型，并附上服务商自己的说明（已去掉密钥）。
- **每个订阅的更新方式：** 在订阅的设置里（添加订阅时在「更多选项」里），「更新方式」可以选「自动」（和以前一样）或「系统代理」：经这台电脑的代理设置，比如另一个应用的代理。如果系统代理就是 Linker 或没有设置，就按自动更新，并说明原因。
- **选择配置文件：** 导入对话框里的「选择配置文件」不再把不是 `.conf`、`.yaml`、`.yml`、`.txt` 结尾的文件变灰，比如 sing-box 的 `.json` 或没有扩展名的订阅文件。按文件内容决定怎么读取。

## v0.7.17

**Downloads.**
- **Windows:** [`Linker_v0.7.17_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.17_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_macos.dmg)
- **Android:** [`Linker_v0.7.17_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.17_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.17_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.17_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.17_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.17_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.17_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.17_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release reaches subscriptions your network blocks, and lets Windows block chosen apps while Linker is off.

- **Blocked subscription addresses update (V2EX):** when a subscription could not be downloaded directly, Linker asked again through itself, but a rule (such as `MATCH,DIRECT`, or one for the provider's domain) could send that request out directly again, where it failed. The retry now always goes through the line chosen on Home, whatever the rules say. So when your network blocks your provider's address, add a line that works, connect, and update the subscription. Your apps and the proxy port keep the rules.
- **Windows: block an app when Linker is off:** on the **Apps** page, the lock button at the end of an app's row has **Block when Linker is off**. That app then reaches only this computer and your local network (printers, NAS) unless Linker is running and carrying its traffic: before Linker starts, and after it quits or crashes. Uninstalling Linker removes the block. With the system proxy, an app that ignores it has no network even while Linker runs; turn on **Enhanced mode** to let it through. An app set to Direct can't be blocked. Changing it asks Windows for administrator rights. It is off for every app until you turn it on. macOS will follow.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.17_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.17_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_macos.dmg)
- **安卓：** [`Linker_v0.7.17_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.17/Linker_v0.7.17_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.17_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.17_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.17_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.17_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.17_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.17_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.17_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版能更新被网络屏蔽的订阅地址，Windows 上还能在 Linker 未运行时让选定的 App 断网。

- **被屏蔽的订阅地址能更新了（V2EX）：** 订阅直接下载失败时，Linker 会通过自己再试一次，但规则（比如 `MATCH,DIRECT`，或者服务商域名的规则）可能又把这次请求送去直连，于是又失败。现在重试一律走首页选的线路，不管规则怎么写。所以网络屏蔽了服务商的地址时：先添加一条能用的线路并连接，再更新订阅。你的 App 和代理端口照常按规则走。
- **Windows：Linker 未运行时让 App 断网：** 在「应用」页，App 那一行末尾的锁按钮里有「Linker 未运行时断网」。打开后，除非 Linker 正在运行并帮它转发，这个 App 只能访问本机和局域网（打印机、NAS）：Linker 启动前、退出或崩溃后都一样。卸载 Linker 会解除断网。系统代理模式下，不走系统代理的 App 在 Linker 运行时也无法联网，打开「增强模式」就能通过 Linker 联网。选了「直连」的 App 不能设置。更改时 Windows 会要管理员权限。默认所有 App 都不开。Mac 版随后推出。

## v0.7.16

**Downloads.**
- **Windows:** [`Linker_v0.7.16_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.16_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_macos.dmg)
- **Android:** [`Linker_v0.7.16_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.16_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.16_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.16_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.16_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.16_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.16_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.16_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes internal sites behind a company VPN.

- **Internal sites through a VPN connect (#445):** with a VPN such as Tunnelblick, OpenVPN or a corporate client, an internal address (for example `10.16.x.x`) set to direct timed out through Linker. Linker sent the connection out over Wi-Fi instead of through the VPN, even when the address worked without Linker. Direct connections now follow the system's routes: with the system proxy, as for any other app; in **Enhanced mode**, through the interface the system routes the address to (the VPN's), never back into Linker. With the system proxy, that also means connections to your lines go through a full-tunnel VPN when one is on, as other apps' do.
- **Internal names in Enhanced mode (#445):** names that go direct are now looked up as the system does. The hosts file comes first (`/etc/hosts`, Windows' `hosts`). Then come, on a Mac, the DNS servers a VPN sets for its internal domains (`scutil --dns`). Every other name goes to the network's DNS server, as before. On a Mac, this needs the updated **Linker Helper**: Linker asks for it when you turn **Enhanced mode** on, or choose **Update now** when it says **The Linker Helper is from an older version**.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.16_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.16_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_macos.dmg)
- **安卓：** [`Linker_v0.7.16_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.16/Linker_v0.7.16_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.16_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.16_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.16_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.16_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.16_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.16_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.16_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修好了公司 VPN 后面的内网网站。

- **通过 VPN 访问内网能连上了（#445）：** 开着 Tunnelblick、OpenVPN 或公司 VPN 客户端时，设为直连的内网地址（比如 `10.16.x.x`）通过 Linker 会超时，因为 Linker 把连接从 Wi-Fi 发出去，而不是走 VPN，即使不经过 Linker 能访问。现在直连跟随系统路由：系统代理模式下和其他 App 一样；「增强模式」下走系统给这个地址选的网卡（也就是 VPN 的），不会绕回 Linker 自己。系统代理模式下这也意味着：开着全局 VPN 时，连到线路的连接也会和其他 App 一样走 VPN。
- **「增强模式」下的内网域名（#445）：** 直连的域名现在和系统一样解析：先查 hosts 文件（`/etc/hosts`、Windows 的 `hosts`），在 Mac 上再用 VPN 为内网域名设置的 DNS（`scutil --dns` 里能看到），其余域名和以前一样交给网络的 DNS。Mac 上需要更新「Linker Helper」：开启「增强模式」时 Linker 会提示，或者在提示「Linker Helper 是旧版本」时点「立即更新」。

## v0.7.15

**Downloads.**
- **Windows:** [`Linker_v0.7.15_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.15_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_macos.dmg)
- **Android:** [`Linker_v0.7.15_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.15_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.15_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.15_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.15_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.15_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.15_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.15_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release stops the Windows app from running hidden PowerShell, which security software such as Huorong blocks or warns about.

- **Windows: no more hidden PowerShell (V2EX):** Linker used a hidden PowerShell window to make its Start menu shortcut, to finish an in-app update and to read app icons, and security software blocked it or warned about Linker because of it. These now use Windows directly. Links in the app open with Windows' own handler, and uninstalling no longer starts `cmd.exe`. The update from v0.7.14 or older to this version still runs the old version's script once; updates after that start no script.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.15_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.15_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_macos.dmg)
- **安卓：** [`Linker_v0.7.15_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.15/Linker_v0.7.15_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.15_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.15_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.15_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.15_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.15_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.15_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.15_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Windows 版不再调用隐藏的 PowerShell。火绒等安全软件会拦截它，或因此对 Linker 报警。

- **Windows：不再调用隐藏的 PowerShell（V2EX）：** 以前 Linker 创建开始菜单快捷方式、完成应用内更新、读取 App 图标时，会在后台开一个隐藏的 PowerShell，会被安全软件拦截或报警。现在这些都直接调用 Windows 的接口。App 里的链接改用 Windows 自己的方式打开，卸载时也不再启动 `cmd.exe`。从 v0.7.14 或更早版本更新到这一版时，旧版本的脚本还会运行这一次；之后的更新不再运行任何脚本。

## v0.7.14

**Downloads.**
- **Windows:** [`Linker_v0.7.14_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.14_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_macos.dmg)
- **Android:** [`Linker_v0.7.14_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.14_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.14_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.14_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.14_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.14_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.14_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.14_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes lines on a Tailscale network, long line names on Android, and more.

- **Lines on your tailnet connect (V2EX):** a line whose server is a Tailscale address (`100.x.y.z`) could not connect, because Linker sent its connection out of the physical network instead of through Tailscale. It now goes through Tailscale, with the system proxy and in enhanced mode. Tailscale's own names (MagicDNS) still need a `dns.policy` entry, as before.
- **Android: long line names show in full (V2EX):** on Lines, on the group pages and in Home's line card, a long name now wraps to two lines instead of being cut to the same "Japan Premiu…" for every line. The **Current** tag moved to the second row.
- **Android: system apps in Per-app VPN (V2EX):** the app list has a **Show system apps** switch, for apps without an icon on the home screen such as Google Play services.
- **Lines: why Test speed is grey:** while Linker is off, **Test speed** and **Check services** say why on hover, keyboard focus or tap, such as "Turn Linker on to test speed."
- **Policy groups: long names no longer push Via off the table (V2EX):** in **All nodes**, a long line, server or subscription name ends in "…" (the full text on hover), and the **Via** menu and the buttons stay in view.
- **Backup & restore** names every recovery point in your language, including those the **AI assistant** saves before a change.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.14_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.14_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_macos.dmg)
- **安卓：** [`Linker_v0.7.14_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.14/Linker_v0.7.14_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.14_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.14_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.14_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.14_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.14_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.14_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.14_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修好了 Tailscale 网络里的线路、安卓上的长线路名，还有几处小问题。

- **Tailscale 网络里的线路能连上了（V2EX）：** 服务器是 Tailscale 地址（`100.x.y.z`）的线路之前连不上，因为 Linker 把它的连接从物理网卡发出去，而不是走 Tailscale。现在会走 Tailscale，系统代理和增强模式下都可以。Tailscale 自己的域名（MagicDNS）和以前一样，仍需要在 `dns.policy` 里设置。
- **安卓：长线路名能看全了（V2EX）：** 「线路」页、策略组页和首页的线路卡片里，名字太长时会换到第二行，不再都被截成一样的「Japan Premiu…」。「当前」标签挪到了第二行。
- **安卓：「按应用 VPN」能选系统 App 了（V2EX）：** App 列表多了「显示系统 App」开关，可以选桌面上没有图标的 App，比如 Google Play 服务。
- **「线路」页：说明测速为什么是灰的：** Linker 没开时，鼠标悬停、键盘选中或点一下「测速」「检测服务」，会说明原因，比如「请先开启 Linker 再测速。」
- **「策略组」：长名字不再把「经由」挤出表格（V2EX）：** 「全部节点」里线路名、服务器或订阅名太长时以「…」结尾（鼠标悬停看全文），「经由」菜单和按钮一直显示。
- **「配置备份」** 里每个恢复点的原因都用你选的语言显示了，包括「AI 助手」修改前保存的那些。

## v0.7.13

**Downloads.**
- **Windows:** [`Linker_v0.7.13_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.13_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_macos.dmg)
- **Android:** [`Linker_v0.7.13_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.13_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.13_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.13_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.13_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.13_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.13_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.13_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds subscriptions that only answer some apps, a password for devices on your network, and smoother page switches.

- **Subscriptions that answer only some apps can be added:** some providers' links (often `…/api/v1/client/…`) send a web page or a notice instead of the line list when they don't recognise the app, so adding them failed with "That address does not return a subscription" while Clash imported them. When Linker's own request gets no subscription, it now asks again as Clash Verge, mihomo, Clash Meta for Android and v2rayN, and keeps the one that works for later updates. When none works, the error says what came back (a web page, JSON or nothing). **Add subscription** also has an optional User-Agent under **More options**, which opens by itself after a failed add.
- **A password for devices on your network (#426):** under **Allow devices on your network** in Settings, **Require a password** asks phones and other computers for a username and password before they use the proxy ports. This computer needs none, and devices using gateway mode or enhanced mode are not asked. The **Devices** page shows the username; **Show password and QR code** shows the rest. Android's Wi-Fi proxy has no password field, so use an app that takes proxy links there. CLI: `linker settings set --lan-user <name> --lan-password -` (reads it from stdin) and `--clear-lan-password`.
- **Smoother page switches:** pages you have already opened show their last data at once instead of a loading line, a slow first load shows the page's outline, and switching pages fades briefly.
- **Notices on Lines can be closed:** the line counting hand-added lines that failed the last test, and the card about hand-added copies of subscription lines, have a × and stay closed for the same lines.
- **Backup & restore** shows "before removing duplicate lines" in Chinese too.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.13_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.13_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_macos.dmg)
- **安卓：** [`Linker_v0.7.13_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.13/Linker_v0.7.13_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.13_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.13_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.13_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.13_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.13_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.13_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.13_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版支持只认部分客户端的订阅，局域网连接可以设密码，切换页面也更顺。

- **只对部分客户端返回订阅的机场也能添加了：** 有些机场的链接（常见是 `…/api/v1/client/…`）遇到不认识的客户端会返回网页或提示，而不是线路列表，于是添加时报「这个地址返回的不是订阅内容」，Clash 却能导入。现在 Linker 自己的请求拿不到订阅时，会再以 Clash Verge、mihomo、Clash Meta for Android 和 v2rayN 的身份请求，并记住能用的那个，之后更新也用它。都不行时，错误会说明返回的是什么（网页、JSON 或空内容）。「添加订阅」的「更多选项」里也可以填 User-Agent，添加失败后会自动展开。
- **局域网连接可以设密码（#426）：** 「设置」里「允许局域网设备连接」下面新增「需要密码」，打开后手机和其他电脑要先填用户名和密码才能用代理端口。这台电脑自己不需要，用网关模式或增强模式的设备也不受影响。「设备」页显示用户名，点「显示密码和二维码」才显示其余信息。安卓的 Wi-Fi 代理没有密码栏，请用能填代理链接的应用。命令行：`linker settings set --lan-user <名字> --lan-password -`（从标准输入读）和 `--clear-lan-password`。
- **切换页面更顺：** 打开过的页面直接显示上次的内容，不再闪一下「加载中」；第一次加载慢时先显示页面的轮廓；切换时有短暂的淡入。
- **「线路」页的提示可以关掉：** 「手动线路上次测速没连通」那一行和「手动线路与订阅重复」的卡片多了 ×，关掉后同样的线路不再出现。
- **「配置备份」** 里「去掉重复线路前」这条原因也显示中文了。

## v0.7.12

**Downloads.**
- **Windows:** [`Linker_v0.7.12_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.12_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_macos.dmg)
- **Android:** [`Linker_v0.7.12_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.12_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.12_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.12_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.12_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.12_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.12_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.12_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes removing duplicate lines.

- **Remove the hand-added copies works again:** when a group listed hand-added lines and also used the subscriptions they came from, removing the copies failed with `sing-box: … duplicate tag`. Nothing was changed when that happened. It now works, and a group never lists the same line twice, however it got there. If you saw the error, run it again.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.12_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.12_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_macos.dmg)
- **安卓：** [`Linker_v0.7.12_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.12/Linker_v0.7.12_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.12_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.12_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.12_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.12_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.12_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.12_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.12_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修好了去掉重复线路。

- **「去掉重复的手动线路」恢复正常：** 如果某个策略组既单独列出了手动添加的线路，又引用了这些线路所在的订阅，去掉重复时会报 `sing-box: … duplicate tag`，当时配置并没有被改动。现在可以正常去掉，而且无论怎么来的，一个组里不会再重复列出同一条线路。之前遇到这个报错的，再点一次就行。

## v0.7.11

**Downloads.**
- **Windows:** [`Linker_v0.7.11_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.11_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_macos.dmg)
- **Android:** [`Linker_v0.7.11_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.11_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.11_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.11_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.11_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.11_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.11_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.11_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release steadies the menu bar on macOS and explains why the system proxy can't be turned on.

- **The menu bar icon stays put (macOS):** with the speed shown in the menu bar, its width now stays the same as the numbers change, so the icon and the ones beside it no longer shift left and right.
- **When only an administrator may change the system proxy (macOS):** on a standard account, or with "Require an administrator password to access system-wide settings" on, turning on the system proxy used to show networksetup's raw error. Linker now says that macOS lets only an administrator change it, and what to do: turn on **Enhanced mode** (it needs no system proxy), use an administrator account, or turn that setting off in System Settings › Privacy & Security › Advanced. `linker sysproxy enable` fails with the reason code `sysproxy.admin`; `linker core start --system-proxy` still starts the core and prints the reason as a warning.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.11_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.11_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_macos.dmg)
- **安卓：** [`Linker_v0.7.11_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.11/Linker_v0.7.11_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.11_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.11_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.11_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.11_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.11_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.11_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.11_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 macOS 菜单栏不再跳动，并说明系统代理为什么打不开。

- **菜单栏图标不再左右跳（macOS）：** 在菜单栏显示网速时，宽度不随数字变化，图标和旁边的图标不会再左右移动。
- **只有管理员能改系统代理时（macOS）：** 在标准账户上，或开了「访问系统范围的设置时需要管理员密码」时，打开系统代理以前只显示 networksetup 的原始报错。现在 Linker 会说明 macOS 只允许管理员更改，并告诉你怎么办：打开「增强模式」（它不需要系统代理），换用管理员账户，或在「系统设置 › 隐私与安全性 › 高级」里关掉那个选项。`linker sysproxy enable` 会以原因代码 `sysproxy.admin` 失败；`linker core start --system-proxy` 照常启动核心，原因作为警告打印。

## v0.7.10

**Downloads.**
- **Windows:** [`Linker_v0.7.10_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.10_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_macos.dmg)
- **Android:** [`Linker_v0.7.10_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.10_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.10_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.10_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.10_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.10_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.10_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.10_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release reads sing-box subscriptions and fixes which group global mode uses.

- **sing-box subscriptions:** a provider's sing-box (JSON) subscription link now works, and a sing-box config can be pasted into **Add** on the Lines page (V2EX #277). Each proxy outbound becomes a line: Shadowsocks, VMess, VLESS (REALITY included), Trojan, Hysteria 2 and 1, TUIC, AnyTLS, Snell, SSH, SOCKS5, HTTP and WireGuard, with TLS and the ws, gRPC, HTTP and HTTPUpgrade transports, and Shadowsocks behind ShadowTLS. Outbounds that are not proxies, such as `selector`, `urltest`, `direct` and `block`, are left out; anything Linker can't use is listed with the reason.
- **Global mode follows Home:** with no `global` setting, global mode used the first group in the profile, which could be an automatic group listed before your main group, so switching to global changed your exit without saying so (#415). It now uses the main group, the line chosen on Home, as the Apps and Sites pages already said. A `global:` you set yourself works as before.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.10_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.10_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_macos.dmg)
- **安卓：** [`Linker_v0.7.10_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.10/Linker_v0.7.10_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.10_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.10_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.10_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.10_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.10_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.10_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.10_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版能读 sing-box 订阅，并修正了全局模式用哪个组。

- **sing-box 订阅：** 机场的 sing-box（JSON）订阅链接现在可以直接添加，sing-box 配置也能粘贴进「线路」页的「添加」（V2EX #277）。每个代理出站变成一条线路：Shadowsocks、VMess、VLESS（含 REALITY）、Trojan、Hysteria 2 和 1、TUIC、AnyTLS、Snell、SSH、SOCKS5、HTTP 和 WireGuard，TLS 以及 ws、gRPC、HTTP、HTTPUpgrade 传输都能读，ShadowTLS 后面的 Shadowsocks 也可以。`selector`、`urltest`、`direct`、`block` 这类不是代理的出站会略过；Linker 用不了的会列出原因。
- **全局模式跟随首页：** 没设置 `global` 时，全局模式以前用配置里的第一个组，如果自动组排在主组前面，切到全局后出口会悄悄变掉（#415）。现在改用主组，也就是首页选的线路，和「应用」「网站」页的说明一致。自己写了 `global:` 的照旧。

## v0.7.9

**Downloads.**
- **Windows:** [`Linker_v0.7.9_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.9_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_macos.dmg)
- **Android:** [`Linker_v0.7.9_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.9_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.9_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.9_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.9_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.9_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.9_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.9_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release cleans up lines you added by hand that a subscription also has, lets each subscription send its own User-Agent, lets Remote DNS skip the proxy, and makes menus easier to see.

- **Duplicate lines:** a line you added by hand that is the same as a line in one of your subscriptions (every setting but the name) is now listed once, under its subscription, and **Added by hand** keeps only lines that are really yours (#397). The Lines page says how many such copies there are and offers **Remove the hand-added copies**: groups, rules and your current choice switch to the subscription's line, a recovery point is saved first, and you can undo. Importing a Clash or Surge config, or pasting lines, no longer copies lines your subscriptions already have. On the command line, `linker node duplicates` lists them and `linker node dedupe` removes them.
- **A User-Agent for each subscription:** some providers answer only certain clients. Each subscription's settings now have a **User-Agent** field; left empty, Linker sends its own, as before (#402). After you save a new one, Linker downloads the subscription again with it. Importing a Clash config takes a provider's `header` `User-Agent`, otherwise the config's `global-ua`. Command line: `linker sub set --name <name> --user-agent "<value>"`.
- **Remote DNS can skip the proxy:** **Settings** has a new row under **Remote DNS**, **Reach remote DNS**, with **Through proxy** (the default, as before) or **Direct**, for a resolver you can reach yourself, such as mosdns on your router or a DoH server on your network (#412). A remote DNS server on 127.0.0.1 or ::1 is always asked directly: through a proxy it could never answer. Also `dns.remote_detour: direct` in the profile, or `linker settings set --dns-remote-detour direct`.
- **Menus and popovers are easier to see:** the **Filters** popover, the line and route menus, the region "more" popover, hover notes and request details on narrow windows have a clear border and shadow like the notices, and a lighter background in dark mode.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.9_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.9_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_macos.dmg)
- **安卓：** [`Linker_v0.7.9_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.9/Linker_v0.7.9_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.9_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.9_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.9_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.9_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.9_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.9_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.9_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版清理了和订阅重复的手动线路，每个订阅可以单独设置 User-Agent，远程 DNS 可以不走代理，菜单和弹层也更容易看清。

- **重复的线路：** 手动添加的线路如果和某个订阅里的线路完全一样（除了名字），现在只在订阅下面显示一次，「手动添加」里只留真正自己加的（#397）。「线路」页会说有几条这样的线路，并提供「去掉重复的手动线路」：策略组、规则和当前选择改用订阅里的那条，会先存一个恢复点，可以撤销。导入 Clash 或 Surge 配置、粘贴线路时，也不会再复制订阅里已有的线路。命令行：`linker node duplicates` 列出，`linker node dedupe` 去掉。
- **每个订阅可以设 User-Agent：** 有的机场只认特定客户端。订阅的设置里多了「User-Agent」一栏，留空时和以前一样用 Linker 自己的（#402）。保存新的 User-Agent 后会马上用它重新下载订阅。导入 Clash 配置时，订阅的 `header` 里的 `User-Agent` 优先，没有就用配置里的 `global-ua`。命令行：`linker sub set --name <订阅名> --user-agent "<值>"`。
- **远程 DNS 可以不走代理：** 「设置」里「远程 DNS」下面多了一行「远程 DNS 怎么连」，可选「走代理」（默认，和以前一样）或「直连」，适合自己能直接连上的解析器，比如路由器上的 mosdns、局域网里的 DoH（#412）。填在 127.0.0.1 或 ::1 上的远程 DNS 总是直连，因为走代理永远问不到。配置文件里是 `dns.remote_detour: direct`，命令行是 `linker settings set --dns-remote-detour direct`。
- **菜单和弹层更容易看清：** 「筛选」弹层、线路和路线的菜单、地区「更多」弹层、悬停说明和窄窗口里的请求详情，都和提示一样有了清楚的边框和阴影，深色模式下底色也亮一些。

## v0.7.8

**Downloads.**
- **Windows:** [`Linker_v0.7.8_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.8_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_macos.dmg)
- **Android:** [`Linker_v0.7.8_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.8_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.8_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.8_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.8_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.8_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.8_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.8_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes Linker faster with large profiles and with many connections, makes the programs about 19 MiB smaller, and fixes the Mac Help menu reported on V2EX.

- **Large profiles start and apply changes about twice as fast:** Linker built the whole configuration twice, once to check it and once to start the core. It now starts the copy it checked. With a profile of 10,000 rules, starting went from 3.8 to 2.2 seconds and applying a rule change from 6.0 to 2.7 seconds. A configuration with a mistake is still refused before anything changes.
- **New connections open faster:** outside enhanced mode, Linker looked up which app opened each connection before routing it, which cost about a millisecond each. It now looks the app up just after, unless a rule needs it first. About 50% more new connections per second, and each adds about 1 ms instead of 2 ms. **Requests** and app statistics still show the app. In a heavy burst, a connection shorter than about 0.1 seconds may show no app.
- **Smaller programs:** the AI assistant now talks to Anthropic's API directly instead of through its SDK, so each Linker program is about 19 MiB smaller (the Linux command-line tool went from 67.5 to 48.9 MiB). The assistant works as before.
- **Mac: Help opens Linker's help in your browser:** **Help › Learn More** opened the website of the framework Linker is built with inside Linker's window, with no way back (V2EX #261). The Help menu now has one item, **Linker Help**, which opens Linker's README in your browser, and every menu follows the language chosen in Settings. Links to other websites in Linker open in your browser too, and a link or file dropped on the window no longer replaces the page.
- **Lines: the filter row stays at the top:** on the Lines page, the row with the region filter, search and **Filters** stays at the top while the list scrolls. Changing a filter or the search while scrolled down shows the new list from the start.
- **Notices are easier to see:** the notices in the bottom-right corner have a clear border and shadow, and in dark mode a lighter background, so they no longer blend into the cards under them. Error titles use the normal text colour with a red icon.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.8_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.8_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_macos.dmg)
- **安卓：** [`Linker_v0.7.8_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.8/Linker_v0.7.8_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.8_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.8_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.8_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.8_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.8_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.8_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.8_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Linker 在配置很大、连接很多时更快，程序小了约 19 MiB，并修复了 V2EX 上反馈的 Mac「帮助」菜单问题。

- **大配置启动和改设置快了一倍左右：** 以前 Linker 会把整份配置构建两次，一次用来检查，一次用来启动核心。现在直接启动检查过的那一份。一份 10,000 条规则的配置，启动从 3.8 秒降到 2.2 秒，改一条规则生效从 6.0 秒降到 2.7 秒。有错误的配置照样会在改动前被拦下。
- **新连接打开得更快：** 不在增强模式时，Linker 以前在给每个连接选路之前先查是哪个 App 发起的，每次要 1 毫秒左右。现在改成选路之后再查，除非某条规则要先知道 App。每秒能新建的连接多了约 50%，每个连接多出的延迟从 2 毫秒左右降到 1 毫秒左右。「请求」和 App 统计照样显示是哪个 App。连接特别密集时，不到 0.1 秒就结束的连接可能显示不出 App。
- **程序更小：** AI 助手改成直接调用 Anthropic 的 API，不再用它的 SDK，所以每个 Linker 程序都小了约 19 MiB（Linux 命令行工具从 67.5 MiB 降到 48.9 MiB）。助手用起来和以前一样。
- **Mac：「帮助」在浏览器里打开 Linker 的说明：** 以前「Help › Learn More」会在 Linker 窗口里打开 Linker 所用框架的网站，而且回不去（V2EX #261）。现在「帮助」菜单只有一项「Linker 帮助」，在浏览器里打开 Linker 的 README，所有菜单也跟随设置里选的语言。Linker 里指向其他网站的链接同样在浏览器里打开，拖到窗口上的链接或文件也不会再把页面替换掉。
- **线路页：筛选行固定在顶部：** 在「线路」页往下滚动列表时，地区筛选、搜索和「筛选」这一行会固定在顶部。滚到中间时改筛选或搜索，会从新列表的开头显示。
- **提示更容易看清：** 右下角的提示有了清楚的边框和阴影，深色模式下底色也亮一些，不再和下面的卡片混在一起。出错提示的标题改成正文颜色加红色图标。

## v0.7.7

**Downloads.**
- **Windows:** [`Linker_v0.7.7_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.7_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_macos.dmg)
- **Android:** [`Linker_v0.7.7_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.7_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.7_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.7_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.7_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.7_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.7_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.7_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes a crash in the Android assistant and four problems reported on V2EX, and Android can add the automatic group from the Lines page.

- **Android: the assistant no longer crashes on some errors:** when the model service refused the API key, answered with an error, or the month's budget was used up, opening the assistant closed the app (#398). It now shows the error.
- **Mac: Linker no longer keeps a system process busy:** with the Linker Helper installed, Linker asked macOS for the Helper's state every second, and `backgroundtaskmanagementd` used around 40% CPU while Linker was open. It now asks at most every 15 seconds, and right after you install or approve the Helper.
- **An update download that is cut off picks up where it stopped:** changing an app's route (or a rule or a line) restarts Linker's core, which cut a running update download, and it then started over directly. It now resumes through Linker once the core is back, and the whole file is still checked against `SHA256SUMS`.
- **With IPv6 off, enhanced mode lets Linker's own connections through:** subscription, update and rule-list downloads from a host reached over IPv6 no longer fail; other apps are still refused IPv6 as before. A provider that has only an IPv6 address still needs IPv6 turned on.
- **Android: lines that seemed gone come back:** when the main group had been made automatic (possible in earlier versions or in an imported config), the Lines page showed no lines and did not say why. It now says your lines are all still there and offers **Show my lines**, which makes the group one to pick lines in again and puts it on a new automatic group, as on the desktop.
- **Android: add Automatic (fastest) from the Lines page:** when the main group has no automatic group and you have at least two lines, the Lines page offers **Automatic (fastest)** with **Add**, as on the desktop. Once added it is a compact row like a line.
- **Android: going back keeps your place:** returning from a subpage of Settings, Rules or Lines no longer jumps to the top.
- **Connecting an agent downloads the CLI:** the setup guide that **Connect your agent in one step** gives an agent now downloads the `linker` command-line tool from the latest release and checks it against `SHA256SUMS`, on Windows too, instead of installing Go and building it.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.7_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.7_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_macos.dmg)
- **安卓：** [`Linker_v0.7.7_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.7/Linker_v0.7.7_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.7_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.7_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.7_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.7_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.7_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.7_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.7_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了安卓 AI 助手的一个闪退和 V2EX 上反馈的四个问题，安卓也可以在线路页添加自动组了。

- **安卓：AI 助手遇到某些错误不再闪退：** 模型服务拒绝了 API 密钥、返回了错误，或者本月预算用完时，打开 AI 助手会直接闪退（#398）。现在会正常显示错误原因。
- **Mac：Linker 不再让系统进程一直忙：** 装了 Linker Helper 时，Linker 每秒都向 macOS 查询一次 Helper 的状态，导致 Linker 开着时 `backgroundtaskmanagementd` 一直占用 40% 左右的 CPU。现在最多每 15 秒查询一次，安装或批准 Helper 后会马上刷新。
- **更新下载中断后接着下载：** 改某个 App 的线路（或规则、线路）会让 Linker 重启核心，正在进行的更新下载会被打断，然后改成直连从头下载。现在等核心恢复后通过 Linker 接着下载，下载完仍会用 `SHA256SUMS` 校验整个文件。
- **关闭 IPv6 时，增强模式放行 Linker 自己的连接：** 从走 IPv6 的地址下载订阅、更新和规则列表不再失败；其他 App 的 IPv6 连接照旧拒绝。只有 IPv6 地址的服务商，仍需要打开 IPv6。
- **安卓：「消失」的线路回来了：** 主组以前被改成了自动组时（旧版本或导入的配置可能这样），线路页一条线路都不显示，也不说明原因。现在会提示线路都还在，并给出「恢复线路列表」，点一下就把它变回可以选线路的组，再放到一个新的自动组上，和电脑版一样。
- **安卓：在线路页添加「自动（选最快的）」：** 主组里没有自动组、且至少有两条线路时，线路页会显示「自动（选最快的）」和「添加」，和电脑版一样。添加后它是和线路一样的一行。
- **安卓：返回时保持原来的位置：** 从「设置」「规则」「线路」的子页面返回，不再跳回顶部。
- **接入 Agent 时直接下载命令行：** 「一步接入你的 Agent」给 AI 的接入说明，现在会从最新版本下载 `linker` 命令行并用 `SHA256SUMS` 校验，Windows 上也一样，不再让 AI 安装 Go 从源码编译。

## v0.7.6

**Downloads.**
- **Windows:** [`Linker_v0.7.6_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.6_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_macos.dmg)
- **Android:** [`Linker_v0.7.6_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.6_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.6_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.6_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.6_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.6_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.6_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.6_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release helps people who use [Magpie](https://github.com/yetone/magpie) and tidies the Lines page.

- **Magpie gets a port of its own:** when Magpie runs on your computer, the Apps page offers **Give Magpie a port of its own**. Pick a line and click **Create port**: Linker opens a local proxy port for it. Paste the address into the proxy setting of a provider or key in Magpie, and those connections take that line. The card copies the address, changes the line and removes the port. Linker does not read or change Magpie's settings or keys. Without Magpie the card does not show, and **×** closes it for good. See [docs/magpie.md](docs/magpie.md).
- **See which lines work with ChatGPT, Claude and Gemini when routing AI tools:** on the Sites page, the line menu of **AI tools** shows the last service check under each line. If nothing was checked yet, it says so and offers **Check now**; nothing is sent before you click.
- **Automatic (fastest) on the Lines page is a row:** it is as tall as a line and stays first; with no automatic group, **Add** sits on the same row. When it is chosen, the top of its outline is no longer cut off.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.6_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.6_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_macos.dmg)
- **安卓：** [`Linker_v0.7.6_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.6/Linker_v0.7.6_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.6_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.6_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.6_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.6_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.6_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.6_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.6_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版方便用 [Magpie](https://github.com/yetone/magpie) 的用户，也整理了线路页。

- **给 Magpie 一个专用端口：** 电脑上运行着 Magpie 时，「应用」页会出现「给 Magpie 一个专用端口」。选好线路，点「创建端口」，Linker 就为它开一个本机代理端口。把地址粘贴到 Magpie 里服务商或密钥的代理设置，这些连接就走这条线路。卡片上可以复制地址、换线路、删除端口。Linker 不会读取或修改 Magpie 的设置和密钥。没装 Magpie 不会出现这张卡片，点「×」可以永久关掉。详见 [docs/magpie.md](docs/magpie.md)。
- **给「AI 工具」选线路时，能看到哪些线路能用 ChatGPT、Claude 和 Gemini：** 在「网站」页打开「AI 工具」的线路菜单，每条线路下面显示上次的服务检测结果。还没检测过的话，会提示一句并给一个「现在检测」按钮；点之前不会发出任何请求。
- **线路页的「自动（选最快的）」变成一行：** 和线路一样高，仍然排在最前；没有自动组时，「添加」就在这一行上。选中后外框顶部不再被裁掉。

## v0.7.5

**Downloads.**
- **Windows:** [`Linker_v0.7.5_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.5_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_macos.dmg)
- **Android:** [`Linker_v0.7.5_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.5_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.5_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.5_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.5_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.5_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.5_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.5_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes settings that a change of another setting put back.

- **The accent colour stays when you change another setting right after it:** every change on the Settings page sent back all the settings as the page had loaded them, so choosing an accent colour and then turning a switch put the previous colour back. A setting changed in another window or with the `linker` command could be undone the same way, and so could one changed while clicking **Allow LAN access** on the Devices page. Now only the setting you change is sent.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.5_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.5_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_macos.dmg)
- **安卓：** [`Linker_v0.7.5_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.5/Linker_v0.7.5_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.5_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.5_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.5_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.5_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.5_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.5_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.5_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修正改别的设置时把刚改的设置还原的问题。

- **改完主题色马上改别的设置，主题色不再被改回去：** 设置页每改一项，都会把页面打开时的全部设置一起发回去，所以选了主题色再动一个开关，主题色就回到了原来的颜色。在另一个窗口或用 `linker` 命令改的设置，也会这样被还原；在「设备」页点「允许局域网连接」时也一样。现在只发送你改的那一项。

## v0.7.4

**Downloads.**
- **Windows:** [`Linker_v0.7.4_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.4_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_macos.dmg)
- **Android:** [`Linker_v0.7.4_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.4_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.4_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.4_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.4_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.4_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.4_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.4_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes lines that seemed to vanish when the main policy group was made automatic, and how the Android Apps page shows an app's own route.

- **Lines no longer vanish when the main group is made automatic:** changing the main group (Proxy by default) to automatic on the Policy groups page left the Lines page, Home and the tray with no group to choose a line in, so the Lines page showed no lines at all, although they were all still there. Adding the subscription again said its name was taken, and under a new name its lines still did not show. "Automatic" could also send everything directly, since the group's DIRECT member often answered the speed test first. Now the main group keeps its list of lines and an automatic group inside it, without DIRECT, picks the line until you choose one. If this already happened to you, the Lines page says your lines are all still there: click **Show my lines**.
- **Android: an app's own route shows after a restart:** after Linker restarted, an app you had sent through a line of its own showed "Home choice" on the Apps page until it connected again, although its route still applied. It now shows its route straight away.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.4_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.4_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_macos.dmg)
- **安卓：** [`Linker_v0.7.4_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.4/Linker_v0.7.4_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.4_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.4_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.4_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.4_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.4_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.4_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.4_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修正把主策略组改成「自动」后线路像是不见了的问题，以及安卓应用页显示应用单独线路的问题。

- **主组改成自动后线路不再「消失」：** 在「策略组」页把主组（默认叫 Proxy）改成自动后，线路页、首页和托盘找不到可以选线路的组，线路页一条线路都不显示，其实线路都还在。再添加同一个订阅会提示名称已存在，换个名字加进来也还是看不到。「自动」还可能让流量全部直连，因为组里的 DIRECT 测速往往最快。现在主组保留线路列表，由里面一个不含 DIRECT 的自动组来选线路，你随时可以手动选。已经遇到这个问题的，线路页会提示「你的线路都还在」，点「恢复线路列表」即可。
- **安卓：重启后照常显示应用的单独线路：** Linker 重启后，单独选过线路的应用在重新联网之前，应用页会显示成「跟首页」，其实它的线路一直有效。现在重启后马上显示原来的选择。

## v0.7.3

**Downloads.**
- **Windows:** [`Linker_v0.7.3_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.3_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_macos.dmg)
- **Android:** [`Linker_v0.7.3_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.3_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.3_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.3_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.3_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.3_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.3_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.3_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes the downloads smaller. Nothing else changes.

- **Smaller downloads:** the Android app for phones is 31 MiB instead of 82 MiB (the one for any device 53 MiB instead of 158 MiB), the Mac DMG 64 MiB instead of 97 MiB, and the Linux `.rpm` about a quarter smaller. The apps inside are the same. On Android the app takes more space once installed, since its native libraries are unpacked then.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.3_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.3_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_macos.dmg)
- **安卓：** [`Linker_v0.7.3_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.3/Linker_v0.7.3_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.3_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.3_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.3_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.3_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.3_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.3_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.3_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让安装包变小，其他没有变化。

- **安装包更小：** 安卓手机版从 82 MiB 降到 31 MiB（所有设备通用版从 158 MiB 降到 53 MiB），Mac 的 DMG 从 97 MiB 降到 64 MiB，Linux 的 `.rpm` 小了约四分之一。里面的应用完全一样。安卓上安装后占用的空间会大一些，因为原生库在安装时才解压。

## v0.7.2

**Downloads.**
- **Windows:** [`Linker_v0.7.2_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.2_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_macos.dmg)
- **Android:** [`Linker_v0.7.2_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.2_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.2_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.2_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.2_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.2_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.2_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.2_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes problems reported since v0.7.1 and adds a few things.

- **Enhanced mode on Windows with IPv6 switched off (#372):** on computers where IPv6 is turned off (the `DisabledComponents` registry value, or unbound from network adapters), enhanced mode failed every time with "set ipv6 address: Element not found" and fell back to normal mode. Linker now starts it with IPv4 only, notes that in the events, and keeps to IPv4 until it restarts.
- **Update check when GitHub's API says no (#353):** "could not check" often meant GitHub's limit for checks that don't sign in (`HTTP 403`), common on shared exit addresses. Linker now looks up the newest version on github.com's release pages when the API refuses, and the message says what really went wrong (rate limit, timeout, DNS). Versions older than this one can't get the fix by themselves: download this one once.
- **Search settings:** a search box at the top of Settings finds a setting by name and takes you to it.
- **More of Clash configs imported:** `proxy-providers` become subscriptions; `relay` groups become proxy chains (each line connects through the one before it; the last line then goes through the chain wherever it is used), or stay manual groups with the reason when they can't; `dns.proxy-server-nameserver` is kept: those servers look up the lines' server names.
- Linker's core could fail to start when another program took its internal stats port at that moment; it now moves to a free port and starts.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.2_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.2_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_macos.dmg)
- **安卓：** [`Linker_v0.7.2_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.2/Linker_v0.7.2_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.2_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.2_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.2_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.2_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.2_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.2_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.2_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复 v0.7.1 以来大家反馈的问题，并加了几样东西。

- **Windows 关闭 IPv6 时的增强模式（#372）：** 在关闭了 IPv6 的电脑上（注册表 `DisabledComponents`，或网卡上取消了 IPv6），增强模式每次都报「set ipv6 address: Element not found」并退回普通模式。现在 Linker 会只用 IPv4 启动增强模式，在事件里注明，直到重启前都保持 IPv4。
- **GitHub 接口拒绝时也能检查更新（#353）：** 「无法检查」很多时候是 GitHub 对未登录请求的次数限制（`HTTP 403`），共用出口的线路上很常见。现在接口拒绝时，Linker 会改从 github.com 的发布页找最新版本，提示里也会写清真正的原因（限流、超时、DNS）。比这一版旧的版本自己拿不到这个修复，需要手动下载一次这一版。
- **搜索设置：** 「设置」顶部有搜索框，按名称找到设置并跳过去。
- **Clash 配置导入更多内容：** `proxy-providers` 导入为订阅；`relay` 组导入为代理链（每条线路经由前一条连接；链上最后一条线路在任何地方使用时都会走这条链），做不到时保留为手动组并说明原因；保留 `dns.proxy-server-nameserver`：用这些服务器解析线路自身的服务器域名。
- 如果恰好有别的程序占用了 Linker 内核的统计端口，内核会启动失败；现在会换一个空闲端口启动。

## v0.7.1

**Downloads.**
- **Windows:** [`Linker_v0.7.1_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.1_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_macos.dmg)
- **Android:** [`Linker_v0.7.1_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.1_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.1_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.1_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.1_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.1_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.1_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.1_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes problems reported since v0.7.0.

- **Gateway mode no longer breaks the system proxy (#367):** with gateway mode on, every request through Linker's own port (the system proxy, or a browser pointed at it) was refused. Requests through that port work again; devices that use this computer as their gateway are still accepted only from the home network.
- **Switching mode no longer stalls Linker:** with enhanced mode on, changing between Rule, Global and Direct a few times in a row could leave the app on "Linker's background service isn't responding" until a restart. Quick changes now apply only the last choice, and choosing the mode already in use does nothing.
- **IPv6 off now really means off (#359):** with IPv6 turned off, apps no longer wait for an IPv6 connection that then breaks (images in WeChat stayed grey); Linker refuses it at once, so they use IPv4, and the refusal shows on the Requests page.
- **VMess over TLS with `auto` (#356):** such lines from v2rayN and Clash subscriptions failed with `EOF` against Xray servers; Linker now uses `aes-128-gcm` for them, as Clash does. An override can set a line's cipher.
- **Rule set updates take effect in enhanced mode (#361):** when a remote rule list changed, the core kept matching the old one until it restarted. Now it loads the new list; only a list whose contents really changed restarts the core, so connections reconnect then.
- **Add an automatic group:** when your main group has no automatic member, the Lines page offers to add one that picks the fastest line. One click adds it, without switching your current line. Command line: `linker group add-auto`.
- **Copy a subscription's link on a Mac:** the copy button on the Subscriptions page failed every time on macOS; it works now.
- **Safer subscriptions:** deleting a subscription asks first and says how many lines go with it, and can be undone; so can switching lines. A dot on Subscriptions in the sidebar tells you when a plan is about to expire or run out, or updates keep failing.
- **Check boxes and drop-downs** now look like the rest of Linker, in light and dark.
- Restore points made after a policy group was deleted could not be restored; they can now.

This version updates the Linker Helper, and Linker reconnects to it by itself.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.1_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.1_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_macos.dmg)
- **安卓：** [`Linker_v0.7.1_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.1/Linker_v0.7.1_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.1_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.1_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.1_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.1_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.1_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.1_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.1_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复 v0.7.0 以来大家反馈的问题。

- **网关模式不再让系统代理失效（#367）：** 开启网关模式后，经过 Linker 自身端口的请求（系统代理，或浏览器手动设置的代理）会全部被拒绝。现在恢复正常；把这台电脑当网关的设备仍然只接受来自家里网络的。
- **切换模式不再卡住：** 开着增强模式时，连续切换几次「规则」「全局」「直连」，可能一直显示「Linker 后台没响应，正在重新连接…」，只能重启。现在连续切换只按最后一次选择生效，选当前已经在用的模式不会做任何事。
- **关闭 IPv6 就真的不走 IPv6（#359）：** 关闭 IPv6 后，App 不会再等一条随后断开的 IPv6 连接（微信里图片一直是灰的）；Linker 会立即拒绝，App 随即改用 IPv4，被拒的连接也会显示在「请求」页。
- **VMess + TLS 且加密为 `auto` 的线路（#356）：** 来自 v2rayN、Clash 订阅的这类线路连 Xray 服务器时会报 `EOF`；现在和 Clash 一样改用 `aes-128-gcm`。也可以用覆写给线路指定加密方式。
- **增强模式下规则集更新立即生效（#361）：** 远程规则列表内容变了以后，内核仍按旧列表匹配，要重启内核才生效。现在会加载新列表；只有内容真的变化时才重启内核，连接会重连。
- **添加自动组：** 主策略组里没有自动选择的成员时，「线路」页会提示「添加自动组（选最快的）」，一点即可添加，不会切换你当前的线路。命令行：`linker group add-auto`。
- **Mac 上复制订阅链接：** 「订阅」页的复制按钮在 macOS 上每次都失败，现在可以了。
- **订阅更安全：** 删除订阅前会先确认，并说明会一起删掉几条线路，删除后可以撤销；切换线路也可以撤销。套餐快到期、流量快用完或订阅一直更新失败时，侧栏「订阅」上会出现小圆点提示。
- **复选框和下拉框** 换成了和 Linker 其他部分一致的样式，浅色深色都适配。
- 删除过策略组之后创建的恢复点无法恢复，现在可以了。

这一版会更新 Linker Helper，更新后 Linker 会自动重新连上。

## v0.7.0

**Downloads.**
- **Windows:** [`Linker_v0.7.0_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.7.0_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_macos.dmg)
- **Android:** [`Linker_v0.7.0_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_android_arm64-v8a.apk)
- **All files:** `Linker_v0.7.0_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.7.0_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.7.0_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.7.0_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.7.0_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.7.0_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.7.0_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes Linker a better gateway for the other devices at home, and shows where your traffic really goes.

- **Devices are recognised even when their address changes:** on the Devices page, Linker now knows a phone, TV or console by its hardware (MAC) address. A route you choose for it, its name and its usage stay with it. You can name every device. Rules you already have for an address keep working as they are; one click ties such a rule to the device. Phones may use a private Wi-Fi address that changes; to Linker that is a new device.
- **Keep the computer awake while it is the gateway:** other devices lose their internet when this computer sleeps. A switch on the Devices page prevents that while gateway mode is on; the screen may still sleep. On a Mac a second switch keeps it running with the lid closed. That is a system-wide setting: the Mac gets hotter and uses more battery, so never put it in a bag like that. Both are off by default, and are undone when gateway mode stops or Linker quits.
- **Where do these sites go now?** On the Sites page, **Check** visits Baidu, Bilibili, Google, YouTube, GitHub, ChatGPT and Claude through your current rules and shows, for each, the time, the rule that matched and the line it really used, with a hint when something looks wrong. It runs only when you ask; the privacy page says what it sends. Command line: `linker route check`.
- **Check where a download came from:** every file of a release now carries a signed proof that this repository's release workflow built it. `gh attestation verify <file> --repo chenhg5/linker` checks it.
- **AI assistant with DeepSeek and Kimi:** their thinking modes now work when the assistant looks things up. The reasoning they stream goes back to them as they require, and is never shown. A DeepSeek chat started with an earlier version needs a new chat.

This version updates the Linker Helper, and Linker reconnects to it by itself.

**中文**

**下载。**
- **Windows：** [`Linker_v0.7.0_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.7.0_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_macos.dmg)
- **安卓：** [`Linker_v0.7.0_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.7.0/Linker_v0.7.0_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.7.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.7.0_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.7.0_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.7.0_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.7.0_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.7.0_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.7.0_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Linker 更适合给家里其他设备当网关，也能看清流量到底走了哪里。

- **设备换了地址也认得：** 「设备」页现在按硬件地址（MAC）识别手机、电视、游戏机。你给它选的线路、起的名字和用量统计都会跟着它走，每台设备都可以起名字。原来按 IP 写的规则照常有效，点一下就能改成跟着设备走。手机可能会更换 Wi-Fi 私有地址，换了之后 Linker 会当成一台新设备。
- **当网关时保持电脑唤醒：** 电脑一睡眠，其他设备就断网。「设备」页新增开关，网关模式开着时不让电脑睡眠，屏幕仍可以关闭。Mac 上还有第二个开关，合上盖子也继续运行：这会改动系统设置，机器更热、更费电，千万不要这样放进包里。两个开关默认都关闭；网关模式停止或 Linker 退出后会恢复原状。
- **这些网站现在走哪？** 「网站」页的「检测」会按当前规则真实访问百度、哔哩哔哩、Google、YouTube、GitHub、ChatGPT 和 Claude，列出耗时、命中的规则和实际走的线路，看起来不对的会给出提示。只在你点击时运行，会发送什么写在隐私说明里。命令行：`linker route check`。
- **可以验证安装包的来源：** 每个安装包都附有签名证明，说明它由本仓库的发布流程构建。用 `gh attestation verify <文件> --repo chenhg5/linker` 检查。
- **AI 助手使用 DeepSeek 和 Kimi：** 思考模式下现在可以查询信息了。它们返回的推理内容会按要求原样发回，不会显示出来。用旧版本开始的 DeepSeek 对话需要新开一个。

这一版会更新 Linker Helper，更新后 Linker 会自动重新连上。

## v0.6.5

**Downloads.**
- **Windows:** [`Linker_v0.6.5_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.5_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_macos.dmg)
- **Android:** [`Linker_v0.6.5_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.5_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.5_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.5_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.5_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.5_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.5_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.5_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets Linker live in the menu bar alone on a Mac.

- **Hide the Dock icon when the window is closed (macOS):** a new switch in Settings > General. With it on, closing the window leaves only the menu bar icon; opening the window again (from the menu bar, the shortcut or the app) brings the Dock icon back. Linker opened at login without its window starts with no Dock icon. Off by default. `linker settings set --hide-dock-icon` does the same.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.5_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.5_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_macos.dmg)
- **安卓：** [`Linker_v0.6.5_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.5/Linker_v0.6.5_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.5_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.5_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.5_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.5_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.5_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.5_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.5_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Mac 上的 Linker 可以只留在菜单栏。

- **关闭窗口后隐藏程序坞图标（macOS）：**「设置 › 通用」里新增的开关。打开后，关掉窗口只留菜单栏图标；再打开窗口（从菜单栏、快捷键或程序本身）时程序坞图标会回来。登录时静默启动、不开窗口的 Linker 一开始就没有程序坞图标。默认关闭。也可以用 `linker settings set --hide-dock-icon`。

## v0.6.4

**Downloads.**
- **Windows:** [`Linker_v0.6.4_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.4_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_macos.dmg)
- **Android:** [`Linker_v0.6.4_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.4_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.4_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.4_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.4_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.4_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.4_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.4_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes "Which line will it use?" give the right answer for sites in your categories.

- **"Which line will it use?" knows the Sites categories:** on Home (and `linker route explain`), a site in a category such as AI tools or Streaming, or in a rule list or GeoIP/GeoSite rule, was not checked: the box skipped those rules with a small note and showed the line of a later rule, often the wrong one. It now checks them against the copies Linker has already downloaded, without connecting. A list Linker has no copy of yet, or one with conditions that can only be decided on a real connection, is still marked as such.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.4_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.4_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_macos.dmg)
- **安卓：** [`Linker_v0.6.4_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.4/Linker_v0.6.4_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.4_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.4_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.4_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.4_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.4_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.4_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.4_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让「它会走哪条线？」对分类里的网站给出正确答案。

- **「它会走哪条线？」能判断「网站」页的分类了：** 首页这个查询框（以及 `linker route explain`）之前不检查分类（如 AI 工具、流媒体）、规则订阅和 GeoIP / GeoSite 规则，只用一行小字提示跳过，然后显示后面某条规则的线路，常常不对。现在会用 Linker 已经下载的列表来判断，不用实际连接。还没下载的列表，或者含有只能在实际连接时判断的条件，仍会照实标出。

## v0.6.3

**Downloads.**
- **Windows:** [`Linker_v0.6.3_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.3_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_macos.dmg)
- **Android:** [`Linker_v0.6.3_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.3_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.3_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.3_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.3_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.3_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.3_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.3_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes the AI assistant work with Gemini 3 and later.

- **AI assistant with Gemini:** Google signs each tool call of its newer models and refuses the next request when the signature does not come back. Linker dropped it, so the assistant failed with HTTP 400 as soon as it looked something up, although checking the key worked. It now returns the signature as it came, only to the service that sent it.
- **Several look-ups at once** from Gemini are no longer mixed into one.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.3_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.3_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_macos.dmg)
- **安卓：** [`Linker_v0.6.3_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.3/Linker_v0.6.3_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.3_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.3_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.3_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.3_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.3_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.3_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.3_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了 AI 助手用 Gemini 3 及更新模型时报错的问题。

- **AI 助手使用 Gemini：** Google 较新的模型会给每次工具调用附上签名，下一次请求必须原样带回，否则拒绝。Linker 之前把它丢掉了，所以检查密钥能通过，助手一查询信息就报 HTTP 400。现在会原样带回，并且只发给给出签名的那个服务。
- **Gemini 同时发起的多个查询，** 不会再混成一个。

## v0.6.2

**Downloads.**
- **Windows:** [`Linker_v0.6.2_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.2_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_macos.dmg)
- **Android:** [`Linker_v0.6.2_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.2_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.2_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.2_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.2_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.2_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.2_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.2_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes VLESS REALITY links that were imported but could never connect.

- **VLESS REALITY links from Shadowrocket and some panels:** Linker did not recognise how they write REALITY (`tls=1`, `peer`, `xtls=2`, or a link that leaves out `security=reality`), so the line was imported without it and never connected; Shadowrocket's own share format was refused. They are read correctly now, as are links with the newer transport name `raw`. **Delete a line that did not connect and paste its link again.**
- **Links Linker cannot use say so:** a VLESS link with Xray's new encryption (`encryption=mlkem768x25519plus…`), which the core does not support, is refused with that reason instead of being added as a line that never works.
- **The getting-started guide says why a line does not connect,** for example refused, timed out or a TLS error, instead of only that it does not.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.2_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.2_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_macos.dmg)
- **安卓：** [`Linker_v0.6.2_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.2/Linker_v0.6.2_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.2_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.2_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.2_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.2_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.2_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.2_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.2_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了 VLESS REALITY 链接能导入、却永远连不上的问题。

- **从小火箭（Shadowrocket）和部分面板复制的 VLESS REALITY 链接：** 它们写 REALITY 的方式不一样（`tls=1`、`peer`、`xtls=2`，或者没写 `security=reality`），Linker 之前没认出来，导入的线路缺了 REALITY，所以连不上；小火箭自己的分享格式则直接报错。现在都能正确识别，新的传输名称 `raw` 也支持了。**之前连不上的线路，请删掉后重新粘贴链接。**
- **用不了的链接会直接说明：** 使用 Xray 新加密方式（`encryption=mlkem768x25519plus…`）的 VLESS 链接，内核暂不支持，导入时会说明原因，不再添加一条永远连不上的线路。
- **新手引导会写明线路为什么连不上，** 例如被拒绝、超时或 TLS 出错，不再只有一句「连不上」。

## v0.6.1

**Downloads.**
- **Windows:** [`Linker_v0.6.1_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.1_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_macos.dmg)
- **Android:** [`Linker_v0.6.1_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.1_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.1_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.1_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.1_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.1_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.1_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.1_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes nested policy groups easy to walk through.

- **Open groups inside groups, level by level:** on the Policy groups page, a member that is itself a group has an arrow and shows the line it uses now. Open it to see its members right there, and go on down as deep as your groups go, for example provider, region, line, instead of scrolling between cards. Choosing a line this way also switches the groups above it, so traffic really takes it. Linker remembers what you left open.
- **Fold groups you rarely touch:** the arrow beside a group's name folds its card.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.1_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.1_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_macos.dmg)
- **安卓：** [`Linker_v0.6.1_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.1/Linker_v0.6.1_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.1_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.1_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.1_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.1_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.1_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.1_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.1_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让一层套一层的策略组用起来更方便。

- **策略组可以一级一级往下展开：** 在「策略组」页，如果某个成员本身也是策略组，会显示它现在用的线路，旁边有个箭头。点开就能在原处看到里面的成员，并一直往下展开，例如机场 → 地区 → 线路，不用在各个组之间上下翻找。这样选中一条线路时，上面各级策略组也会一起切换过去，流量会真的走这条线路。展开的位置会记住。
- **不常用的策略组可以折叠：** 点组名旁边的箭头即可。

## v0.6.0

**Downloads.**
- **Windows:** [`Linker_v0.6.0_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_windows_amd64.exe). Open it directly; there is nothing to unzip. The `linker_…_windows_….zip` files hold only the command-line tool, which has no window.
- **Mac:** [`Linker_v0.6.0_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_macos.dmg)
- **Android:** [`Linker_v0.6.0_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_android_arm64-v8a.apk)
- **All files:** `Linker_v0.6.0_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.6.0_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.6.0_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.6.0_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.6.0_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.6.0_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.6.0_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds speed limits for proxy ports, and says what is wrong when Linker does not open on Windows.

- **Speed limits per proxy port:** each extra port (Settings, Advanced network, Listeners) can have a download and an upload cap in Mbit/s, shared by everything that uses the port. With a single line, cap the port your downloads use and the others keep their share. Changing or removing a cap does not cut open connections; a cap added to a port that had none applies to new ones. It is a cap, not a priority: the main port and enhanced mode are not capped. With enhanced mode on, it needs this version's Linker Helper, which updates with Linker. Command line: `linker listener add ... --limit-down 20 --limit-up 5`.
- **Windows, command-line tool opened by double-click:** it used to flash and close. It now says that it is the command-line tool and which file is the app.
- **Windows without WebView2:** Linker could start without showing a window. It now says that Microsoft WebView2 is missing and offers the download.

**中文**

**下载。**
- **Windows：** [`Linker_v0.6.0_windows_amd64.exe`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_windows_amd64.exe)，直接打开，不用解压。`linker_…_windows_….zip` 里只有命令行工具，没有界面。
- **Mac：** [`Linker_v0.6.0_macos.dmg`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_macos.dmg)
- **安卓：** [`Linker_v0.6.0_android_arm64-v8a.apk`](https://github.com/chenhg5/linker/releases/download/v0.6.0/Linker_v0.6.0_android_arm64-v8a.apk)
- **全部文件：** `Linker_v0.6.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.6.0_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.6.0_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.6.0_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.6.0_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.6.0_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.6.0_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版可以给每个代理端口限速；Windows 上打不开时，也会说明原因。

- **每个代理端口单独限速：** 额外的代理端口（设置 → 高级网络 → 监听端口）可以各自设下载和上传上限，单位 Mbit/s，由走这个端口的所有连接共用。只有一条线路时，把下载用的端口限住，其他端口就不会被占满。修改或取消上限不会断开已有连接；给原来不限速的端口新加上限，对新连接生效。这是限速，不是优先级；主端口和增强模式的流量不受限制。开着增强模式时，需要这一版的 Linker Helper，它会随 Linker 一起更新。命令行：`linker listener add ... --limit-down 20 --limit-up 5`。
- **Windows 双击命令行工具：** 以前黑窗口一闪而过，现在会说明这是命令行工具，以及桌面版该下载哪个文件。
- **Windows 缺少 WebView2：** 以前 Linker 可能启动了却没有窗口，现在会提示缺少 Microsoft WebView2，并提供下载。

## v0.5.5

**Downloads.** `Linker_v0.5.5_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.5_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.5_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.5_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.5_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.5_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.5_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes lines that worked in Clash but did not connect after importing them, and makes lines easy to delete.

- **Lines imported from Clash that did not connect:** VMess and VLESS lines behind a CDN (WebSocket with TLS, a `Host` header and no `servername`) used the wrong TLS server name and failed. Linker now takes it from the `Host` header, as Clash (mihomo) does. `global-client-fingerprint` is applied too. Lines with VLESS encryption, which the core does not support, are skipped with a warning instead of failing silently. **Refresh your subscription, or import the Clash configuration again,** to correct lines you already have.
- **Delete lines on the Lines page:** each line you added by hand or imported has a delete button when you point at it, and after a speed test you can delete all of them that did not connect. Linker asks first and saves a recovery point. A subscription's lines go with the subscription, which you delete on the Subscriptions page (Advanced).

**中文**

**下载。** `Linker_v0.5.5_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.5_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.5_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.5_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.5_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.5_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.5_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了在 Clash 里能用、导入后却连不通的线路，也让删除线路更方便。

- **从 Clash 导入后连不通的线路：** 走 CDN 的 VMess 和 VLESS 线路（WebSocket + TLS，写了 `Host` 但没写 `servername`）之前用错了 TLS 服务器名，所以连不上。现在和 Clash（mihomo）一样取 `Host` 里的域名。`global-client-fingerprint` 也会生效。内核不支持的 VLESS 加密线路会跳过并给出提示，不再悄悄连不通。**已有的线路请更新一次订阅，或重新导入 Clash 配置**，才会改正。
- **在线路页直接删除线路：** 手动添加或导入的线路，鼠标移上去就有删除按钮；测速之后，还可以一次删掉所有没连通的。删除前会先确认，并保存恢复点。订阅里的线路跟着订阅走，在「高级」下的「订阅」页删除订阅即可。

## v0.5.4

**Downloads.** `Linker_v0.5.4_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.4_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.4_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.4_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.4_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.4_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.4_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release keeps Linker working when your provider drops or renames a line that you chose for an app, a site or a device.

- **A line that disappears no longer stops Linker:** when a subscription dropped a line that one of your rules named, updating the subscription failed, and once Linker was stopped it could not start again until the rule was fixed. The rule now stays as you wrote it, and its traffic goes to the main group (usually Proxy) until the line is back. If the main group has no line left, the traffic is blocked rather than sent out directly.
- **You can see it:** the Apps, Sites, Devices and Rules pages mark such an entry "Line gone, using Proxy", and the subscription update, `linker status` and `linker profile check` name the rule and the missing line.
- **Lines that connect through another line:** when the line in between disappears, the line that uses it stops connecting until it is back, so its server never sees your own address.
- `linker route explain` takes `--src-ip`, to ask what a device's traffic would use.

**中文**

**下载。** `Linker_v0.5.4_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.4_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.4_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.4_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.4_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.4_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.4_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版解决了机场下架或改名线路后 Linker 出错的问题：你给应用、网站或设备单独选过的线路没了，Linker 也能照常工作。

- **线路消失不再让 Linker 停摆：** 以前订阅里少了某条规则指定的线路，更新订阅会失败；Linker 停掉后也无法再启动，要先改掉那条规则。现在规则保持原样，流量先走主策略组（一般是 Proxy），线路回来后自动恢复。如果主策略组里也没有线路了，流量会被拦截，不会变成直连。
- **看得到：** 应用、网站、设备和规则页会在这一项上标出「线路已失效，暂走 Proxy」；更新订阅、`linker status` 和 `linker profile check` 也会写明是哪条规则、少了哪条线路。
- **经另一条线路连接的线路：** 中间那条线路消失后，这条线路会停止连接，直到它回来，不会让服务器看到你自己的地址。
- `linker route explain` 新增 `--src-ip`，可以查询某台设备的流量会走哪里。

## v0.5.3

**Downloads.** `Linker_v0.5.3_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.3_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.3_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.3_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.3_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.3_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.3_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes starting Linker at login on some Windows accounts.

- **Windows: start at login can be turned on in every account:** in an account where Windows had not yet created its list of login programs (the registry's `Run` key; a new account, for example), turning it on failed with "The system cannot find the file specified". Linker now creates the list when it is missing.

**中文**

**下载。** `Linker_v0.5.3_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.3_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.3_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.3_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.3_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.3_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.3_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了部分 Windows 账户无法设置开机启动的问题。

- **Windows：所有账户都能打开开机启动：** 如果 Windows 还没有为当前账户创建登录启动项列表（注册表的 `Run` 键，例如新建的账户），打开开机启动会报「系统找不到指定的文件」。现在列表不存在时，Linker 会自动创建。

## v0.5.2

**Downloads.** `Linker_v0.5.2_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.2_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.2_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.2_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.2_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.2_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.2_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release opens Linker's web page on OpenWrt routers without a "lan" network, and lets you read the Linker Helper's logs without sudo.

- **OpenWrt: the web page works on routers without a "lan" network** (ImmortalWrt and other custom setups): Linker looked for a `br-lan` interface that was not there, and the page never came up ("connection refused"). It now uses the networks of the `lan` firewall zone, or else a device with a private address that is not the WAN's, and logs which one it took. If it finds no LAN, it logs one line with the commands to serve the page. The new `option web 'all'` serves it on every address of the router, and `option web '<interface>:9099'` on one interface.
- **OpenWrt: LuCI says where the page is:** opened from the WAN or a VPN address, or with the page served nowhere, LuCI now says so, offers to open it on the LAN address, and lets you choose where it is served (LAN only, every address, off, or an address) instead of linking to an address where nothing answers.
- **`linker helper log`:** prints the end of the Linker Helper's crash log and its last 200 log lines, without sudo. Diagnostics reports include them too, with secrets masked. A Helper from Linker 0.5.1 or older cannot hand them over: update Linker first.

**中文**

**下载。** `Linker_v0.5.2_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.2_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.2_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.2_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.2_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.2_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.2_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了 OpenWrt 上没有「lan」网络的路由器打不开 Linker 网页的问题，并且不用 sudo 就能查看 Linker Helper 的日志。

- **OpenWrt：没有「lan」网络的路由器也能打开网页**（ImmortalWrt 等自定义配置）：之前 Linker 会去找并不存在的 `br-lan` 接口，网页一直起不来（「拒绝连接」）。现在会改用防火墙 `lan` 区域里的网络，再不行就用一个有私有地址、且不是 WAN 口的设备，并在日志里写明用的是哪个。实在找不到 LAN，会在日志里写一行开启网页的命令。新增 `option web 'all'`，在路由器的所有地址上提供网页；`option web '<接口>:9099'` 只在某个接口上提供。
- **OpenWrt：LuCI 会说明网页在哪：** 从 WAN 口或 VPN 地址打开 LuCI，或者网页哪里都没开时，LuCI 会直接说明，提供「在 LAN 地址打开」，并可以选择网页在哪提供（仅 LAN、所有地址、关闭、或指定地址），不再给出一个打不开的链接。
- **`linker helper log`：** 不用 sudo 就能看 Linker Helper 崩溃日志的末尾和最近 200 行日志。诊断报告里也会带上（已隐去敏感信息）。Linker 0.5.1 及更早版本的 Helper 不支持，先更新 Linker。

## v0.5.1

**Downloads.** `Linker_v0.5.1_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.1_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.1_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.1_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.1_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.1_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.1_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes enhanced mode crashing when the network's DNS server stops answering.

- **Enhanced mode no longer drops after a network loss, a network switch or a wake:** when the network's own DNS server missed three answers in a row (the network going away, Wi-Fi changing, the computer waking up), enhanced mode crashed while logging a warning about it: the Linker Helper on macOS and Linux, Linker itself when run as administrator on Windows. The connection dropped, and on a Mac Start failed several times while the Helper restarted. Linker now logs the warning and switches to the backup DNS servers as intended. This version updates the Linker Helper, and Linker reconnects to it by itself.

**中文**

**下载。** `Linker_v0.5.1_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.1_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.1_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.1_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.1_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.1_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.1_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了网络自带的 DNS 不回应时增强模式崩溃的问题。

- **增强模式在断网、换网络或唤醒后不再断开：** 网络自带的 DNS 连续 3 次不回应时（断网、切换 Wi-Fi、电脑唤醒），增强模式会在记录这条警告时崩溃：macOS 和 Linux 上是 Linker Helper，Windows 上是以管理员身份运行的 Linker。连接随之断开，Mac 上 Helper 重启期间点「启动」会连续失败好几次。现在 Linker 会正常记下警告并按设计改用备用 DNS。这一版会更新 Linker Helper，更新后 Linker 会自动重新连上。

## v0.5.0

**Downloads.** `Linker_v0.5.0_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.5.0_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.5.0_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.5.0_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.5.0_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.5.0_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.5.0_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets apps and sites go through your own policy groups, checks services from the policy groups page, and makes "everything direct except a few apps" one click.

- **Route apps, sites and devices through your policy groups:** the route menu on the Apps, Sites, Devices and Requests pages (and in the tray) now lists the policy groups you built, before countries and single lines. Choosing one points the rule at that group, and the button shows its name; an app no longer gets an `App:` group of its own that lists every line again. Rules you wrote that name a group (`PROCESS-NAME,<app>,<group>`) now show as that group instead of "custom". With six or more entries the menu has a search box that matches group, country, line and subscription names, and each line shows its subscription. Scripts use `via: group:<name>`.
- **Check services from the policy groups page:** next to Test speed, **Check services** asks Netflix, ChatGPT and the other services whether they work through each line in the group (nested groups included), with the same cache, pacing and limit as the Lines page. Results show as tags on the member rows, so you can see latency and unlocks in one place while you sort a group.
- **Direct by default, only the apps you choose through the proxy:** in Direct mode the Apps page now offers **Direct, except the apps I choose**: one click sets everything else to Direct and switches to Rule mode, so the apps you give a line still use it. When everything else goes Direct, an app without a choice shows Direct, and **Home choice** sends an app through the Home line.

**中文**

**下载。** `Linker_v0.5.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.5.0_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.5.0_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.5.0_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.5.0_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.5.0_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.5.0_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让应用和网站可以走你自己的策略组，策略组页可以直接检测服务解锁，「默认直连、只让几个应用走代理」一键就能设好。

- **应用、网站和设备可以走你的策略组：** 应用、网站、设备和请求页（以及托盘菜单）的路线菜单里，现在会先列出你建的策略组，再是地区和单条线路。选了策略组，规则就直接指向这个组，按钮上显示组名；应用不再生成一个又把所有线路列一遍的 `App:` 专用组。你手写的指向策略组的规则（`PROCESS-NAME,<应用>,<组>`）现在会显示为那个组，而不是「自定义」。菜单项有 6 个以上时会有搜索框，可按组名、地区、线路名和订阅名搜索，每条线路旁边标出所属订阅。脚本里用 `via: group:<名称>`。
- **在策略组页检测服务：** 「测速」旁边新增「检测服务」，通过组里的每条线路（含嵌套的子组）询问 Netflix、ChatGPT 等服务是否可用，缓存、节流和数量上限与线路页相同。结果以标签显示在成员行上，整理组时延迟和解锁在同一屏就能看完。
- **默认直连，只让选中的应用走代理：** 直连模式下，应用页新增「直连，只让我选的应用走代理」：一键把「其余流量」设为直连并切换到规则模式，你单独指定了线路的应用照样走代理。其余流量为直连时，没单独设置的应用显示为直连，「跟随首页」会让应用走首页的线路。

## v0.4.4

**Downloads.** `Linker_v0.4.4_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.4.4_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.4.4_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.4.4_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.4.4_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.4.4_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.4.4_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes service checks work again in enhanced mode, and fixes opening Linker from the router page on OpenWrt.

- **Service checks work again in enhanced mode:** with enhanced mode on (the Linker Helper on macOS and Linux, Linker run as administrator on Windows), every service check (ChatGPT, Netflix, ...) failed within milliseconds as `failed/other`, on every node, while latency tests and traffic worked. The checks now go through. If a Helper too old for them answers, the cause is `helper`: update Linker. This version updates the Linker Helper, and Linker reconnects to it by itself.
- **OpenWrt: opening Linker from LuCI no longer ends in "connection refused":** the web page is now served on every LAN address and follows them when they change (a new LAN address, the LAN coming up after Linker). When the LAN is not up yet at boot, Linker uses the LAN device from the router's settings instead of guessing `br-lan`. LuCI opens an address the page is served on. The page stays on the LAN and behind sign-in.
- **The `linker` command warns when it is much older than the app:** an older command silently left out newer fields (such as the cause of a failed check). It now says so on stderr and names the version to update to.

**中文**

**下载。** `Linker_v0.4.4_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.4.4_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.4.4_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.4.4_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.4.4_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.4.4_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.4.4_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了增强模式下服务检测全部失败的问题，以及 OpenWrt 上从路由器页面打不开 Linker 的问题。

- **增强模式下服务检测恢复正常：** 开着增强模式时（macOS 和 Linux 上用 Linker Helper，Windows 上以管理员身份运行），所有节点的服务检测（ChatGPT、Netflix 等）都会在几毫秒内报 `failed/other`，而测速和正常流量都没问题。现在检测能正常完成。如果答复的 Helper 太旧、不支持检测，原因会显示为 `helper`：更新 Linker 即可。这一版会更新 Linker Helper，更新后 Linker 会自动重新连上。
- **OpenWrt：从 LuCI 打开 Linker 不再「拒绝连接」：** 网页现在在路由器的每个 LAN 地址上提供，地址变化时自动跟随（改了 LAN 地址、Linker 启动后 LAN 才起来）。开机时 LAN 还没起来，Linker 会按路由器设置里的 LAN 设备来等，不再猜 `br-lan`。LuCI 会打开网页实际所在的地址。网页仍只在 LAN 上，并需要登录。
- **`linker` 命令比 App 旧很多时会提醒：** 旧命令会悄悄丢掉它不认识的新字段（比如检测失败的原因）。现在会在 stderr 提示，并给出应更新到的版本。

## v0.4.3

**Downloads.** `Linker_v0.4.3_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.4.3_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.4.3_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.4.3_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.4.3_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.4.3_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.4.3_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release keeps enhanced mode connected when the Linker Helper restarts, for example after the Mac wakes from sleep or right after an update.

- **Linker reconnects by itself after the Helper restarts (enhanced mode):** if the Linker Helper restarts while Linker is on, Linker now starts the connection in it again within a few seconds, and right away after the computer wakes. Before, Linker stayed disconnected until you turned it on again. It tries up to five times, waiting longer each time; if it still can't connect, Home says why and Linker tries again the next time the computer wakes. A Stop you pressed or a mode you switched is never undone. Home shows a notice while it reconnects, and a notification says when it is back.
- **The Helper's log no longer grows without limit (macOS):** `helper.log` now starts a new file at 10 MB and keeps one older file. A log already larger is cut down to its last 10 MB. This version updates the Linker Helper, and Linker reconnects to it by itself after the update.

**中文**

**下载。** `Linker_v0.4.3_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.4.3_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.4.3_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.4.3_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.4.3_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.4.3_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.4.3_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让增强模式在 Linker Helper 重启后保持连接，比如 Mac 从睡眠中唤醒后，或刚更新完。

- **Helper 重启后自动重连（增强模式）：** Linker 开着时如果 Linker Helper 重启了，Linker 会在几秒内自动在它里面重新连上，电脑唤醒后会立即重连。以前要你手动再点一次「开启」。最多重试 5 次，间隔逐渐加长；仍连不上时首页会说明原因，下次电脑唤醒时再试。你主动点的「停止」或切换的模式不会被撤销。重连时首页有提示，连上后会发通知。
- **Helper 日志不再无限增长（macOS）：** `helper.log` 到 10 MB 就换新文件，保留一份旧的；已经很大的日志会只保留最后 10 MB。这一版会更新 Linker Helper，更新后 Linker 会自动重新连上。

## v0.4.2

**Downloads.** `Linker_v0.4.2_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.4.2_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.4.2_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.4.2_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.4.2_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.4.2_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.4.2_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release stops enhanced mode from failing to start while the Linker Helper restarts after an update.

- **Turning Linker on no longer fails right after an update (enhanced mode):** after the app updates, the Linker Helper restarts into the new version, and for a few seconds nothing answered. Turning Linker on then failed with `connection refused`, and worked if you waited and tried again. Linker now waits up to 20 seconds for the Helper to come back, and only then says it is still restarting. Errors the Helper itself reports are shown at once, as before.
- **Better records when the Helper stops unexpectedly (macOS):** the Helper now writes crashes to `crash.log` and the reason it stopped to `helper.log`, both in its own folder and private to administrators, so an unexpected restart can be traced. This version updates the Linker Helper.

**中文**

**下载。** `Linker_v0.4.2_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.4.2_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.4.2_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.4.2_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.4.2_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.4.2_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.4.2_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了更新后 Linker Helper 重启期间，增强模式开启失败的问题。

- **更新后开启 Linker 不再失败（增强模式）：** App 更新后，Linker Helper 会重启成新版本，有几秒钟没有响应。这时点「开启」会报 `connection refused`，等一下再点才成功。现在 Linker 会等 Helper 恢复（最多 20 秒），超时才提示它仍在重启。Helper 自己返回的错误照常立即显示。
- **Helper 意外退出时有记录可查（macOS）：** Helper 现在会把崩溃信息写进 `crash.log`、把退出原因写进 `helper.log`，都在它自己的文件夹里，只有管理员能读，便于排查意外重启。这一版会更新 Linker Helper。

## v0.4.1

**Downloads.** `Linker_v0.4.1_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.4.1_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.4.1_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.4.1_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.4.1_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.4.1_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.4.1_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes updating reach the newest version in one go, and fixes the Windows Home page when enhanced mode needs administrator rights.

- **One update gets you the newest version:** clicking Update asks GitHub again first, so Linker downloads the release that is out now, not one it looked up hours earlier. Before, people often updated twice or more because several releases came out in a day. If a newer release appears after the download, **Restart to update** downloads that one first (with progress) instead of installing the older file, and older downloads are removed. Linker also looks for new releases every hour instead of every 6 hours, and when you open its window. Updating from an older Linker to this one still goes through the old way once.
- **Windows, enhanced mode needs administrator rights:** the notice on Home was squeezed into a narrow column that pushed **Fastest lines** and **Apps online** out of the window. It is now one slim line above the status card with the **Restart as administrator** button; the full explanation is in its tooltip and under Settings → Enhanced mode.

**中文**

**下载。** `Linker_v0.4.1_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.4.1_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.4.1_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.4.1_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.4.1_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.4.1_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.4.1_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让更新一次就到最新版本，并修复了 Windows 上增强模式需要管理员权限时首页的样式。

- **一次更新到最新版：** 点「更新」时会先重新询问 GitHub，下载的是当前真正的最新版，而不是几个小时前查到的版本。以前一天发好几版时，经常要更新两次甚至更多次。下载后如果又出了更新的版本，「重启更新」会先下载新的（显示进度）再安装，旧的下载文件会被清掉。Linker 现在每小时检查一次新版本（以前是 6 小时），打开窗口时也会检查。从旧版本更新到这一版时，还会按旧方式走最后一次。
- **Windows：增强模式需要管理员权限时：** 首页上的这条提示被挤成很窄的一列，把「最快的线路」和「在上网的 App」挤出了窗口。现在它是状态卡上方的一行，右侧是「以管理员身份重新启动」按钮；完整说明在悬停提示和「设置 → 增强模式」里。

## v0.4.0

**Downloads.** `Linker_v0.4.0_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.4.0_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.4.0_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.4.0_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.4.0_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.4.0_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.4.0_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets you build and change policy groups and rename subscriptions from the app, installs Linker properly on Windows, and keeps direct sites fast in enhanced mode when your router's DNS server stops answering.

- **Policy groups from the page:** the Policy groups page has **New group**, and **Edit** and **Delete** on every group your profile defines: name, type, members (lines, other groups, DIRECT, REJECT), subscriptions with a name filter, the test URL and interval, and the load-balance strategy. Each change is checked as you type. Renaming a group moves everything that names it, overrides included (rules, other groups, chains, listeners, network policies and the group's current choice), and the dialog lists them before you save. A group that is still in use is not deleted; Linker says what uses it. Also `linker group rename` and `linker group config`, and for AI agents. (#295)
- **Rename a subscription:** the subscription dialog has a **Name** field. Groups that use the subscription, the current subscription and overrides scoped to it follow the new name, and its nodes are kept, so nothing is downloaded again. Also `linker sub set --new-name`. (#296)
- **Windows:**
  - Linker installs itself to a fixed place (`%LOCALAPPDATA%\Programs\Linker\Linker.exe`), with a Start menu shortcut and an entry in Settings → Apps, so you can find it and uninstall it like other apps. The first time you open a downloaded or updated Linker, it moves itself there; your settings and data stay where they are. Updates no longer leave old `Linker_v*.exe` files behind. (#294)
  - Uninstalling first asks a running Linker to quit, turns off the system proxy and the login item only if they are Linker's, removes the Linker Helper when you have administrator rights (otherwise it tells you how), and keeps your data folder. (#294)
  - The window opens at the size and place you left it (on a screen that is still there). It also opens taller by default, so Home's bottom cards show on a 1080p screen. This applies on macOS and Linux too. (#292)
- **Many warnings no longer bury the result:** warnings of one kind become one line ("12 override warnings") that opens to the list, at most four notices show at once, and the Profile page keeps the result of Check and Save above the editor. (#293)
- **Enhanced mode, direct sites:** when the network's DNS server (usually your router) stops answering, direct sites no longer stall for seconds. Linker also asks 223.5.5.5 and 1.1.1.1 when the router has not answered within 400 ms. Once the router is marked as failing, Linker asks those servers straight away and keeps checking the router in the background. Home and `linker status` say when it is failing. (#290)

**中文**

**下载。** `Linker_v0.4.0_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.4.0_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.4.0_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.4.0_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.4.0_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.4.0_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.4.0_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版可以在应用里新建和修改策略组、给订阅改名；Windows 版有了正式的安装方式；增强模式下路由器 DNS 没有响应时，直连网站也不会再卡。

- **在页面上管理策略组：** 策略组页新增「新建策略组」，配置文件里定义的每个组都可以「编辑」和「删除」：名称、类型、成员（线路、其他组、DIRECT、REJECT）、订阅及名称筛选、测速地址和间隔、负载均衡策略。改动会边输入边检查。给组改名时，所有引用它的地方都会跟着改，包括覆写（规则、其他组、链式代理、监听、网络策略和该组当前的选择），保存前会列出来。仍在使用的组不会被删除，Linker 会说明是谁在用。命令行 `linker group rename`、`linker group config` 和 AI 助手也能用。(#295)
- **订阅改名：** 订阅编辑框新增「名称」。使用该订阅的策略组、当前订阅和作用于它的覆写都会跟着用新名字，节点保留，不会重新下载。命令行：`linker sub set --new-name`。(#296)
- **Windows：**
  - Linker 会安装到固定位置（`%LOCALAPPDATA%\Programs\Linker\Linker.exe`），有开始菜单快捷方式，并出现在「设置 → 应用」里，可以像其他软件一样找到和卸载。第一次打开下载或更新后的 Linker 时，它会自动移到那里；设置和数据保持不变。更新后不再留下旧的 `Linker_v*.exe` 文件。(#294)
  - 卸载时会先让正在运行的 Linker 退出；只有系统代理和开机启动项是 Linker 设置的才会关闭；有管理员权限时会移除 Linker Helper（否则会提示怎么做）；数据文件夹保留。(#294)
  - 窗口会按上次的大小和位置打开（前提是那个屏幕还在）。默认窗口也更高了，1080p 屏幕上能直接看到首页底部的卡片。macOS 和 Linux 同样适用。(#292)
- **警告多了也不会挡住结果：** 同一类警告合并成一条（如「12 条覆写警告」），点开可看列表；同时最多显示 4 条提示；配置页的「检查」和「保存」结果固定显示在编辑器上方。(#293)
- **增强模式下的直连网站：** 网络的 DNS 服务器（通常是路由器）没有响应时，直连网站不会再卡好几秒。路由器 400 毫秒内没有应答，Linker 会同时询问 223.5.5.5 和 1.1.1.1；路由器被判定为失联后，直接询问这两个服务器，并在后台继续检查路由器。失联时首页和 `linker status` 会提示。(#290)

## v0.3.38

**Downloads.** `Linker_v0.3.38_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.38_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.38_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.38_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.3.38_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.3.38_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.38_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release shows which app is using your bandwidth right now, makes Linker sturdier on Windows, and brings Data usage to the phones.

- **Which app is using the bandwidth:** the Requests page has a new **By app** view, with one row per app showing its open connections, its speed right now and its total data. Sort by speed or by total; click an app to see its connections. Each open connection also shows its own live speed. The same is available as `linker request apps` and to AI agents. (#285)
- **Traffic that isn't going through Linker is now flagged:** if Linker is on but neither the system proxy nor enhanced mode sends traffic to it, Home says so and offers **Turn on system proxy** in one click.
  - After Windows signs out or shuts down while Linker is running, the system proxy now comes back with Linker. Before, Linker could come back on with nothing sending it traffic.
  - If something else turns the system proxy off, Linker turns it back on (a few times at most). If another program points it at its own proxy, Linker leaves it alone.
- **Linker starts even when port 9097 is taken:** when another program already uses Linker's control port (Clash Verge, or a program in WSL on Windows), Linker uses a free port instead of refusing to start. The command line and AI agents find it automatically. ([details](https://github.com/chenhg5/linker/blob/main/docs/api.md))
- **Phones:**
  - iPhone and Android get a **Data usage** page: today, 7 or 30 days, with totals, a chart, and data by app or by line.
  - The AI assistant's key, the WebDAV password and the backup passphrase are now kept in the iPhone's Keychain and Android's Keystore.
  - The iPhone's Sites page no longer shows its notice at the top.
- The README now shows the desktop app and the iPhone side by side.

**中文**

**下载。** `Linker_v0.3.38_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.38_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.38_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.38_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.3.38_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.3.38_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.38_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版能看出哪个应用正在占用带宽，让 Linker 在 Windows 上更可靠，并为手机版加入「流量统计」。

- **哪个应用在占带宽：** 请求页新增「按应用」视图，每个应用一行，显示它的活跃连接、当前速度和总流量。可按速度或总量排序，点击应用即可查看它的连接。每条活跃连接也会显示自己的实时速度。命令行 `linker request apps` 和 AI 助手也能用。(#285)
- **流量没有经过 Linker 时会提示：** 如果 Linker 已开启，但系统代理和增强模式都没有把流量交给它，首页会提示，并可一键「开启系统代理」。
  - Linker 运行时 Windows 注销或关机后，系统代理现在会随 Linker 一起恢复。以前 Linker 重新开启后可能没有任何流量经过它。
  - 如果系统代理被其他东西关掉，Linker 会把它重新打开（最多几次）；如果另一个程序把它指向自己的代理，Linker 不会干预。
- **9097 端口被占用时 Linker 也能启动：** 如果其他程序（Clash Verge，或 Windows 上 WSL 里的程序）已占用 Linker 的控制端口，Linker 会改用一个空闲端口，而不是拒绝启动。命令行和 AI 助手会自动找到它。([详情](https://github.com/chenhg5/linker/blob/main/docs/api.md)，英文)
- **手机版：**
  - iPhone 和安卓新增「流量统计」页面：今天、7 天或 30 天，含总计、图表，以及按应用或按线路的流量。
  - AI 助手的密钥、WebDAV 密码和备份口令现在保存在 iPhone 的钥匙串和安卓的 Keystore 中。
  - iPhone 的网站页面顶部不再显示提示。
- README 现在同时展示桌面版和 iPhone 版。

## v0.3.37

**Downloads.** `Linker_v0.3.37_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.37_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.37_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.37_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt 24.10 and older routers, and `linker_v0.3.37_openwrt_arm64.apk`, `_armv7.apk` and `_amd64.apk` are for OpenWrt 25.12 and later (pick your router's CPU). `Linker_v0.3.37_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.37_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds an AI assistant that explains your network and suggests changes you approve, packages for OpenWrt 25.12, and redesigned phone apps.

- **AI assistant:** ask about your network in your own words ("why is ChatGPT slow?", "send Cursor through Japan") on the new **Chat** tab of the AI assistant page. It reads Linker's state, explains what it finds, and suggests changes. It never changes anything by itself: each suggestion is a card showing exactly what would change, and nothing happens until you click **Apply**. Profile changes save a recovery point first, so an applied card has **Undo**.
  - Use Anthropic (Claude) or any OpenAI-compatible service (OpenAI, DeepSeek, OpenRouter, Ollama and others) with your own key, or hand chats to Claude Code if it is installed on this computer (no key needed).
  - Your secrets stay on your computer. The key is kept in the system keychain. Line passwords, server addresses and subscription addresses are masked before anything is sent, and links or keys you paste into the chat are kept locally and never sent to the model.
  - A monthly budget caps the cost, and conversations stay on this computer.
  - On iPhone and Android, the same chat is in **Settings → AI assistant**. See [docs/assistant.md](https://github.com/chenhg5/linker/blob/main/docs/assistant.md).
- **OpenWrt 25.12:** OpenWrt 25.12 replaced opkg with apk, so each release now also has `.apk` packages for it, with the same contents as the `.ipk` packages, including LuCI's Services › Linker page. Install with `apk add --allow-untrusted` after checking the file against `SHA256SUMS` (see [docs/openwrt.md](https://github.com/chenhg5/linker/blob/main/docs/openwrt.md)). Thanks to the reporter of #275.
- **iPhone app redesign:**
  - Home is compact, with a small **Turn on** button in place of the big round one.
  - The tabs are Home, Lines, Sites and Settings, and every page has a compact title.
  - A new **Sites & services** page routes kinds of sites and single sites. On iPhone this is how you route by service, because iOS does not tell an app which app opened a connection.
  - **Scan QR code** adds a subscription or lines.
  - Notices appear as short messages instead of alerts.
- **Android app redesign:**
  - The app now matches the desktop app's look, with your theme and accent colour.
  - Home is compact and always filled.
  - Pull down to refresh, swipe a row for its actions, and use bottom sheets in place of dialogs. Light haptics follow your touch-feedback setting.
  - **Scan QR code** adds a subscription or lines.
  - A new **Apps** page sends each app the way you choose, as on the desktop: the Home choice, the fastest line, always a country, always one line, or direct.

**中文**

**下载。** `Linker_v0.3.37_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.37_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.37_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.37_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 24.10 及更早版本的路由器版，`linker_v0.3.37_openwrt_arm64.apk`、`_armv7.apk`、`_amd64.apk` 用于 OpenWrt 25.12 及以后（按路由器的 CPU 选）。`Linker_v0.3.37_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.37_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版加入了 AI 助手（解释你的网络，并提出由你确认的修改）、OpenWrt 25.12 的安装包，以及重新设计的手机版。

- **AI 助手：** 在「AI 助手」页新的「聊天」标签里，用自己的话问网络的事（「为什么 ChatGPT 很慢？」「让 Cursor 走日本」）。它会读取 Linker 的状态，解释发现的问题，并提出修改建议。它从不自行修改：每条建议都是一张卡片，列出具体会改什么，你点「应用」之前什么都不会发生。修改配置前会先保存恢复点，所以已应用的卡片可以「撤销」。
  - 可以用 Anthropic（Claude）或任何兼容 OpenAI 的服务（OpenAI、DeepSeek、OpenRouter、Ollama 等），用你自己的密钥；如果这台电脑装了 Claude Code，也可以把对话交给它（不需要密钥）。
  - 你的秘密留在本机。密钥存在系统钥匙串里。发送前会遮蔽线路密码、服务器地址和订阅地址，你粘贴到聊天里的链接或密钥只保存在本机，不会发给模型。
  - 可以设置每月预算来控制花费，对话只保存在这台电脑上。
  - 在 iPhone 和安卓上，同样的聊天在「设置 → AI 助手」里。见 [docs/assistant.md](https://github.com/chenhg5/linker/blob/main/docs/assistant.md)（英文）。
- **OpenWrt 25.12：** OpenWrt 25.12 用 apk 取代了 opkg，所以每个版本现在也提供适用于它的 `.apk` 包，内容和 `.ipk` 相同，包括 LuCI 的「服务 › Linker」页面。用 `SHA256SUMS` 校验文件后，用 `apk add --allow-untrusted` 安装（见 [docs/openwrt.md](https://github.com/chenhg5/linker/blob/main/docs/openwrt.md)，英文）。感谢 #275 的反馈。
- **iPhone 版重新设计：**
  - 首页更紧凑，用一个小的「开启」按钮取代原来的大圆按钮。
  - 标签栏改为首页、线路、网站和设置，每个页面都用紧凑的标题。
  - 新的「网站与服务」页可以按网站类别或单个网站分流。在 iPhone 上要按服务分流就用它，因为 iOS 不会告诉应用某个连接是哪个应用发起的。
  - 「扫描二维码」可以添加订阅或线路。
  - 提示改为简短的消息，不再弹窗。
- **安卓版重新设计：**
  - 外观和桌面版一致，跟随你选的主题和强调色。
  - 首页更紧凑，不再留空白。
  - 下拉刷新，在行上滑动显示操作，用底部弹出面板代替对话框。轻微的触感反馈跟随系统的触感设置。
  - 「扫描二维码」可以添加订阅或线路。
  - 新的「应用」页可以像桌面版一样给每个应用选择走法：跟随首页、最快线路、固定国家、固定线路或直连。

## v0.3.36

**Downloads.** `Linker_v0.3.36_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.36_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.36_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.36_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.36_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.36_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes it easy to take a subscription to your phone.

- **Copy a subscription's link, or show it as a QR code:** each subscription on the Subscriptions page now has **Copy link** and **QR code** buttons. The link holds the subscription's access token, so Linker reads it only when you click, never shows it as text, and reminds you to use it only on your own devices. Scan the QR code with your phone, or paste the copied link there (on a Mac and iPhone with the same Apple ID, Universal Clipboard carries it across).

**中文**

**下载。** `Linker_v0.3.36_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.36_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.36_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.36_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.36_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.36_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让把订阅带到手机上变得简单。

- **复制订阅链接或显示二维码：** 订阅页的每个订阅都多了「复制链接」和「二维码」按钮。链接里含订阅的访问令牌，所以 Linker 只在你点击时才读取，不会以文字显示，并提醒你只在自己的设备上使用。用手机扫二维码，或把复制的链接粘贴到手机上（Mac 和 iPhone 同一 Apple ID 时，通用剪贴板会自动同步）。

## v0.3.35

**Downloads.** `Linker_v0.3.35_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.35_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.35_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.35_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.35_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.35_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes in-app updates work again on Windows, says why a service check failed, and adds Linker to the OpenWrt router menu.

- **Windows updates install again (#242):** **Install update** downloaded the new Linker and quit, but the installer never ran, so Linker was neither replaced nor opened again. It now runs, and if it ever fails to start, Linker stays open and says so instead of quitting. If updating from inside the app did nothing on your Windows computer, download this version from the release page once; later updates then work from the app.
- **Why a service check failed (#245):** a failed service check now says where it broke down: the core, DNS, connecting to the line, TLS, the connection being closed, or the HTTP answer. Hover a result to see it; `linker unlock` shows it too, and the log sums up each run. It never includes a line's address.
- **OpenWrt: Linker in the router menu (#247):** after installing, LuCI has **Services › Linker**. It opens Linker's web page already signed in, with no separate Linker password, using a one-time code the router makes (it works once, for 60 seconds). Signing in with a password works as before. On the command line: `linker web login-link`.

**中文**

**下载。** `Linker_v0.3.35_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.35_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.35_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.35_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.35_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.35_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了 Windows 应用内更新，服务检测失败时会说明原因，OpenWrt 路由器菜单里也有了 Linker。

- **Windows 应用内更新恢复正常（#242）：** 之前点「安装更新」后 Linker 下载完就退出了，但安装程序没有运行，所以既没替换也没重新打开。现在安装程序能正常运行；万一它没能启动，Linker 会留着并提示，而不是直接退出。如果你的 Windows 电脑之前在应用里更新没反应，请从发布页手动下载这一版一次，之后就能在应用里更新了。
- **服务检测失败时说明原因（#245）：** 检测失败时会写明卡在哪一步：核心、DNS、连接线路、TLS、连接被断开，或 HTTP 响应。鼠标悬停在结果上可以看到，`linker unlock` 也会显示，日志里每轮检测有一行汇总。不会包含线路地址。
- **OpenWrt：路由器菜单里的 Linker（#247）：** 安装后 LuCI 的「服务」菜单里会出现 **Linker**，点击直接打开 Linker 网页并自动登录，不需要另设 Linker 密码；用的是路由器生成的一次性登录码（只能用一次，60 秒内有效）。原来的密码登录不变。命令行：`linker web login-link`。

## v0.3.34

**Downloads.** `Linker_v0.3.34_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.34_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.34_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.34_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.34_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.34_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes the Policies page freezing when you have many lines.

- **Policies page with many lines:** each line's "via" menu at the bottom of the page listed every other line and group, so with hundreds of lines the page was rebuilding hundreds of thousands of choices. Opening it, picking a line or testing a group froze the window for seconds. The menu now lists its choices only when you point at it or tab to it. With 400 lines, opening the page went from 7.5 seconds to under 0.2.

**中文**

**下载。** `Linker_v0.3.34_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.34_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.34_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.34_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.34_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.34_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了线路很多时策略页卡死的问题。

- **线路多时的策略页：** 页面底部每条线路的「经由」下拉框都会列出所有其他线路和分组，线路有几百条时，页面要反复生成几十万个选项，打开页面、点选线路或测速都会让窗口卡住好几秒。现在下拉框只在被指向或用键盘选中时才列出选项。400 条线路时，打开策略页从 7.5 秒降到 0.2 秒以内。

## v0.3.33

**Downloads.** `Linker_v0.3.33_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.33_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.33_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.33_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.33_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.33_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes updating Linker with only the system proxy on.

- **Updates with the system proxy:** Linker's own downloads do not use the system proxy, so with only the system proxy on (enhanced mode off) an update went to GitHub directly first. Where GitHub is blocked or slow, the download crawled until it timed out and the update never finished. While Linker is on, updates now go through Linker's own proxy first, following your rules, and then directly. A download that receives nothing for 30 seconds moves on to the next way.

**中文**

**下载。** `Linker_v0.3.33_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.33_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.33_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.33_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.33_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.33_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了只开系统代理时无法更新 Linker 的问题。

- **系统代理下的更新：** Linker 自己下载东西不走系统代理，所以只开系统代理（没开增强模式）时，更新会先直连 GitHub。在 GitHub 被墙或很慢的网络下，下载会一直卡到超时，更新始终完成不了。现在 Linker 开着时，更新先走 Linker 自己的代理（按你的规则），再直连；下载 30 秒收不到数据就换下一种方式。

## v0.3.32

**Downloads.** `Linker_v0.3.32_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.32_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.32_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.32_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.32_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.32_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes the desktop app's memory growing for as long as it runs (#239).

- **Memory no longer keeps growing:** every time the tray menu was rebuilt (when connections, apps or the selected line changed), the items of its submenus were kept in memory for good. With many lines and groups the app grew past 1 GB in a day. They are now released. This affected the Windows, Mac and Linux apps.
- **Memory in diagnostics:** the report from **Export report** (Logs page) now has the app's memory figures and a heap profile (`heap.pprof`: where memory was allocated, code locations only), so a report about high memory use shows where it goes. `linker diag export --profile N` adds it too.

**中文**

**下载。** `Linker_v0.3.32_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.32_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.32_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.32_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.32_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.32_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了桌面版运行越久内存越大的问题（#239）。

- **内存不再一直涨：** 之前托盘菜单每次重建（连接、应用或所选线路有变化时），子菜单里的条目都会一直留在内存里。线路和分组多的时候，一天就能涨到 1 GB 以上。现在旧条目会被释放。Windows、Mac 和 Linux 版都受影响。
- **诊断里带上内存信息：** 日志页「导出诊断」的报告现在包含应用的内存数字和堆分析文件（`heap.pprof`：内存在哪里分配的，只有代码位置），内存占用高时导出一份就能看出原因。`linker diag export --profile N` 也会带上。

## v0.3.31

**Downloads.** `Linker_v0.3.31_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.31_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.31_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.31_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.31_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.31_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes setting the web password on OpenWrt routers (#235) and says why the app could not start instead of quietly doing nothing (#237).

- **OpenWrt web password:** `linker web password` over SSH now sets the password the router's Linker uses. Before, it was saved in root's own folder instead of `/etc/linker`, and the sign-in page kept saying no password was set. On older packages, use `linker --home /etc/linker web password`. The sign-in page now shows the exact command for the router.
- **Say why Linker did not open:** when Linker cannot start, it now shows a message instead of quitting silently. The most common cause is another program on port 9097, which Linker uses to control itself; Clash Verge and mihomo use it for their external controller by default. The message names that program; quit it or change its port, then open Linker again.

**中文**

**下载。** `Linker_v0.3.31_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.31_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.31_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.31_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.31_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.31_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了 OpenWrt 路由器上设置网页密码的问题（#235），并且在打不开时说明原因，不再静悄悄地什么都不做（#237）。

- **OpenWrt 网页密码：** 现在 SSH 里运行 `linker web password` 设置的就是路由器上 Linker 用的密码。之前密码被存到 root 自己的目录而不是 `/etc/linker`，登录页一直提示还没设置密码。旧版本请用 `linker --home /etc/linker web password`。登录页现在会显示这台路由器该用的确切命令。
- **打不开时说明原因：** Linker 无法启动时，现在会弹出提示，而不是直接退出。最常见的原因是本机 9097 端口被别的程序占用（Linker 用它控制自己）；Clash Verge 和 mihomo 默认用这个端口做「外部控制」。提示里会写出占用的程序，退出它或改掉它的端口后重新打开 Linker 即可。

## v0.3.30

**Downloads.** `Linker_v0.3.30_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.30_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.30_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.30_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.30_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.30_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets other devices on your network go through Linker, and makes updating the Linker Helper much less of a chore.

- **Gateway mode (Mac, Windows, Linux):** on the **Devices** page, turn on gateway mode with enhanced mode on. On a phone, TV or game console, set the gateway and DNS to the address Linker shows: everything that device sends, games and UDP included, then goes through your rules. It is for trusted networks only (there is no password), IPv4 only, and the devices lose their connection while this computer sleeps. Linker turns IP forwarding on only while gateway mode works and puts it back afterwards, also after a crash or restart. Command line: `linker device gateway on`.
- **Fewer Linker Helper updates:** the Helper now asks to be updated only when its own code changed, not with every Linker release. After an update Linker connects again by itself if it was connected before.
- **Mac: the Helper updates with the app (macOS 13 or newer):** the Linker Helper now comes inside the app. The first time, macOS asks you to allow Linker in **System Settings › General › Login Items & Extensions**; after that, updating Linker updates the Helper too, with no password. On macOS 12, or if macOS refuses it, Linker installs the Helper with the administrator password as before.

**中文**

**下载。** `Linker_v0.3.30_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.30_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.30_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.30_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.30_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.30_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让局域网里的其他设备也能走 Linker，并让 Linker Helper 的更新省心很多。

- **网关模式（Mac、Windows、Linux）：** 开着增强模式，在 **设备** 页打开网关模式。在手机、电视或游戏机上把网关和 DNS 改成 Linker 显示的地址，这台设备的所有流量（包括游戏和 UDP）就会按你的规则走。只适合可信网络（没有密码），只支持 IPv4，这台电脑睡眠时这些设备会断网。Linker 只在网关模式生效时打开 IP 转发，结束后恢复原样，崩溃或重启后也会恢复。命令行：`linker device gateway on`。
- **Linker Helper 更新更少：** Helper 只在它自己的代码变了时才要求更新，不再每个版本都要。更新后，如果之前是连着的，Linker 会自动重新连接。
- **Mac：Helper 随 App 一起更新（macOS 13 及以上）：** Linker Helper 现在放在 App 里。第一次 macOS 会让你在 **系统设置 › 通用 › 登录项与扩展** 里允许 Linker；之后更新 Linker 时 Helper 一起更新，不用再输密码。macOS 12，或者 macOS 不允许时，照旧用管理员密码安装 Helper。

## v0.3.29

**Downloads.** `Linker_v0.3.29_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.29_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.29_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.29_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.29_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.29_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets you turn off update reminders.

- **Update reminders:** a new switch, **Settings › General › Check for new versions automatically**, is on by default. Turn it off and Linker no longer checks for new versions on its own, sends no notification and shows no new-version card; **Check for updates** still finds, downloads and installs a new version when you ask. From the command line: `linker settings set --update-reminders=false`.
- **"Don't remind me of this version"** is now remembered by Linker itself rather than by one window, so it holds in every window and in the browser. `linker update dismiss` does the same from the command line.

**中文**

**下载。** `Linker_v0.3.29_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.29_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.29_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.29_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.29_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.29_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版可以关闭更新提醒。

- **更新提醒：** 新增开关 **设置 › 通用 › 自动检查并提醒新版本**，默认开启。关掉后 Linker 不再自己检查新版本，不发通知，也不显示新版本卡片；需要时点 **检查更新** 仍可找到、下载并安装新版本。命令行：`linker settings set --update-reminders=false`。
- **「这个版本不再提醒」** 现在由 Linker 自己记住，而不是只记在某个窗口里，所有窗口和浏览器里都一致。命令行用 `linker update dismiss`。

## v0.3.28

**Downloads.** `Linker_v0.3.28_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.28_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.28_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.28_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.28_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.28_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release follows up on #212 and #213 to keep the desktop app responsive and make any freeze easy to report.

- **No pause when reopening the window:** with **Lightweight Window** on, opening the window right after closing it could freeze the app for up to five seconds while the old window was taken down. It now opens as soon as it can, without holding up the rest of the app.
- **Tray menu:** updating the menu every second no longer holds up the app while a menu is open on Windows.
- **Freeze log:** if the app ever stops responding for 30 seconds, Linker writes where it is stuck to `hang.log` in its data folder. Diagnostics reports (`linker diag export`) include it, next to `crash.log`.

**中文**

**下载。** `Linker_v0.3.28_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.28_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.28_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.28_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.28_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.28_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版延续 #212 和 #213，让桌面版保持流畅，并在出现卡顿时方便反馈。

- **重新打开窗口不再停顿：** 开着 **轻量窗口** 时，关闭后马上再打开窗口，可能因为旧窗口还在销毁而让应用卡住最多五秒。现在窗口会尽快打开，不再拖住应用的其他部分。
- **托盘菜单：** 在 Windows 上菜单打开时，每秒一次的菜单更新不再拖住应用。
- **卡顿日志：** 如果应用 30 秒没有响应，Linker 会把卡在哪里写进数据文件夹里的 `hang.log`。诊断报告（`linker diag export`）会和 `crash.log` 一起带上它。

## v0.3.27

**Downloads.** `Linker_v0.3.27_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.27_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.27_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.27_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.27_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.27_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes two Windows problems reported in #212 and #213.

- **Window no longer freezes after a double click on the tray icon** (#212): with **Lightweight Window** on, clicking the tray icon again while the window was still opening could freeze the window and the tray for good (the core kept running). A click during opening now just brings up the window once it is ready.
- **Fewer silent exits on Windows** (#213): Linker is now built with Go 1.26.12, which avoids a Go runtime crash seen while testing QUIC (Hysteria2) lines. Quitting and updating no longer crash or hang while the web view shuts down.
- **Crash log:** if Linker ever ends because of a fatal error, the details are kept in `crash.log` in Linker's data folder, and diagnostics reports (`linker diag export`) include them, so a report can say what happened.

**中文**

**下载。** `Linker_v0.3.27_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.27_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.27_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.27_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.27_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.27_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复 #212 和 #213 报告的两个 Windows 问题。

- **双击托盘图标不再卡死窗口**（#212）：开着 **轻量窗口** 时，窗口还在打开过程中再点一次托盘图标，可能让窗口和托盘永久卡住（内核仍在运行）。现在打开过程中的点击只会在窗口就绪后把它显示出来。
- **Windows 上更少无声退出**（#213）：Linker 改用 Go 1.26.12 构建，避开了测速 QUIC（Hysteria2）线路时出现的 Go 运行时崩溃。退出和更新时不再因网页视图关闭而崩溃或卡住。
- **崩溃日志：** 如果 Linker 因严重错误退出，详细信息会保存在 Linker 数据文件夹的 `crash.log` 里，诊断报告（`linker diag export`）也会带上，方便说明发生了什么。

## v0.3.26

**Downloads.** `Linker_v0.3.26_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.26_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.26_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.26_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). `Linker_v0.3.26_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.26_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds extra proxy ports that each route by their own rules.

- **Listeners:** open as many extra local proxy ports as you like (mixed HTTP+SOCKS5, SOCKS5 only or HTTP only) under **Settings › Advanced › Listeners**, or with `linker listener add`. Each port can use the main rules, its own sub-rule table, or send everything to one line or group, and can require a username and password. A port on an address other devices can reach without a password shows a warning. Listener rules apply in rule mode; in global and direct mode every port follows the mode.
- **Sub-rule tables:** named rule lists, edited on the **Rules** page (switch between tables) or with `linker subrule`. A table without a final `MATCH` falls back to the main rules. New rule types: `IN-NAME` (listener), `IN-PORT`, `IN-TYPE` and `SUB-RULE,(condition),table` as in mihomo.
- **Import:** Clash/mihomo configs bring their `listeners` (mixed, socks, http) and `sub-rules`; other listener types are listed as dropped with the reason. Listeners count as this computer's settings: an import keeps yours unless you choose the config's.
- **Rule test** (`linker route explain --listener NAME` or `--in-port N`) shows which listener, sub-rule table and rule a request uses. The API and MCP tools cover listeners and sub-rule tables too.

**中文**

**下载。** `Linker_v0.3.26_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.26_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.26_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.26_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`Linker_v0.3.26_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.26_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版新增可以各自按规则分流的额外代理端口。

- **监听端口：** 在 **设置 › 高级 › 监听端口** 或用 `linker listener add` 开任意多个额外的本地代理端口（HTTP+SOCKS5 混合、仅 SOCKS5、仅 HTTP）。每个端口可以走主规则、自己的子规则表，或把所有连接交给某条线路或分组，也可以设置用户名和密码。其他设备能访问且没有密码的端口会显示警告。端口的规则只在规则模式下生效；全局和直连模式下所有端口都跟随模式。
- **子规则表：** 命名的规则列表，在 **规则** 页（可在各表之间切换）或用 `linker subrule` 编辑。末尾没有 `MATCH` 的表会落回主规则。新增规则类型：`IN-NAME`（监听端口名）、`IN-PORT`、`IN-TYPE`，以及与 mihomo 相同的 `SUB-RULE,(条件),表名`。
- **导入：** Clash/mihomo 配置里的 `listeners`（mixed、socks、http）和 `sub-rules` 会一起导入；其他类型的 listener 会列为未导入并说明原因。监听端口属于本机设置：导入时默认保留你现有的，除非你选择采用配置里的。
- **规则测试**（`linker route explain --listener 名称` 或 `--in-port 端口`）会显示请求经过哪个监听端口、哪张子规则表、哪条规则。API 和 MCP 工具也支持监听端口和子规则表。

## v0.3.25

**Downloads.** `Linker_v0.3.25_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.25_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.25_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.25_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). **New:** `Linker_v0.3.25_android_arm64-v8a.apk` is the Android app for phones (Android 8.0 or newer); `_android_universal.apk` runs on any device and `_android_x86_64.apk` on emulators. The `linker_v0.3.25_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release brings the Android app to the downloads for the first time.

- **Linker for Android:** download the APK on the phone and open it to install (allow installing from your browser or file manager when Android asks). The app is signed with Linker's own release key, so later versions install over this one and keep your lines. It runs Linker as a VPN: turn it on and accept Android's VPN prompt. Lines, subscriptions, modes, rules, a Quick Settings tile and a home screen widget work as in earlier test builds; subscription overrides are shown read only.

**中文**

**下载。** `Linker_v0.3.25_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.25_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.25_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.25_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。**新增：** `Linker_v0.3.25_android_arm64-v8a.apk` 是安卓手机版（Android 8.0 及以上）；`_android_universal.apk` 所有设备都能装，`_android_x86_64.apk` 用于模拟器。`linker_v0.3.25_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版首次在下载里提供安卓版。

- **Linker 安卓版：** 在手机上下载 APK，打开即可安装（安卓询问时，允许浏览器或文件管理器安装应用）。安装包用 Linker 自己的发布密钥签名，以后的版本可以直接覆盖安装，线路都会保留。它以 VPN 方式运行：打开开关并同意安卓的 VPN 提示即可。线路、订阅、模式、规则、快捷设置磁贴和桌面小组件和之前的测试版一样可用；订阅覆写只读显示。

## v0.3.24

**Downloads.** `Linker_v0.3.24_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.24_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.24_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.24_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.24_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release follows up on #206 with a performance check-up: other parts of Linker that the tray menu and the window read every few seconds no longer slow down as the profile grows.

- **Modules and many rules:** with a module turned on, working out which site rules a module decides compared every site rule with every module line. With an ad-blocking module of 2,000 lines and 4,000 rules this took about two seconds every few seconds, and held up everything else meanwhile. It now takes a few milliseconds.
- **Apps and devices:** finding the rule for each app or device no longer reads every rule again per app or device (about 70 times faster with 100 apps).
- **Tray menu:** **Apps & Sites** no longer builds and sorts a row for every site rule each second to show ten.
- **Enhanced mode and a slow Linker Helper:** reading Linker's status asked the helper several questions while every other request waited. A helper that stopped answering could hold up the whole app for half a minute at a time. Linker now asks the helper first, so other requests go on meanwhile; the background checks of groups and the helper do the same.
- **Connection count:** the count shown with the speeds no longer lists every open connection twice a second just to count them. An older Linker Helper still gets the list, as before.

**中文**

**下载。** `Linker_v0.3.24_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.24_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.24_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.24_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.24_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版延续 #206，做了一次性能体检：托盘菜单和主窗口每隔几秒就会读取的其他部分，不再随配置变大而变慢。

- **模块和大量规则：** 开着模块时，判断哪些站点规则由模块决定，要把每条站点规则和模块的每一行逐一比较。2000 行的去广告模块加 4000 条规则，每隔几秒就要花大约两秒，而且期间其他操作都要等它。现在只要几毫秒。
- **应用和设备：** 给每个应用或设备找对应规则时，不再每个都把全部规则重新读一遍（100 个应用时快了约 70 倍）。
- **托盘菜单：** **应用和网站** 不再为了显示 10 行，每秒给每条站点规则建一行再排序。
- **增强模式下提权助手变慢：** 读取 Linker 状态时，要问提权助手好几个问题，期间其他所有请求都在等。助手一旦不回应，整个应用每次都会卡住半分钟。现在先问助手，其他请求照常进行；后台检查分组和助手的任务也一样。
- **连接数：** 和网速一起显示的连接数，不再为了计数每秒两次列出全部连接。旧版提权助手仍按原来的方式取列表。

## v0.3.23

**Downloads.** `Linker_v0.3.23_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.23_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.23_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.23_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.23_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes Linker using two CPU cores without pause, and stopping responding, with profiles that have thousands of rules (#206).

- **Large rule lists no longer spin the CPU:** working out each rule's route for the tray menu and the Sites page read the whole profile again for every rule. With about 4,000 rules that was millions of rule parses every few seconds, holding the lock every other request waits on. The profile is now read once per refresh.

**中文**

**下载。** `Linker_v0.3.23_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.23_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.23_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.23_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.23_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复了规则有几千条时，Linker 一直占满两个 CPU 核心、而且不再响应的问题（#206）。

- **规则很多也不再空转：** 托盘菜单和站点页算每条规则的走向时，每一条规则都会把整个配置重新解析一遍。约 4000 条规则时，每隔几秒就要解析上百万次规则，而且一直占着其他请求都要等的锁。现在每次刷新只解析一次配置。

## v0.3.22

**Downloads.** `Linker_v0.3.22_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.22_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.22_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.22_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.22_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release makes the tray menu lighter and adds a way to record where Linker spends its time, for reports of high CPU use.

- **A lighter tray menu:** updates to the tray (menu bar) menu no longer queue up on the app's main thread. When only a number changes (a latency, the speed), the menu text is updated in place instead of rebuilding the whole menu, which with many lines and groups kept the app busy.
- **Record high CPU use:** `linker diag export --profile 15` adds 15 seconds of CPU profile and every thread's stack to the diagnostics report (`cpu.pprof`, `goroutines.txt`). They hold code locations only, no addresses or secrets. If Linker uses a lot of CPU or stops responding, run it while that happens and attach the zip to your report.

**中文**

**下载。** `Linker_v0.3.22_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.22_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.22_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.22_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.22_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让托盘菜单更轻量，并且可以记录 Linker 的时间花在哪里，方便报告 CPU 占用高的问题。

- **更轻量的托盘菜单：** 托盘（菜单栏）菜单的更新不再在应用主线程上排队堆积。只是数字变了（延迟、速度）时直接改菜单文字，不再重建整个菜单；线路和分组很多时，重建会让应用一直很忙。
- **记录 CPU 占用：** `linker diag export --profile 15` 会在诊断报告里加入 15 秒的 CPU profile 和所有线程的调用栈（`cpu.pprof`、`goroutines.txt`），只有代码位置，不含地址或密钥。如果 Linker CPU 占用很高或没有响应，在那时运行它，把 zip 附到你的报告里。

## v0.3.21

**Downloads.** `Linker_v0.3.21_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.21_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.21_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.21_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.21_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release adds global shortcuts, passphrase-encrypted backups, a more useful Requests page, a safer way out of a broken profile, and better Tailscale coexistence on macOS.

- **Global shortcuts:** **Settings › Global shortcuts** binds keys to rule, global and direct mode, the system proxy, enhanced mode and showing or hiding the window. All start unbound. macOS, Windows and Linux on X11; see [docs/hotkeys.md](docs/hotkeys.md).
- **Encrypted backups:** **Download backup** can encrypt the file with a passphrase (on by default when credentials are included); importing asks for it. `linker profile backup --passphrase-file` (or `--passphrase -` to read it from standard input) does the same from the command line. The passphrase is never stored unless you save it for WebDAV, and never logged. Unencrypted backups import as before.
- **Requests page:** repeats next to each other fold into one row with **×N** (**Group repeats**, on by default); the search takes several words that must all match, `-word` to leave one out and `"a phrase"`; **Pause** stops the list moving until **Resume**. The API (`collapse=true`), CLI (`--collapse`) and MCP search the same way.
- **Turning things off always works:** when the profile no longer builds (a hand edit, a rule set gone), turning off enhanced mode, IPv6 or LAN access is saved anyway and the core stops (system proxy off, DNS put back) instead of refusing; fix the profile, then start again.
- **Home:** the line card shows the exit IP, with an eye button that masks it for screenshots. Under the traffic chart, small labels show the system proxy, enhanced mode, DNS, IPv6 and LAN access; clicking one opens the setting and highlights it.
- **Tailscale on macOS:** with **Preserve Tailscale networking** on, DNS to `100.100.100.100` and direct connections to tailnet devices go through the Tailscale interface, also when enhanced mode is off; when Tailscale is down, those DNS queries fail instead of going out another interface.

**中文**

**下载。** `Linker_v0.3.21_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.21_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.21_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.21_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.21_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版加入全局快捷键、口令加密的备份、更好用的请求记录、配置出错时也能安全关闭，并改进了 macOS 上与 Tailscale 共存。

- **全局快捷键：** 「设置 › 全局快捷键」可以给规则、全局、直连模式，系统代理，增强模式，显示或隐藏窗口设置快捷键，默认都不设置。支持 macOS、Windows 和 X11 下的 Linux，见 [docs/hotkeys.md](docs/hotkeys.md)。
- **加密备份：** 「下载备份」可以用口令加密文件（包含凭据时默认打开），导入时会要求输入口令。命令行用 `linker profile backup --passphrase-file`（或 `--passphrase -` 从标准输入读取）。口令不会保存（除非你为 WebDAV 保存了它），也不会写进日志。未加密的旧备份照常导入。
- **请求记录：** 连续重复的请求合成一行，显示 **×N**（「合并重复」，默认打开）；搜索可以输入多个词，必须全部匹配，`-词` 表示排除，`"短语"` 算一个词；「暂停」让列表停住，直到点「继续」。API（`collapse=true`）、CLI（`--collapse`）和 MCP 的搜索规则相同。
- **关闭总能生效：** 配置坏了（手改出错、规则集没了）时，关闭增强模式、IPv6 或局域网连接也会照样保存，并停止内核（关闭系统代理、恢复 DNS），而不是报错拒绝；修好配置后再启动。
- **首页：** 线路卡显示出口 IP，旁边的眼睛按钮可以遮住它，方便截图。流量图下方的小标签显示系统代理、增强模式、DNS、IPv6 和局域网连接，点一下直接打开对应设置并高亮。
- **macOS 上的 Tailscale：** 打开「保留 Tailscale 网络」后，发往 `100.100.100.100` 的 DNS 和到 tailnet 设备的直连都走 Tailscale 网卡，增强模式关闭时也一样；Tailscale 断开时这些 DNS 查询直接失败，不会从别的网卡发出。

## v0.3.20

**Downloads.** `Linker_v0.3.20_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.20_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.20_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.20_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.20_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release brings enhanced mode to Windows, sharper Windows icons, and the app in front in the menu bar on macOS.

- **Enhanced mode on Windows:** turning enhanced mode on asks for administrator rights once (UAC) and restarts Linker as administrator, which then turns enhanced mode on by itself; no background service is installed. Choosing **No** in the UAC prompt changes nothing. While Linker restarts, the switch says so instead of showing an error. Enhanced mode routes traffic once Linker is connected.
- **Windows icons fill their space:** the taskbar and window icons were drawn with a wide empty margin and looked small; they now fill the icon like other apps.
- **The app in front, in the menu bar (macOS):** **Apps & sites** starts with the app you are using, with its line choices, even when it follows the home choice. No extra permission is needed.

**中文**

**下载。** `Linker_v0.3.20_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.20_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.20_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.20_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.20_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Windows 也能用增强模式，Windows 图标更清晰，macOS 菜单栏可以直接给当前的应用选线路。

- **Windows 支持增强模式：** 打开增强模式时会请求一次管理员权限（UAC），Linker 以管理员身份重启后自动打开增强模式，不安装后台服务。在 UAC 提示里点「否」，什么都不会改变。重启过程中开关显示正在重启，而不是报错。连接后增强模式才会接管流量。
- **Windows 图标不再偏小：** 任务栏和窗口图标原来四周留白很大，看起来偏小；现在和其他应用一样填满图标。
- **菜单栏里的当前应用（macOS）：** 「应用和网站」第一项是你正在用的应用，带它的线路选项，即使它跟随首页的选择。不需要额外的权限。

## v0.3.19

**Downloads.** `Linker_v0.3.19_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.19_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.19_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.19_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.19_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes the menu bar menu, lets you switch the line of apps and sites from it, and tidies the sidebar on Windows and Linux.

- **The menu bar menu no longer flickers:** with Linker on, the menu and its submenus were redrawn every second, so they flickered and picking a line often did nothing. The menu now changes only when its contents do; the speed line still updates.
- **Apps and sites from the menu bar:** a new **Apps & sites** submenu lists the apps, kinds of sites, sites and rule lists that have a line of their own (recent apps first, up to 10), each with the same choices as its page.
- **The menu bar speaks your language:** the menu, notifications and prompts follow the language chosen in Settings, not only the system's, and switch at once.
- **Sidebar on Windows and Linux:** no empty band above the logo, and the sidebar's scrollbar is a thin bar shown only while the pointer is over it.

**中文**

**下载。** `Linker_v0.3.19_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.19_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.19_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.19_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.19_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复菜单栏菜单，可以在菜单栏里切换应用和网站的线路，并整理了 Windows 和 Linux 上的侧栏。

- **菜单栏菜单不再闪烁：** Linker 开着时，菜单和子菜单每秒都会重画一次，所以会闪，点选线路也常常没反应。现在只有内容变了菜单才更新，网速那一行照常刷新。
- **在菜单栏切换应用和网站的线路：** 新的「应用和网站」子菜单列出单独设置了线路的应用、网站分类、网站和规则列表（最近用过的应用在前，最多 10 个），每一项的选项和对应页面一样。
- **菜单栏跟随你选的语言：** 菜单、通知和提示跟随设置里选的语言，而不只是系统语言，切换后立即生效。
- **Windows 和 Linux 上的侧栏：** Logo 上方不再有空白，侧栏滚动条改成细条，只在鼠标移到侧栏上时显示。

## v0.3.18

**Downloads.** `Linker_v0.3.18_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.18_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.18_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.18_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.18_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes saving backups in the app, tidies the Backups page, and stops a first start from hanging on rule data.

- **Download backup saves a file again:** in the app, Download backup only flashed and saved nothing. It now opens the system's Save dialog (starting in Downloads), and the message after it says where the file went, with **Show in folder**. Exporting the support report (Logs) and exporting lines work the same way. Saved files are readable by you only.
- **A tidier Backups page:** download, restore from a file and migration come first, then the recovery points, then scheduled backups and WebDAV under **Automatic backups**. WebDAV stays folded until you set it up, and buttons show their progress instead of a line that made the page jump.
- **A first start never waits on rule data:** GeoIP / GeoSite data and rule lists Linker has no copy of yet no longer hold up the start (it could hang where their host is blocked). Linker starts at once and downloads them in the background, directly and then through its own lines; Rules and `linker status` show what is still missing, with **Try now**.
- **mihomo DNS policy imports more forms:** `nameserver-policy` keys such as `*.example.com` (exactly one label), `www.*.example.com` and comma lists that mix kinds (`geosite:cn,+.example.com`) now import as written.

**中文**

**下载。** `Linker_v0.3.18_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.18_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.18_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.18_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.18_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复 App 里下载备份没有保存的问题，整理了备份页，并让首次启动不再卡在规则数据下载上。

- **下载备份可以正常保存了：** 之前在 App 里点「下载备份」只闪一下、什么都没存。现在会弹出系统保存对话框（默认「下载」文件夹），保存后提示文件位置，并可「在文件夹中显示」。日志页导出报告、线路导出也一样。保存的文件只有你自己能读。
- **备份页更清楚：** 下载、从文件恢复、迁移放在最上面，接着是恢复点，定时备份和 WebDAV 放在「自动备份」里。WebDAV 没设置前保持收起，按钮直接显示进度，不再出现让页面跳动的提示行。
- **首次启动不再等规则数据：** 还没有本地副本的 GeoIP / GeoSite 数据和规则列表不再拖住启动（下载地址被墙时可能卡住）。Linker 会立即启动，在后台先直连、再通过自己的线路下载；规则页和 `linker status` 会显示还缺什么，并可「立即重试」。
- **mihomo DNS 策略能导入更多写法：** `nameserver-policy` 里的 `*.example.com`（正好一级）、`www.*.example.com`，以及混合多种类型的逗号列表（`geosite:cn,+.example.com`）现在都按原意导入。

## v0.3.17

**Downloads.** `Linker_v0.3.17_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.17_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.17_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.17_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.17_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release lets the Linux server's web page open as a myco page, and tidies the update progress bar.

- **Open the server's web page in myco:** on a computer that runs a myco agent, `myco page serve --port 9099` makes Linker's web page a live page in the myco App. myco drops cookies on the way, so signing in used to bounce back to the sign-in page; the page now keeps its session in the tab instead. The password is still required.
- **Update progress shows the download size:** while an update downloads, the bar reads like "30% · 50 MB" on one line, instead of "0.0 MB" wrapped onto two lines.
- **Stopping a service check stops at once:** a check stopped midway no longer starts requests it had not sent yet.

**中文**

**下载。** `Linker_v0.3.17_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.17_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.17_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.17_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.17_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版让 Linux 服务器的网页可以作为 myco 页面打开，并整理了更新进度条。

- **在 myco 里打开服务器网页：** 在运行 myco agent 的电脑上执行 `myco page serve --port 9099`，Linker 网页就成了 myco App 里的实时页面。myco 转发时会去掉 Cookie，之前登录后会又回到登录页；现在登录状态保存在当前标签页里。密码照样需要。
- **更新进度显示下载大小：** 下载更新时进度条显示为一行「30% · 50 MB」，不再显示「0.0 MB」且换行。
- **停止服务检测会立即停下：** 中途停止的检测不会再发出还没发出的请求。

## v0.3.16

**Downloads.** `Linker_v0.3.16_macos.dmg` is the Mac app for Apple silicon and Intel (also zipped as `_macos_universal.zip`, `_macos_arm64.zip` and `_macos_amd64.zip`). `Linker_v0.3.16_windows_amd64.exe` and `_windows_arm64.exe` are the Windows app. `Linker_v0.3.16_linux_amd64.deb` / `_arm64.deb`, `.rpm` and `.AppImage` are the Linux app (Ubuntu 24.04, Debian 13, Fedora 39 or newer). `linker_v0.3.16_openwrt_arm64.ipk`, `_armv7.ipk` and `_amd64.ipk` are Linker for OpenWrt routers (pick your router's CPU). The `linker_v0.3.16_<os>_<arch>` archives hold the command-line tool alone; the Linux ones can also run Linker as a server. `SHA256SUMS` lists checksums.

This release fixes Linker failing to open after a force quit, and makes sure the fixes to Automatic actually run in enhanced mode.

- **No more "port in use" loop:** reopening Linker while an earlier copy is still running (for example one stuck while quitting) no longer starts a second copy that fails on ports 10808 and 7900. Linker now keeps one instance per data folder: opening it again shows the window of the one already running. If that one does not answer within 10 seconds, Linker asks whether to end it and start again, and only ever ends its own program. Quitting always finishes within 12 seconds. If the system proxy was left pointing at Linker's port with nothing serving it, Linker turns it off at start. When another program really holds a port, Home names it. `linker daemon run` takes the same lock and exits with `already_running` when Linker is already running.
- **Update an outdated Linker Helper in one click:** in enhanced mode the Linker Helper runs the proxy core, and a Helper from an older Linker kept running old behaviour (Automatic, for one, fell back to a single fastest line). Home now shows **Update now** when the Helper is out of date, the tray menu has **Update Linker Helper**, the Apps, Lines and Policy groups pages say so, and `linker status` prints how to fix it. `linker helper update` does the same from the command line; the core moves to the new Helper by itself.
- **Apps show the line really used:** an app on Automatic shows the line its connections actually go through, the same as the Requests page, not the group's overall pick.

**中文**

**下载。** `Linker_v0.3.16_macos.dmg` 是 Mac 版，Apple 芯片和 Intel 都能用（也有 `_macos_universal.zip`、`_macos_arm64.zip`、`_macos_amd64.zip`）。`Linker_v0.3.16_windows_amd64.exe` 和 `_windows_arm64.exe` 是 Windows 版。`Linker_v0.3.16_linux_amd64.deb` / `_arm64.deb`、`.rpm` 和 `.AppImage` 是 Linux 版（Ubuntu 24.04、Debian 13、Fedora 39 及更新的版本）。`linker_v0.3.16_openwrt_arm64.ipk`、`_armv7.ipk`、`_amd64.ipk` 是 OpenWrt 路由器版（按路由器的 CPU 选）。`linker_v0.3.16_<系统>_<架构>` 压缩包里只有命令行工具，Linux 的也可以把 Linker 装成服务器。`SHA256SUMS` 是校验和。

这一版修复强制退出后 Linker 打不开的问题，并确保「自动」的改进在增强模式下真正生效。

- **不再陷入「端口被占用」循环：** 之前的 Linker 还在运行（例如卡在退出中）时再打开，不会再起第二份并因 10808、7900 端口被占用而失败。现在每个数据目录只运行一个 Linker：再次打开会直接显示已在运行的那个窗口；它 10 秒内没响应时，Linker 会询问是否结束它并重新启动，只会结束 Linker 自己的程序。退出最多 12 秒必定完成。如果系统代理还指向没人服务的 Linker 端口，启动时会自动关闭。端口真的被别的程序占用时，主页会显示是哪个程序。`linker daemon run` 也使用同一把锁，Linker 已在运行时以 `already_running` 退出。
- **一键更新过旧的 Linker Helper：** 增强模式下由 Linker Helper 运行代理内核，旧版 Linker 留下的 Helper 会继续沿用旧逻辑（比如「自动」会退回成全局一条最快线）。现在 Helper 过旧时主页会显示「立即更新」，托盘菜单有「更新 Linker Helper」，应用、线路、策略组页面也会提示，`linker status` 会给出修复方法。命令行可用 `linker helper update`，内核会自动切换到新的 Helper。
- **应用页显示实际使用的线路：** 设为「自动」的应用显示它的连接真正走的线路（和请求页一致），而不是分组的总体选择。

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

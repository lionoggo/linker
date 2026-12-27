<div align="center">
  <img src="cmd/linker-app/build/icon-256.png" width="112" alt="Linker 应用图标" />
  <h1>Linker</h1>
  <p><strong>看清网络，掌握每一条线路。</strong></p>
  <p>面向用户与 Agent 的代理客户端。桌面 App · 命令行 · 本地 API · MCP</p>
  <p><a href="README.md">English</a> · <strong>简体中文</strong> · <a href="README.zh-TW.md">繁體中文</a></p>
  <p>
    <a href="https://github.com/chenhg5/linker/releases/latest"><img src="https://img.shields.io/github/v/release/chenhg5/linker?style=flat-square&color=7891ad" alt="最新版本" /></a>
    <a href="https://github.com/chenhg5/linker/actions/workflows/ci.yml"><img src="https://github.com/chenhg5/linker/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--or--later-7891ad?style=flat-square" alt="许可证：GPL-3.0-or-later" /></a>
    <a href="https://t.me/+drzztMGCujJkYjY1"><img src="https://img.shields.io/badge/Telegram-group-26a5e4?style=flat-square&logo=telegram&logoColor=white" alt="Telegram 群组" /></a>
    <a href="https://linux.do"><img src="https://img.shields.io/badge/LINUX-DO-ffb003?style=flat-square&labelColor=3f3f46" alt="LINUX DO" /></a>
  </p>
  <p><a href="https://trendshift.io/repositories/394552?utm_source=trendshift-badge&amp;utm_medium=badge&amp;utm_campaign=badge-trendshift-394552" target="_blank" rel="noopener noreferrer"><img src="https://trendshift.io/api/badge/trendshift/repositories/394552/daily?language=Go" alt="chenhg5%2Flinker | Trendshift" width="250" height="55"/></a></p>
  <p><a href="https://github.com/chenhg5/linker/releases/latest">下载</a> · <a href="#快速开始">快速开始</a> · <a href="docs/agent-setup.md">接入 Agent</a> · <a href="#文档">文档</a> · <a href="https://t.me/+drzztMGCujJkYjY1">Telegram 群组</a></p>
</div>

---

<p align="center">
  <img src="docs/assets/linker-hero-zh.webp" width="1000" alt="Linker 桌面版与 iPhone 版：桌面首页的实时流量、当前线路、网络体检和应用连接，旁边是 iPhone 的首页和流量统计。" />
  <br />
  <sub>Linker macOS 版 · 简体中文界面</sub>
</p>

Linker 让桌面操作和 Agent 自动化共用同一个代理引擎。你可以查看流量走向，为应用和网站选择线路，通过可读的 YAML 配置、JSON 命令行或本地 API 检查结果。项目基于 [sing-box](https://sing-box.sagernet.org/) 内核，设计参考 Surge。

**桌面 App：** macOS、Windows，界面有简体中文、繁體中文和 English（跟随系统，或在设置里选）。**命令行：** macOS、Windows、Linux。下文介绍 `main` 分支的能力，各版本实际包含的功能请查看[更新记录](CHANGELOG.md)。

## Linker 能做什么

| | 能力 |
| --- | --- |
| **看清网络** | 查看实时流量和应用连接，进行网络体检，解释请求命中了哪条规则、使用了哪个节点；在「日志」页查看内核和 Linker 的日志（密钥已隐藏）。 |
| **决定流量走向** | 让应用和网站走固定节点、指定国家、自动最快线路、直连或拦截；支持规则、全局、直连模式。想默认直连、只让选中的应用走线路：用规则模式，把最后一条规则设为 `MATCH,DIRECT`。 |
| **用实测结果选线路** | 测量节点实际出口的国家和城市；自动选路参考真实下载速度，而非只看延迟。 |
| **局域网设备网关** | 手机、电视、游戏机把网关和 DNS 设成这台电脑，所有 TCP 和 UDP 都走 Linker（[网关模式](docs/lan-devices.md#gateway-mode)；需要增强模式，只在可信网络开启）。 |
| **多个代理端口** | 打开更多本地端口（[listener](docs/profile.md#listeners-and-sub-rules)），每个端口有自己的子规则表或线路，比如每个项目或设备一个端口。 |
| **使用自己的配置** | 导入分享链接、订阅（base64、Clash、sing-box JSON）、Clash/mihomo 配置以及 Surge 配置（`.conf`）和模块（`.sgmodule`），管理规则订阅与可读的 YAML 配置文件。 |
| **交给 Agent 操作** | 通过 CLI、本地 HTTP API、MCP 服务和可安装的 skill 操作同一引擎，支持结构化输出和修改预览。 |
| **区分浏览器 Profile** | 可选的 Dia/Chromium 扩展把独立 Profile 固定到指定节点，在打开网站前检查连接。 |
| **成为 tailnet 节点** | 在配置里加上 `tailscale` 块，Linker 自己就加入 tailnet（Tailscale 官方服务器或 Headscale）：按地址和 MagicDNS 名称访问其他设备、把某台设备当出口节点、收发 Taildrop 文件，不需要安装 Tailscale App。 |

**支持协议：** VLESS（REALITY / Vision）、VMess、Shadowsocks（含 2022 与支持的插件）、Trojan、Hysteria2、TUIC、SOCKS5、HTTP(S)。支持 WebSocket、gRPC、HTTP/2、HTTPUpgrade 传输和 uTLS 指纹。配置方式与限制见[配置参考](docs/profile.md)。

## 下载

这是 [chenhg5/linker](https://github.com/chenhg5/linker) 的分支。下列安装包是上游发布的版本，不含本分支新增的功能；要使用本分支，请从本仓库自行构建。

从 **[最新发布页](https://github.com/chenhg5/linker/releases/latest)** 下载程序及 `SHA256SUMS` 校验和文件。

要确认下载的文件确实由本仓库的发布工作流构建（v0.7.0 起），可用 [GitHub CLI](https://cli.github.com/) 运行 `gh attestation verify <文件> --repo chenhg5/linker`。
通过时会显示它来自哪个提交和哪次工作流运行；报错说明这个文件不是 Linker 发布工作流构建的。

| 平台 | 安装包 | 使用方法 |
| --- | --- | --- |
| **macOS · Apple 芯片与 Intel** | `Linker_<version>_macos.dmg` | 打开磁盘映像，将 Linker 拖入「应用程序」。也提供通用版与按芯片区分的 ZIP。 |
| **Windows · x64** | `Linker_<version>_windows_amd64.exe` | 直接打开，这就是桌面 App（`.zip` 里只有命令行工具）。需要 Microsoft WebView2，Windows 11 和多数 Windows 10 都自带；没有时 Linker 会提示下载。 |
| **Windows · ARM64** | `Linker_<version>_windows_arm64.exe` | ARM Windows 设备使用此版本，需要 WebView2。 |
| **Linux · x64 / ARM64（Debian、Ubuntu）** | `Linker_<version>_linux_<arch>.deb` | `sudo apt install ./Linker_<version>_linux_<arch>.deb`。包含 `linker` 命令行；更新通过新的安装包。 |
| **Linux · x64 / ARM64（Fedora）** | `Linker_<version>_linux_<arch>.rpm` | `sudo dnf install ./Linker_<version>_linux_<arch>.rpm`。包含 `linker` 命令行；更新通过新的安装包。Fedora 上的增强模式尚未验证。 |
| **Linux · x64 / ARM64（任意发行版）** | `Linker_<version>_linux_<arch>.AppImage` | `chmod +x` 后运行。需要把 `linker` 放进 `PATH` 时请用命令行压缩包。 |
| **OpenWrt 路由器 · arm64 / armv7 / x86-64** | `linker_<version>_openwrt_<arch>.ipk`（OpenWrt 24.10 及更早）或 `.apk`（25.12 及以后） | 在路由器上 `opkg install` 或 `apk add`，为整个局域网代理。见 [在 OpenWrt 上运行 Linker](docs/openwrt.md)（英文）。 |
| **安卓 · 手机和平板（Android 8.0 及以上）** | `Linker_<version>_android_arm64-v8a.apk` | 在手机上下载后打开即可安装（系统询问时允许浏览器或文件管理器安装应用）。`_android_universal.apk` 所有设备都能装。Linker 以 VPN 方式运行；新版 APK 可直接覆盖安装，线路会保留。见 [Linker 安卓版](android/README.md)（英文）。 |
| **iPhone 和 iPad** | TestFlight（测试版） | 暂未上架 App Store。在 [Telegram 群](https://t.me/+drzztMGCujJkYjY1)里申请 TestFlight 邀请。 |
| **Linux 服务器（无桌面）· x64 / ARM64** | `linker_<version>_linux_<arch>.tar.gz` | `sudo ./linker-linux-<arch> server install`：安装为 systemd 服务，用浏览器管理。见 [在 Linux 服务器上运行 Linker](docs/linux-server.md)（英文）。 |
| **命令行 · macOS / Windows / Linux** | `linker_<version>_<os>_<arch>` 压缩包 | 解压程序，将其所在目录加入 `PATH`。它不会随 App 更新；比 App 旧很多时，命令会在 stderr 提示。 |

部分 macOS 构建使用 ad-hoc 签名，部分 Windows 构建尚未签名。安装前请查看发布说明、核对校验和，并认真阅读操作系统的安全提示。Linker 提供客户端软件，节点或订阅需由你自行合法获取。

## 快速开始

1. 打开 Linker，导入节点链接或订阅。
2. 选择线路，启用系统代理。按应用或网站分流时使用**规则模式**。
3. 在「规则」页为应用或网站设置走向，通过「请求」页和网络体检核对效果。

在 macOS 上，打开 App 会将内置 CLI 链接到 `~/.local/bin`。运行下列命令时请保持 App 运行，必要时将该目录加入 `PATH`。其他平台可使用命令行压缩包；不使用桌面 App 时，在另一个终端运行 `linker daemon run` 启动服务。

```bash
linker status
linker node list
linker node test --group Proxy
linker route explain --host api.openai.com --process Cursor
linker conn list
```

也可以从终端导入并选择自己的线路：

```bash
# 请将占位内容替换为你合法获取的订阅地址和实际节点名称。
linker sub add --name my-subscription --url "https://your-subscription-url" --group Proxy
linker core start --system-proxy
linker group select --group Proxy --member "YOUR_NODE_NAME"
```

请妥善保管订阅地址、节点凭据和 API token。

<details>
<summary><strong>数据目录与网络模式</strong></summary>

| 平台 | 默认数据目录 |
| --- | --- |
| macOS | `~/Library/Application Support/linker` |
| Windows | `%AppData%\linker` |
| Linux | `~/.config/linker` |

使用 `LINKER_HOME` 或 `--home` 可以指定其他目录。桌面 App 在进程内运行 daemon；关闭窗口后仍会继续运行，需要停止时请从菜单栏或托盘退出。菜单栏（托盘）菜单还能切换模式、系统代理、增强模式和主要策略组的线路（带延迟），显示网速，并复制终端代理命令。其中的 **应用和网站** 子菜单可以改每个有单独线路的应用、网站类别、网站或规则列表用哪条线路：最多十行，最近十分钟用过的应用排在前面，其余点 **更多…** 打开请求页或规则页。在 macOS 上，最上面一行是 **当前应用**，即最前面的那个应用（需要 Linker 见过它联网），没有单独线路的应用也会显示；macOS 告诉 Linker 哪个应用在最前面不需要任何权限。在 Windows 上，右键点击任务栏上的 Linker 图标（或固定到任务栏的图标）会显示跳转列表，提供同样的常用命令：规则、全局和直连模式，打开 Linker 和退出 Linker；参见 [Windows 跳转列表](docs/windows-build.md#taskbar-jump-list)。

系统代理覆盖遵循该设置的应用。[main 分支的 macOS 增强模式](docs/enhanced-mode.md)通过虚拟网络接口（TUN）接管不遵循系统代理的应用流量，需安装特权 helper 并获得管理员授权。它与浏览器扩展的 Profile 分流是不同的功能。

可在 **设置 › 全局快捷键** 自定义或清空快捷键，默认全部留空。支持情况和使用方式见[全局快捷键](docs/hotkeys.md)。

本分支不会自动更新：不检查、不提示也不安装上游发布的版本。新版本需要自行构建并手动安装，当前版本见 **设置 › 版本**。

</details>

## 交给 Agent

把这段提示交给你的 Agent：

> 请阅读 https://raw.githubusercontent.com/chenhg5/linker/main/docs/agent-setup.md ，按步骤接入 Linker。完成后运行 `linker status`，告诉我结果和你能帮我做什么。

或直接配置：

```bash
linker skill install
claude mcp add linker -- linker mcp
```

其他 MCP 客户端可将 `linker mcp` 作为 stdio 服务运行。[Agent 接入指南](docs/agent-setup.md)介绍如何寻找 CLI、安装 skill 和检查连接。

| 接口 | 入口 |
| --- | --- |
| **发现命令** | `linker schema` 以 JSON 列出命令、参数和退出码。 |
| **解释分流** | `linker route explain --host example.com` 显示匹配的规则和线路。`linker route check` 按 Linker 现在的设置真实访问几个本地网站（按你的规则选中国、俄罗斯或伊朗的）、Google、YouTube、GitHub、ChatGPT 和 Claude，显示每个的延迟、实际匹配的规则和出口线路，看起来不对时给出提示；只代表本机经代理端口的路径（[会发送什么](docs/privacy.md)）。 |
| **编辑规则** | `linker rule check --rule ...` 只校验不保存；`linker rule set --index N --rule ...` 原地修改一条；`linker rule types` 列出规则类型和可用策略。 |
| **查看流量** | `linker traffic show`、`linker performance show`（Linker 自身占用的内存和 CPU，以及核心重启耗时）、`linker conn list`、`linker request list`（最近的请求记录，活跃连接带实时速度；`--q 'github -chrome'` 搜索时多个词都要匹配、`-词` 表示排除，`--collapse` 把连续重复的请求合成一行并显示 ×N；请求页也一样，还可以暂停）、`linker request apps`（按应用汇总：活跃连接、当前速度和流量，最快的在前；即请求页的「按应用」视图）、`linker stats show`（按天、按月统计流量，可以按 App 或线路看）、`linker network show`（当前网络和生效的网络策略）、`linker event list`，以及 `linker log list` / `linker log tail`（内核和 Linker 的日志，密钥已隐藏）。`linker diag export` 导出一份不含密钥、可以发给支持人员的诊断报告；加 `--profile 15` 还会记录 Linker 的时间花在哪里（CPU 占用高或卡住时用）。 |
| **检查实际出口** | `linker node locate` 测量出口国家与城市。 |
| **预览修改** | 修改类命令支持 `--dry-run`；配置编辑支持版本检查。 |
| **本地 API** | 详见 [HTTP API 参考](docs/api.md)，凭据应只保留在本机。 |

stdout 不是终端时，CLI 输出 JSON；错误包含代码、说明、建议和是否可重试。修改线路前先读取当前状态，不要在 Agent 日志中暴露订阅与凭据。

## 浏览器 Profile 启动器

可选的 **[Dia / Chromium 扩展](browser-extension/README.md)** 是 macOS 原型，配有独立的本机桥。它复用 Linker 现有 CLI 和带认证的浏览器入口，Linker 无需理解扩展的业务逻辑。

- 把一个独立 Profile 的全部网页代理流量固定到指定节点，包含手动打开的网站。
- 按名称、国家、城市或订阅搜索线路，支持本地收藏与最近选择。
- 实时检查线路、出口和连接质量，通过后再打开收藏的网站。
- 可选守护启动器打开的标签及可归属的子标签；检测到异常后阻断新请求并关闭这些标签。
- 对明确开启接口的 Profile，本机 Agent 可通过 `linker-launcher guide` 和 [Agent API 文档](browser-extension/docs/AGENT.md)进行配置。

这是**尽力而为的会话守护，不是零泄漏防火墙**。手动打开的标签不会自动纳入守护；完整重启浏览器后恢复的标签需从启动器重新打开。检测延迟、协议覆盖及其他限制见扩展文档。

## 文档

| 指南 | 内容 |
| --- | --- |
| [Agent 接入](docs/agent-setup.md) | 将本机 Agent 连接到 Linker。 |
| [配置参考](docs/profile.md) | 节点、策略组、分流规则和导入。 |
| [模块](docs/modules.md) | 整体开关的规则集，支持 Surge `.sgmodule`。 |
| [HTTP API](docs/api.md) | 本地自动化接口约定。 |
| [增强模式](docs/enhanced-mode.md) | TUN、特权 helper 及其边界。 |
| [内置 tailnet（Tailscale）](docs/profile.md#tailnet) | 让 Linker 成为 tailnet 节点：其他设备、出口节点、Taildrop，以及对应的命令和工具。 |
| [隧道与路由体检（macOS）](docs/network-audit.md) | 只读路由与 DNS 检查、改动记录及恢复边界。 |
| [术语对照](docs/terminology.md) | 界面用词的简体、繁体与英文对照。 |
| [浏览器扩展](browser-extension/README.md) | 安装、配置和验证启动器。 |
| [架构设计](docs/research-architecture.md) | 设计与工程背景。 |
| [更新记录](CHANGELOG.md) | 发布内容与兼容性说明。 |

<details>
<summary><strong>构建、开发与发布</strong></summary>

CLI 需要 Go 1.26+。桌面构建还需要对应平台的原生构建工具；macOS 请安装 Xcode 命令行工具。

```bash
make build        # bin/linker，包含所需的 sing-box 功能标签
make vet
make test         # Go race 测试
make preview-app  # macOS 上独立的 Linker Preview
```

`make app` 构建 `bin/Linker.app`。开发时建议使用 `make preview-app`：它具有独立的 bundle ID、数据目录、API 端口 9098、CLI `linker-preview` 和登录项，可与正式 App 并行运行，无需替换正式 App 或改动其配置。macOS App 为[玻璃侧边栏](docs/appearance.md#glass-sidebar-macos)使用了一个 WebKit 私有 API，Mac App Store 不允许；`MAC_APP_TAGS=` 可将其去掉。

开发界面时运行 `cd web && npm install`，使用独立的 `LINKER_HOME` 启动 `linker daemon run`，再以 `LINKER_TOKEN=<daemon.json 中的 token> npm run dev` 启动前端。`make web` 重建内嵌界面。不要提交 daemon token 或真实配置。

版本标签会触发[发布工作流](.github/workflows/release.yml)，打标签前请更新 `CHANGELOG.md`。发布前它会为每个文件生成构建来源证明（在签名和公证之后），失败则什么都不发布。[Mac 打包脚本](scripts/mac-package.sh)生成安装包，Developer ID 签名与公证依赖发布密钥配置；当前签名方式以工作流为准。发布之后，工作流会在 Linux、Windows 和 macOS 上下载安装包并检查（[scripts/verify-release.sh](scripts/verify-release.sh)：校验和、来源证明、版本号、`.deb` 与 AppImage 内容、Mac 公证），摘要里列出每个任务排队和运行的时间（[scripts/release-jobs-report.sh](scripts/release-jobs-report.sh)：Mac 任务没排到机器时会直接写明）。要重新检查已发布的版本，可以手动运行工作流并勾选 `verify_only`；两个脚本也能在本地运行（`scripts/verify-release.sh vX.Y.Z`、`scripts/release-jobs-report.sh <run id>`）。

</details>

## 合规使用与风险说明

- **仅限合法、授权的用途。** 请将 Linker 用于正当的网络访问、开发和管理，遵守适用法律法规、网络管理规定及服务条款。禁止用于违法活动、未经授权的访问、诈骗、侵权或其他滥用。
- **了解信任边界。** Linker 不提供代理服务，也不为第三方服务商背书。节点、订阅和规则由你自行选择，其运营方可能接触流量元数据或未加密内容。
- **不存在绝对保护。** 代理不保证匿名、隐私、安全或任何服务的可访问性。规则错误、线路故障、DNS 行为及浏览器与操作系统限制都会影响结果。增强模式会改变系统网络；浏览器守护存在上文说明的边界。
- **保护凭据与数据。** 妥善保管凭据，审阅配置修改，并备份重要配置。切换线路或自动关闭守护标签可能中断工作，导致未保存内容丢失。
- **按现状提供。** 软件依照 [GPL 许可证](LICENSE)提供，在许可证规定范围内不提供担保。你应对自己的配置方式和使用行为负责。

### 局域网设备

在**设备**页共享 HTTP/SOCKS5 代理、为设备命名并选择线路。已知 MAC 时，名称、规则和新流量统计跟随设备，不随 IP 变化而拆开；未知时按 IP 显示。手机的私有 Wi-Fi MAC 可能轮换，旧 IP 规则不会自动转换。详见 [设备与限制](docs/lan-devices.md)。

## 许可证

[GPL-3.0-or-later](LICENSE)。Linker 内嵌 sing-box，遵循 GPL-3.0-or-later。Linker 是独立项目，与 sing-box 或 Surge 不存在隶属或背书关系。

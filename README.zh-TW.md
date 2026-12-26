<div align="center">
  <img src="cmd/linker-app/build/icon-256.png" width="112" alt="Linker 應用程式圖示" />
  <h1>Linker</h1>
  <p><strong>看清網路，掌握每一條線路。</strong></p>
  <p>面向使用者與 Agent 的代理用戶端。桌面 App · 命令列 · 本機 API · MCP</p>
  <p><a href="README.md">English</a> · <a href="README.zh-CN.md">简体中文</a> · <strong>繁體中文</strong></p>
  <p>
    <a href="https://github.com/chenhg5/linker/releases/latest"><img src="https://img.shields.io/github/v/release/chenhg5/linker?style=flat-square&color=7891ad" alt="最新版本" /></a>
    <a href="https://github.com/chenhg5/linker/actions/workflows/ci.yml"><img src="https://github.com/chenhg5/linker/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0--or--later-7891ad?style=flat-square" alt="授權條款：GPL-3.0-or-later" /></a>
  </p>
  <p><a href="https://github.com/chenhg5/linker/releases/latest">下載</a> · <a href="#快速開始">快速開始</a> · <a href="docs/agent-setup.md">連接 Agent</a> · <a href="#文件">文件</a></p>
</div>

---

<p align="center">
  <img src="docs/assets/linker-home.png" width="1000" alt="Linker 桌面首頁：即時流量、目前線路、網路健檢與應用程式連線。" />
  <br />
  <sub>Linker macOS 版 · 簡體中文介面</sub>
</p>

Linker 讓桌面操作和 Agent 自動化共用同一個代理引擎。你可以查看流量去向，為應用程式和網站選擇線路，透過可讀的 YAML 設定、JSON 命令列或本機 API 檢查結果。專案以 [sing-box](https://sing-box.sagernet.org/) 為核心，設計參考 Surge。

**桌面 App：** macOS、Windows，介面有繁體中文、简体中文和 English（跟隨系統，或在設定裡選擇）。**命令列：** macOS、Windows、Linux。下文介紹 `main` 分支的功能，各版本實際包含的內容請查看[更新紀錄](CHANGELOG.md)。

## Linker 能做什麼

| | 功能 |
| --- | --- |
| **看清網路** | 查看即時流量與應用程式連線，進行網路健檢，解釋請求符合哪條規則、使用哪個節點；在「日誌」頁查看核心和 Linker 的日誌（金鑰已隱藏）。 |
| **決定流量去向** | 讓應用程式和網站使用固定節點、指定國家、自動最快線路、直連或封鎖；支援規則、全域、直連模式。 |
| **依實測結果選線路** | 測量節點實際出口的國家與城市；自動選路參考真實下載速度，而非只看延遲。 |
| **使用自己的設定** | 匯入分享連結、訂閱與 Clash/mihomo 設定，管理規則訂閱和可讀的 YAML 設定檔。 |
| **交給 Agent 操作** | 透過 CLI、本機 HTTP API、MCP 服務及可安裝的 skill 操作同一引擎，支援結構化輸出與修改預覽。 |
| **區分瀏覽器 Profile** | 選用的 Dia/Chromium 擴充功能將獨立 Profile 固定到指定節點，在開啟網站前檢查連線。 |
| **成為 tailnet 節點** | 在設定檔加上 `tailscale` 區塊，Linker 本身就加入 tailnet（Tailscale 官方伺服器或 Headscale）：依位址與 MagicDNS 名稱存取其他裝置、把某台裝置當出口節點、收發 Taildrop 檔案，不必安裝 Tailscale App。 |

**支援協定：** VLESS（REALITY / Vision）、VMess、Shadowsocks（含 2022 與支援的外掛）、Trojan、Hysteria2、TUIC、SOCKS5、HTTP(S)。支援 WebSocket、gRPC、HTTP/2、HTTPUpgrade 傳輸及 uTLS 指紋。設定方式與限制見[設定參考](docs/profile.md)。

## 下載

從 **[最新版本頁面](https://github.com/chenhg5/linker/releases/latest)** 下載程式與 `SHA256SUMS` 校驗碼檔案。

| 平台 | 安裝套件 | 使用方式 |
| --- | --- | --- |
| **macOS · Apple 晶片與 Intel** | `Linker_<version>_macos.dmg` | 開啟磁碟映像檔，將 Linker 拖入「應用程式」。亦提供通用版與各晶片版本的 ZIP。 |
| **Windows · x64** | `Linker_<version>_windows_amd64.exe` | 執行桌面 App，需要 Microsoft WebView2。 |
| **Windows · ARM64** | `Linker_<version>_windows_arm64.exe` | ARM Windows 裝置使用此版本，需要 WebView2。 |
| **Linux 伺服器（無桌面）· x64 / ARM64** | `linker_<version>_linux_<arch>.tar.gz` | `sudo ./linker-linux-<arch> server install`：安裝為 systemd 服務，用瀏覽器管理。見 [在 Linux 伺服器上執行 Linker](docs/linux-server.md)（英文）。 |
| **命令列 · macOS / Windows / Linux** | `linker_<version>_<os>_<arch>` 壓縮檔 | 解壓縮程式，將其所在目錄加入 `PATH`。 |

部分 macOS 建置使用 ad-hoc 簽章，部分 Windows 建置尚未簽章。安裝前請查看版本說明、核對校驗碼，並仔細閱讀作業系統的安全提示。Linker 提供用戶端軟體，節點或訂閱需由你自行合法取得。

## 快速開始

1. 開啟 Linker，匯入節點連結或訂閱。
2. 選擇線路，啟用系統代理。依應用程式或網站分流時使用**規則模式**。
3. 在「應用程式」或「網站」中設定各自的流量去向，透過即時連線與網路健檢確認效果。

在 macOS 上，開啟 App 會將內建 CLI 連結到 `~/.local/bin`。執行下列命令時請保持 App 執行，必要時將該目錄加入 `PATH`。其他平台可使用命令列壓縮檔；不使用桌面 App 時，在另一個終端機執行 `linker daemon run` 啟動服務。

```bash
linker status
linker node list
linker node test --group Proxy
linker route explain --host api.openai.com --process Cursor
linker conn list
```

也可以從終端機匯入並選擇自己的線路：

```bash
# 請將佔位內容替換為你合法取得的訂閱網址與實際節點名稱。
linker sub add --name my-subscription --url "https://your-subscription-url" --group Proxy
linker core start --system-proxy
linker group select --group Proxy --member "YOUR_NODE_NAME"
```

請妥善保管訂閱網址、節點憑證與 API token。

<details>
<summary><strong>資料目錄與網路模式</strong></summary>

| 平台 | 預設資料目錄 |
| --- | --- |
| macOS | `~/Library/Application Support/linker` |
| Windows | `%AppData%\linker` |
| Linux | `~/.config/linker` |

使用 `LINKER_HOME` 或 `--home` 可以指定其他目錄。桌面 App 在處理程序內執行 daemon；關閉視窗後仍會繼續執行，需要停止時請從選單列或系統匣結束程式。選單列（系統匣）選單還能切換模式、系統代理、增強模式和主要策略群組的線路（含延遲），顯示網速，並複製終端機代理指令。在 Windows 上，以滑鼠右鍵按一下工作列上的 Linker 圖示（或釘選到工作列的圖示）會顯示捷徑清單，提供同樣的常用命令：規則、全域和直連模式，開啟 Linker 和結束 Linker；參見 [Windows 捷徑清單](docs/windows-build.md#taskbar-jump-list)。

系統代理涵蓋遵循該設定的應用程式。[main 分支的 macOS 增強模式](docs/enhanced-mode.md)透過虛擬網路介面（TUN）處理不遵循系統代理的應用程式流量，需安裝特權 helper 並取得管理員授權。它與瀏覽器擴充功能的 Profile 分流是不同的功能。

桌面 App 每隔幾小時檢查一次新版本。在 **設定 › 版本與更新** 可以查看更新內容；點「更新並重新啟動」後，App 會下載新版本，依發布頁的校驗和驗證（macOS 上還會確認經過 Apple 公證），然後重新啟動到新版本。預覽版不會自動更新。

</details>

## 交給 Agent

把這段提示交給你的 Agent：

> 請閱讀 https://raw.githubusercontent.com/chenhg5/linker/main/docs/agent-setup.md ，依步驟連接 Linker。完成後執行 `linker status`，告訴我結果與你能協助的事情。

或直接設定：

```bash
linker skill install
claude mcp add linker -- linker mcp
```

其他 MCP 用戶端可將 `linker mcp` 作為 stdio 服務執行。[Agent 連接指南](docs/agent-setup.md)介紹如何尋找 CLI、安裝 skill 與檢查連線。

| 介面 | 入口 |
| --- | --- |
| **探索命令** | `linker schema` 以 JSON 列出命令、參數與結束代碼。 |
| **解釋分流** | `linker route explain --host example.com` 顯示符合的規則與線路。 |
| **編輯規則** | `linker rule check --rule ...` 只驗證不儲存；`linker rule set --index N --rule ...` 原地修改一條；`linker rule types` 列出規則類型與可用策略。 |
| **查看流量** | `linker traffic show`、`linker performance show`（Linker 本身佔用的記憶體和 CPU，以及核心重新啟動耗時）、`linker conn list`、`linker request list`（最近的請求記錄）、`linker stats show`（按天、按月統計流量，可按 App 或線路看）、`linker network show`（目前網路與生效的網路策略）、`linker event list`，以及 `linker log list` / `linker log tail`（核心和 Linker 的日誌，金鑰已隱藏）。`linker diag export` 匯出一份不含金鑰、可以傳給支援人員的診斷報告。 |
| **檢查實際出口** | `linker node locate` 測量出口國家與城市。 |
| **預覽修改** | 修改類命令支援 `--dry-run`；設定編輯支援版本檢查。 |
| **本機 API** | 詳見 [HTTP API 參考](docs/api.md)，憑證應僅保留在本機。 |

stdout 不是終端機時，CLI 輸出 JSON；錯誤包含代碼、說明、建議與是否可重試。修改線路前先讀取目前狀態，不要在 Agent 紀錄中暴露訂閱與憑證。

## 瀏覽器 Profile 啟動器

選用的 **[Dia / Chromium 擴充功能](browser-extension/README.md)** 是 macOS 原型，配有獨立的本機橋接程式。它重用 Linker 現有的 CLI 與需驗證身分的瀏覽器入口，Linker 不需要理解擴充功能的業務邏輯。

- 將一個獨立 Profile 的全部網頁代理流量固定到指定節點，包含手動開啟的網站。
- 依名稱、國家、城市或訂閱搜尋線路，支援本機收藏與最近選擇。
- 即時檢查線路、出口與連線品質，通過後才開啟收藏的網站。
- 可選擇守護由啟動器開啟的分頁及可辨識歸屬的子分頁；偵測到異常後封鎖新請求並關閉這些分頁。
- 對明確啟用介面的 Profile，本機 Agent 可透過 `linker-launcher guide` 與 [Agent API 文件](browser-extension/docs/AGENT.md)進行設定。

這是**盡力而為的工作階段守護，不是零洩漏防火牆**。手動開啟的分頁不會自動納入守護；完整重新啟動瀏覽器後還原的分頁需從啟動器重新開啟。偵測延遲、協定涵蓋範圍及其他限制見擴充功能文件。

## 文件

| 指南 | 內容 |
| --- | --- |
| [Agent 連接](docs/agent-setup.md) | 將本機 Agent 連接到 Linker。 |
| [設定參考](docs/profile.md) | 節點、策略群組、分流規則與匯入。 |
| [模組](docs/modules.md) | 整體開關的規則集，支援 Surge `.sgmodule`。 |
| [HTTP API](docs/api.md) | 本機自動化介面約定。 |
| [增強模式](docs/enhanced-mode.md) | TUN、特權 helper 及其邊界。 |
| [內建 tailnet（Tailscale）](docs/profile.md#tailnet) | 讓 Linker 成為 tailnet 節點：其他裝置、出口節點、Taildrop，以及對應的命令與工具。 |
| [隧道與路由健檢（macOS）](docs/network-audit.md) | 唯讀路由與 DNS 檢查、變更記錄及復原邊界。 |
| [術語對照](docs/terminology.md) | 介面用詞的繁體、簡體與英文對照。 |
| [瀏覽器擴充功能](browser-extension/README.md) | 安裝、設定與驗證啟動器。 |
| [架構設計](docs/research-architecture.md) | 設計與工程背景。 |
| [更新紀錄](CHANGELOG.md) | 發布內容與相容性說明。 |

<details>
<summary><strong>建置、開發與發布</strong></summary>

CLI 需要 Go 1.26+。桌面建置還需要對應平台的原生建置工具；macOS 請安裝 Xcode 命令列工具。

```bash
make build        # bin/linker，包含所需的 sing-box 功能標籤
make vet
make test         # Go race 測試
make preview-app  # macOS 上獨立的 Linker Preview
```

`make app` 建置 `bin/Linker.app`。開發時建議使用 `make preview-app`：它具有獨立的 bundle ID、資料目錄、API 連接埠 9098、CLI `linker-preview` 與登入項目，可與正式 App 同時執行，不需替換正式 App 或改動其設定。macOS App 為[玻璃側邊欄](docs/appearance.md#glass-sidebar-macos)使用了一個 WebKit 私有 API，Mac App Store 不允許；`MAC_APP_TAGS=` 可將其移除。

開發介面時執行 `cd web && npm install`，使用獨立的 `LINKER_HOME` 啟動 `linker daemon run`，再以 `LINKER_TOKEN=<daemon.json 中的 token> npm run dev` 啟動前端。`make web` 重新建置內嵌介面。不要提交 daemon token 或真實設定檔。

版本標籤會觸發[發布工作流程](.github/workflows/release.yml)，加上標籤前請更新 `CHANGELOG.md`。[Mac 打包指令碼](scripts/mac-package.sh)產生安裝套件，Developer ID 簽章與公證依賴發布金鑰設定；目前的簽章方式以工作流程為準。發布之後，工作流程會在 Linux、Windows 和 macOS 上下載安裝套件並檢查（[scripts/verify-release.sh](scripts/verify-release.sh)：校驗和、版本號、`.deb` 與 AppImage 內容、Mac 公證），摘要裡列出每個工作排隊和執行的時間（[scripts/release-jobs-report.sh](scripts/release-jobs-report.sh)：Mac 工作沒排到機器時會直接寫明）。要重新檢查已發布的版本，可以手動執行工作流程並勾選 `verify_only`；兩個指令碼也能在本機執行（`scripts/verify-release.sh vX.Y.Z`、`scripts/release-jobs-report.sh <run id>`）。

</details>

## 合規使用與風險說明

- **僅限合法、經授權的用途。** 請將 Linker 用於正當的網路存取、開發與管理，遵守適用法律、網路管理規範及服務條款。禁止用於違法活動、未經授權的存取、詐騙、侵權或其他濫用。
- **了解信任邊界。** Linker 不提供代理服務，也不為第三方服務商背書。節點、訂閱與規則由你自行選擇，其營運方可能接觸流量中繼資料或未加密內容。
- **不存在絕對保護。** 代理不保證匿名、隱私、安全或任何服務的可存取性。規則錯誤、線路故障、DNS 行為及瀏覽器與作業系統限制都會影響結果。增強模式會改變系統網路；瀏覽器守護存在上文說明的邊界。
- **保護憑證與資料。** 妥善保管憑證，檢視設定修改，並備份重要設定檔。切換線路或自動關閉受守護分頁可能中斷工作，導致未儲存內容遺失。
- **依現狀提供。** 軟體依照 [GPL 授權條款](LICENSE)提供，於授權條款規定範圍內不提供擔保。你應對自己的設定方式與使用行為負責。

## 授權條款

[GPL-3.0-or-later](LICENSE)。Linker 內嵌 sing-box，遵循 GPL-3.0-or-later。Linker 是獨立專案，與 sing-box 或 Surge 不存在隸屬或背書關係。

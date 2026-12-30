# Terminology

The words the app uses in its three languages. Traditional Chinese follows
Taiwan's usage, not a character-by-character conversion of the Simplified
text. New texts reuse these words; `web/src/i18n.tsx` holds the
dictionaries (`en`, `zh`, `zhTW`).

## Linker's own terms

These were settled when the UI was reviewed (LNK-43).

| English | 简体中文 | 繁體中文 | Notes |
| --- | --- | --- | --- |
| Line | 线路 | 線路 | Everyday pages. The sidebar's *Lines*. |
| Node | 节点 | 節點 | Only in technical places: policy groups, profile, export. |
| Policy group | 策略组 | 策略群組 | |
| Rule | 规则 | 規則 | |
| Subscription | 订阅 | 訂閱 | |
| Profile | 配置文件 | 設定檔 | `profile.yaml` and its page. |
| Overview (sidebar, home page) | 概览 | 總覽 | The first page. Phone apps keep 首页 / Home. |
| At a glance (Overview card) | 一览 | 一覽 | Not 概览 / 總覽, which name the page. |
| Proxy / Activity / Tools (sidebar groups) | 代理 / 活动 / 工具 | 代理 / 活動 / 工具 | Lines, Rules, Devices / Requests, Data usage, Logs / Diagnostics, Tunnel audit, AI assistant. |
| Configuration (sidebar group) | 配置 | 組態 | Holds Profile and Backup & restore. |
| Outbound mode (menu bar) | 出站模式 | 出站模式 | The menu row holding Rule, Global and Direct. |
| Backup & restore | 配置备份 | 設定備份 | The page's Chinese name was chosen by the owner. |
| Recovery point | 恢复点 | 還原點 | |
| Preview restore | 预览恢复 | 預覽還原 | Restored, not rolled back. |
| Enhanced mode | 增强模式 | 增強模式 | TUN. |
| System proxy | 系统代理 | 系統代理 | |
| Rule / Global / Direct (modes) | 规则 / 全局 / 直连 | 規則 / 全域 / 直連 | |
| Network check | 网络体检 | 網路健檢 | |
| Tunnel audit | 隧道体检 | 隧道健檢 | |
| Temporary rule / route | 临时规则 / 临时路由 | 臨時規則 / 臨時路由 | |
| Module | 模块 | 模組 | |
| Data usage | 流量统计 | 流量統計 | |
| Apps | 应用 | 應用程式 | Running text in both Chinese forms also says "App". |
| Devices | 设备 | 裝置 | |
| Plan (subscription) | 套餐 | 方案 | |
| Tailnet (built-in) | 内置 tailnet | 內建 tailnet | The profile's `tailscale` block. "tailnet" stays in English in running text. |
| Off / External app / Built-in (Tailscale) | 关闭 / 外部 App / 内置 | 關閉 / 外部 App / 內建 | Who runs Tailscale, in Settings › Sharing. |
| Exit node | 出口节点 | 出口節點 | A tailnet peer that carries this computer's internet traffic. |
| Taildrop | Taildrop | Taildrop | Sending files to a tailnet device; the product's own name. |

## General words (Traditional Chinese)

Where Taiwan uses a different word from mainland Chinese:

| English | 简体中文 | 繁體中文 |
| --- | --- | --- |
| Settings | 设置 | 設定 |
| Advanced | 高级 | 進階 |
| General | 通用 | 一般 |
| Default | 默认 | 預設 |
| Network | 网络 | 網路 |
| LAN | 局域网 | 區域網路 |
| Port | 端口 | 連接埠 |
| Address (IP) | 地址 | 位址 |
| URL | 地址 / 链接 | 網址 / 連結 |
| Domain | 域名 | 網域 |
| Server | 服务器 | 伺服器 |
| File | 文件 | 檔案 |
| Information | 信息 | 資訊 |
| Message | 消息 | 訊息 |
| Video | 视频 | 影片 |
| Program | 程序 / 进程 | 程式 |
| Background service (daemon) | 后台 | 背景程式 |
| Terminal | 终端 | 終端機 |
| Command line | 命令行 | 命令列 |
| Script | 脚本 | 指令碼 |
| Import / Export | 导入 / 导出 | 匯入 / 匯出 |
| Save | 保存 | 儲存 |
| Add | 添加 | 新增 |
| Open (an app, a switch) | 打开 / 开启 | 開啟 |
| Quit | 退出 | 結束 |
| Restart | 重启 | 重新啟動 |
| Apply (a change) | 应用 | 套用 |
| Resume | 恢复 | 恢復 |
| Restore (a backup) | 恢复 | 還原 |
| Revert changes | 撤销修改 | 還原修改 |
| Refresh | 刷新 | 重新整理 |
| Load | 加载 | 載入 |
| Search | 搜索 | 搜尋 |
| Detect | 检测 | 偵測 |
| Real-time | 实时 | 即時 |
| Timed out | 超时 | 逾時 |
| Global | 全局 | 全域 |
| Custom | 自定义 | 自訂 |
| Permission | 权限 | 權限 |
| Access | 访问 | 存取 |
| Support (a feature) | 支持 | 支援 |
| Regular expression | 正则 | 正規表示式 |
| Match | 匹配 | 比對 |
| Certificate | 证书 | 憑證 |
| Protocol | 协议 | 協定 |
| Cache | 缓存 | 快取 |
| Log | 日志 | 記錄 |
| Session | 会话 | 工作階段 |
| Client | 客户端 | 用戶端 |
| Gateway | 网关 | 閘道 |
| Menu bar | 菜单栏 | 選單列 |
| Notification area (Windows) | 托盘 | 系統匣 |
| Double-click | 双击 | 按兩下 |
| Drag | 拖动 | 拖曳 |
| QR code | 二维码 | QR Code |
| Placeholder | 占位符 | 預留文字 |
| Released (a version) | 发布 | 發布 |

Both Chinese forms quote with 「」 and keep Latin names (Linker, Clash,
Surge, Wi-Fi, DNS, TLS) as they are.

## Which language is used

- **The app's pages** follow Settings › Language: System, 简体中文,
  繁體中文 or English. *System* uses the first entry in one of
  these languages in the system's preferred languages: Chinese for
  Taiwan, Hong Kong or Macau, or in the Hant script (zh-TW, zh-HK, zh-MO,
  zh-Hant), is Traditional; other Chinese is Simplified; without one it is
  English.
- **The tray menu, system notifications and the helper's password prompt**
  use the language chosen in Settings too, else the system language, by
  the same rule
  (`internal/i18n.Detect`): macOS's preferred languages, Windows' display
  languages, or `LANGUAGE`, `LC_ALL`, `LC_MESSAGES` and `LANG` on Linux.
- **Release notes** in the update dialog show a `**繁體中文**` section to
  Traditional readers when the release has one, otherwise the `**中文**`
  section. English readers see the English text.

## Checks

- Every key exists in all three dictionaries (`internal/i18n/webdict`), and
  every summary, reason, notification and module code has a text in each
  (`internal/api`, `internal/notify`, `internal/profile` tests).
- Every translated text has the English text's `{placeholders}`, and
  counts have the plural forms the language needs (`internal/i18n/webdict`).
- Traditional texts must not contain Simplified-only characters; the list
  is `internal/i18n/simplified.txt`, used by the Go tests and by
  `make ui-smoke`, which also walks every page in Traditional Chinese.

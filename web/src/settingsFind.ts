// Search in Settings: which rows a query keeps. Every word of the query must
// be in what the row says (its title, hint and section) or in the other
// words people use for it, in any of the app's languages.

// words are those other names, by row.
export const words = {
  account: "sign out log out logout password 退出登录 登出 密码 密碼",
  backup: "restore export import webdav icloud 恢复 恢復 还原 還原 导出 匯出 导入 匯入 同步",
  guide: "onboarding tutorial welcome help 引导 引導 教程 教學 新手 帮助 說明",
  update: "version upgrade release changelog 版本 升级 升級 更新",
  lang: "language english chinese 语言 語言 中文 英文 繁体 繁體 简体 簡體",
  theme: "dark light night mode appearance 深色 浅色 淺色 夜间 夜間 暗黑 外观 外觀 主题 主題",
  accent: "color colour theme 颜色 顏色 配色 强调色 強調色",
  login: "start at login startup boot autostart launch auto start 开机 開機 自启 自啟 自动启动 自動啟動 启动 啟動",
  silent: "hidden minimized background startup boot 静默 靜默 后台 背景 最小化 开机 開機",
  light: "memory ram webview 内存 記憶體 省内存 轻量 輕量",
  dock: "dock icon 程序坞 图标 圖示",
  menuSpeed: "menu bar tray status bar network speed 菜单栏 選單列 托盘 系統匣 网速 網速",
  links: "url scheme clash linker:// deep link 链接 連結 一键导入 一鍵匯入",
  tun: "tun vpn virtual network card adapter enhanced mode helper global all apps games 增强 增強 虚拟网卡 虛擬網卡 网卡 網卡 全局 接管 游戏 遊戲",
  tailscale: "tailscale zerotier vpn mesh bypass 组网 組網 绕过 繞過",
  lan: "lan share gateway phone tv devices 局域网 區域網路 共享 网关 閘道 手机 手機 电视 電視 热点",
  networks: "wifi wi-fi ssid network home office router 无线 無線 路由器 公司 家里 家裡 自动切换 自動切換",
  notes: "notify alert push message 提醒 推送 通知 消息",
  ports: "port mixed listen socks http 端口 连接埠 連接埠 監聽 监听 7890",
  test: "latency ping speed url delay 延迟 延遲 测速 測速 测试 測試",
  hotkeys: "hotkey shortcut keyboard keys 快捷键 快速鍵 热键 熱鍵 键盘 鍵盤",
  dns: "dns resolver doh nameserver resolve domain leak 域名 網域 解析 泄漏 洩漏",
  hosts: "hosts host override 解析 自定义 自訂",
  fakeip: "fakeip fake-ip fake ip filter dns nas 真实 真實 ip ip",
  ipv6: "v6 ip6 ipv6",
  stack: "tun stack gvisor system mixed 协议栈 協定棧 堆叠",
  mtu: "tun mtu packet size 分片 包大小",
  strict: "tun strict route leak 严格路由 嚴格路由 泄漏 洩漏",
  listeners: "listener inbound port users extra 入站 端口 連接埠",
};

const low = (s: string) => s.toLowerCase().normalize("NFKC");

// Latin words match from their start ("tun", not "opportunity"); Chinese
// anywhere.
function has(text: string, word: string): boolean {
  if (!/^[a-z0-9]/.test(word)) return text.includes(word);
  for (let i = text.indexOf(word); i >= 0; i = text.indexOf(word, i + 1)) if (i === 0 || !/[a-z0-9]/.test(text[i - 1])) return true;
  return false;
}

export function finds(query: string, ...texts: (string | undefined)[]): boolean {
  const text = low(texts.filter(Boolean).join(" \n "));
  return low(query)
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => has(text, w));
}

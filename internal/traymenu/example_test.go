package traymenu

import (
	"fmt"

	"github.com/chenhg5/linker/internal/i18n"
)

// The menu while Linker runs in rule mode, Chinese, on a Mac.
func ExampleBuild() {
	i := in(status())
	i.Lang = i18n.Zh
	m := Build(i)
	fmt.Println("title:", m.Title)
	fmt.Print(Dump(m))
	// Output:
	// title: ↓2.0M ↑ 80K
	// ~ Linker 已连接 · 127.0.0.1:7890
	// ~ ↓ 2.0 MB/s  ↑ 80 KB/s
	// ----
	// > 出站模式 → 规则
	//     (x) 规则
	//     ( ) 全局
	//     ( ) 直连
	// [x] 设为系统代理
	// [ ] 增强模式
	// ----
	// ~ 策略组
	// > Proxy → Auto
	//     (x) Auto → jp-01
	//     ( ) hk-01  ·  120 ms
	//     ( ) jp-01  ·  超时
	//     ----
	//     测速
	// > Auto → jp-01
	//     ~ 自动选最快的
	//     ----
	//     ~ ( ) hk-01  ·  120 ms
	//     ~ (x) jp-01  ·  超时
	//     ----
	//     测速
	// > AI → us-01
	//     ( ) jp-01  ·  超时
	//     (x) us-01
	//     ----
	//     测速
	// ----
	// 复制终端代理命令
	// ----
	// 打开 Linker
	// 彻底关闭 Linker
	// 退出 Linker
}

// "Apps & sites" with two apps, a kind of site and a site that have lines
// of their own (English); one row opened.
func ExampleBuild_appsAndSites() {
	x := routesIn()
	x.Apps = x.Apps[:2]
	x.Sites.Categories = x.Sites.Categories[:1]
	x.Sites.Sites = x.Sites.Sites[:1]
	x.Sites.Lists = nil
	sub := routesMenu(nil, x)
	sub.Items[0].Items = nil // ChatGPT's choices: see Zed's below
	fmt.Print(Dump(Model{Items: []Item{sub}}))
	// Output:
	// > Apps & Sites
	//     > ChatGPT: 🇯🇵 JP
	//     > Zed: Fastest
	//         ( ) Current line
	//         (x) Fastest
	//         ----
	//         ~ Always leave from
	//         ( ) 🇭🇰 HK (1)
	//         ( ) 🇯🇵 JP (1)
	//         ----
	//         ~ Or always this line
	//         ( ) hk-01  ·  120 ms
	//         ( ) jp-01
	//         ----
	//         ( ) Direct
	//     > AI tools: 🇺🇸 US
	//         ( ) Default
	//         ( ) Current line
	//         ( ) Fastest
	//         ----
	//         ~ Always leave from
	//         ( ) 🇭🇰 HK (1)
	//         ( ) 🇯🇵 JP (1)
	//         ----
	//         ~ Or always this line
	//         ( ) hk-01  ·  120 ms
	//         ( ) jp-01
	//         ----
	//         ( ) Direct
	//         ( ) Block (don't open)
	//     > openai.com: Current line
	//         (x) Current line
	//         ( ) Fastest
	//         ----
	//         ~ Always leave from
	//         ( ) 🇭🇰 HK (1)
	//         ( ) 🇯🇵 JP (1)
	//         ----
	//         ~ Or always this line
	//         ( ) hk-01  ·  120 ms
	//         ( ) jp-01
	//         ----
	//         ( ) Direct
	//         ( ) Block (don't open)
}

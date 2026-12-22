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
	// title: ↓2.0M ↑80K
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

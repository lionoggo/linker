// Package traymenu decides what the menu-bar (tray) menu shows: the mode,
// the system proxy and enhanced mode switches, the main policy groups with
// their members' latency, the speed, and a command to copy. It knows
// nothing of the GUI toolkit: cmd/linker-app renders the Model and sends
// each Action to the daemon's Service, so the logic is tested here.
package traymenu

import (
	"encoding/json"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/i18n"
)

// Kinds of menu items.
const (
	Label     = "label" // text only (disabled)
	Button    = "button"
	Check     = "check"
	Radio     = "radio"
	Separator = "separator"
	Submenu   = "submenu"
)

// Actions an item asks for; cmd/linker-app maps each to a Service call.
const (
	ActToggleCore  = "toggle-core"  // Start (with the system proxy) or Stop
	ActSystemProxy = "system-proxy" // SetSystemProxy(On)
	ActTUN         = "tun"          // SetTUN(On)
	ActMode        = "mode"         // SetMode(Mode)
	ActSelect      = "select"       // Select(Group, Member)
	ActLinesFrom   = "lines-from"   // SetLinesFrom(Source)
	ActTest        = "test"         // Test(Group)
	ActCopy        = "copy"         // put Text on the clipboard
	ActOpen        = "open"         // show the window, at Page if set
	ActQuit        = "quit"
)

// Action is what clicking an item does.
type Action struct {
	Kind   string `json:"kind,omitempty"`
	On     bool   `json:"on,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Group  string `json:"group,omitempty"`
	Member string `json:"member,omitempty"`
	Text   string `json:"text,omitempty"`
	Page   string `json:"page,omitempty"`
	Source string `json:"source,omitempty"` // ActLinesFrom: "", "profile" or "subscription:<name>"
}

// Item is one menu entry.
type Item struct {
	ID       string `json:"id,omitempty"` // stable name for items updated in place ("speed")
	Kind     string `json:"kind"`
	Label    string `json:"label,omitempty"`
	Checked  bool   `json:"checked,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
	Tooltip  string `json:"tooltip,omitempty"` // on hover, where the system shows one
	Action   Action `json:"action,omitzero"`
	Items    []Item `json:"items,omitempty"` // a submenu's
}

// Model is the whole menu, plus what the icon shows.
type Model struct {
	Title   string // next to the macOS menu-bar icon ("" for none)
	Tooltip string // on hover (Windows has no title)
	Items   []Item
}

// Redraw reports whether the menu has to be handed to the system again.
// On macOS that creates every item anew, and Wails (v3.1.0) never frees
// the title string of an item it creates, so it must happen only when the
// content changed; the speed line is relabelled in place there.
func Redraw(goos string, changed bool) bool {
	return changed || goos != "darwin"
}

// SpeedID is the item that changes every second; it is updated in place.
const SpeedID = "speed"

// Key identifies the menu apart from the speed: the menu is rebuilt only
// when it changes, so it does not flicker every second.
func (m Model) Key() string {
	items := slices.Clone(m.Items)
	for i := range items {
		if items[i].ID == SpeedID {
			items[i].Label = ""
		}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

// Find returns the item with id, if any.
func (m Model) Find(id string) (Item, bool) {
	for _, it := range m.Items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

// Input is everything the menu shows.
type Input struct {
	Status    api.Status
	Traffic   api.Traffic
	Delays    map[string]api.NodeDelay
	ShowSpeed bool   // speed next to the menu-bar icon
	GOOS      string // runtime.GOOS
	Lang      i18n.Lang
	Name      string // the app's name (Linker, Linker Preview)
}

// Limits keep the menu within a screen; the window shows the rest.
const (
	maxGroups  = 20 // policy groups listed
	maxMembers = 30 // per group
)

// Arrow joins a row's name and what it is set to ("Telegram → Proxy"): a
// native menu item's title is plain text, so the value cannot sit
// right-aligned in grey as in Surge.
const Arrow = " → "

// Build makes the menu for in: the state and speed, the outbound mode, the
// two switches, every policy group with what it uses, then the less
// frequent commands, and turning Linker off next to Quit.
func Build(in Input) Model {
	t := texts(in.Lang, in.Name)
	st := in.Status
	var m Model
	add := func(it ...Item) { m.Items = append(m.Items, it...) }
	sep := Item{Kind: Separator}

	if st.Running {
		add(Item{Kind: Label, Label: t.on + st.Listen, Disabled: true})
		add(Item{ID: SpeedID, Kind: Label, Label: Speed(in.Traffic), Disabled: true})
	} else {
		add(Item{Kind: Label, Label: t.off, Disabled: true})
		add(Item{Kind: Button, Label: t.turnOn, Action: Action{Kind: ActToggleCore, On: true}})
	}

	add(sep, modeItem(st, t))
	sysOn := st.SystemProxy != nil && st.SystemProxy.Enabled
	add(Item{Kind: Check, Label: t.sysProxy, Checked: sysOn, Action: Action{Kind: ActSystemProxy, On: !sysOn}})
	add(tunItem(st, t))

	if groups := menuGroups(st); len(groups) > 0 {
		add(sep, Item{Kind: Label, Label: t.groups, Disabled: true})
		shown := groups[:min(len(groups), maxGroups)]
		byName := make(map[string]core.GroupState, len(st.Groups))
		for _, g := range st.Groups {
			byName[g.Name] = g
		}
		for i, g := range shown {
			add(groupItem(g, i == 0 && g.Type == "select", st.Running, byName, in.Delays, t))
		}
		if len(groups) > len(shown) {
			add(Item{Kind: Button, Label: fmt.Sprintf(t.moreGroups, len(groups)-len(shown)), Action: Action{Kind: ActOpen, Page: "policies"}})
		}
	}

	add(sep)
	if it, ok := linesFromItem(st, t); ok {
		add(it)
	}
	add(Item{Kind: Button, Label: t.copyProxy, Disabled: st.Listen == "", Action: Action{Kind: ActCopy, Text: ProxyCommand(st.Listen, in.GOOS)}})
	add(sep)
	add(Item{Kind: Button, Label: t.open, Action: Action{Kind: ActOpen}})
	if st.Running {
		// Only macOS shows a menu item's tooltip: elsewhere the
		// consequence stays in the title.
		off := Item{Kind: Button, Label: t.turnOff, Tooltip: t.turnOffTip, Action: Action{Kind: ActToggleCore}}
		if in.GOOS != "darwin" {
			off.Label, off.Tooltip = t.turnOff+t.turnOffNote, ""
		}
		add(off)
	}
	add(Item{Kind: Button, Label: t.quit, Action: Action{Kind: ActQuit}})

	if st.Running {
		if in.ShowSpeed {
			m.Title = "↓" + Compact(in.Traffic.DownBPS) + " ↑" + Compact(in.Traffic.UpBPS)
		}
		m.Tooltip = in.Name + " · " + Speed(in.Traffic)
	} else {
		m.Tooltip = t.off
	}
	return m
}

// modeItem is the outbound mode as one row naming the mode in use, with
// Rule, Global and Direct in its submenu (Surge's Outbound Mode). A mode a
// network policy set says so.
func modeItem(st api.Status, t text) Item {
	sub := Item{Kind: Submenu}
	current := ""
	for _, md := range []struct{ id, label string }{{"rule", t.rule}, {"global", t.global}, {"direct", t.direct}} {
		label := md.label
		if md.id == st.Mode {
			if st.NetworkPolicy != "" {
				label += fmt.Sprintf(t.byPolicy, st.NetworkPolicy)
			}
			current = label
		}
		sub.Items = append(sub.Items, Item{Kind: Radio, Label: label, Checked: md.id == st.Mode, Action: Action{Kind: ActMode, Mode: md.id}})
	}
	sub.Label = t.mode
	if current != "" {
		sub.Label += Arrow + current
	}
	return sub
}

// linesFromItem is the current subscription: which source the main group
// takes lines from. Shown when there are subscriptions to choose from.
func linesFromItem(st api.Status, t text) (Item, bool) {
	subs := 0
	for _, src := range st.Sources {
		if src.Name != "" {
			subs++
		}
	}
	if subs == 0 || (subs == 1 && len(st.Sources) == 1) {
		return Item{}, false
	}
	label := func(src api.LineSource) string {
		if src.Name == "" {
			return t.manual
		}
		return src.Name
	}
	// Some sources turned off on the Lines page (not one chosen here):
	// "All" is not what is in use, and choosing it turns them all back on.
	var in, out int
	for _, src := range st.Sources {
		if src.Enabled {
			in++
		} else {
			out++
		}
	}
	some := st.LinesFrom == "" && in > 0 && out > 0
	current := t.allLines
	if some {
		current = t.someLines
	}
	sub := Item{Kind: Submenu}
	sub.Items = append(sub.Items, Item{Kind: Radio, Label: t.allLines, Checked: st.LinesFrom == "" && !some, Action: Action{Kind: ActLinesFrom}})
	for _, src := range st.Sources {
		on := st.LinesFrom == src.ID
		if on {
			current = label(src)
		}
		sub.Items = append(sub.Items, Item{Kind: Radio, Label: fmt.Sprintf("%s (%d)", label(src), src.Lines), Checked: on, Action: Action{Kind: ActLinesFrom, Source: src.ID}})
	}
	sub.Label = t.linesFrom + Arrow + current
	return sub, true
}

// tunItem is the enhanced-mode switch: unavailable (greyed, with the
// reason) where the system has no Linker Helper; otherwise a switch that
// says when turning it on will ask for the administrator password.
func tunItem(st api.Status, t text) Item {
	it := Item{Kind: Check, Label: t.tun, Checked: st.TUN, Action: Action{Kind: ActTUN, On: !st.TUN}}
	switch st.Helper {
	case "":
		it.Label += t.tunUnavailable
		it.Disabled = true
	case "missing":
		if !st.TUN {
			it.Label += t.tunInstall
		}
	case "outdated":
		if !st.TUN {
			it.Label += t.tunUpgrade
		}
	}
	return it
}

// menuGroups are the policy groups the menu lists: every group, the main
// group first (the first select group, as on the home page), the others in
// the profile's order, without the per-app groups (App: <name>), which
// the Requests and Rules pages manage.
func menuGroups(st api.Status) []core.GroupState {
	var out []core.GroupState
	main := -1
	for _, g := range st.Groups {
		if strings.HasPrefix(g.Name, "App: ") {
			continue
		}
		if main < 0 && g.Type == "select" {
			main = len(out)
		}
		out = append(out, g)
	}
	if main > 0 {
		g := out[main]
		copy(out[1:main+1], out[:main])
		out[0] = g
	}
	return out
}

// groupItem is a group's row, naming the member it uses. A select group's
// submenu picks a member; an automatic group (url-test, fallback,
// load-balance, smart) only shows its members, the one in use checked,
// since Linker picks for it.
func groupItem(g core.GroupState, main, running bool, groups map[string]core.GroupState, delays map[string]api.NodeDelay, t text) Item {
	pick := g.Type == "select"
	current := current(g)
	label := g.Name
	if current != "" {
		label += Arrow + current
	}
	sub := Item{Kind: Submenu, Label: label}
	if !pick {
		sub.Items = append(sub.Items, Item{Kind: Label, Label: autoNote(g.Type, t), Disabled: true}, Item{Kind: Separator})
	}
	members := g.Members
	if len(members) > maxMembers {
		members = members[:maxMembers]
	}
	for _, m := range members {
		ml := m + memberNote(m, groups, delays, t)
		if pick {
			sub.Items = append(sub.Items, Item{Kind: Radio, Label: ml, Checked: m == g.Selected, Action: Action{Kind: ActSelect, Group: g.Name, Member: m}})
		} else {
			sub.Items = append(sub.Items, Item{Kind: Radio, Label: ml, Checked: current != "" && m == current, Disabled: true})
		}
	}
	if len(g.Members) > len(members) {
		page := "policies"
		if main {
			page = "locations"
		}
		sub.Items = append(sub.Items, Item{Kind: Button, Label: fmt.Sprintf(t.allMembers, len(g.Members)), Action: Action{Kind: ActOpen, Page: page}})
	}
	sub.Items = append(sub.Items, Item{Kind: Separator},
		Item{Kind: Button, Label: t.test, Disabled: !running, Action: Action{Kind: ActTest, Group: g.Name}})
	return sub
}

// current is the member a group uses (its direct member, not the line at
// the end of nested groups), or "" for a load-balance group: it spreads
// connections, and the member of the latest one changes all the time,
// which would rebuild the menu every second.
func current(g core.GroupState) string {
	switch {
	case g.Type == "load-balance":
		return ""
	case g.Selected != "":
		return g.Selected
	}
	return g.Now
}

// autoNote says how an automatic group picks its member.
func autoNote(kind string, t text) string {
	switch kind {
	case "url-test":
		return t.autoFastest
	case "fallback":
		return t.autoFallback
	case "load-balance":
		return t.autoBalance
	case "smart":
		return t.autoSmart
	}
	return t.autoOther
}

// memberNote is what follows a member's name: where a group member
// currently goes (not for a load-balance group, see current), and the last
// latency measured.
func memberNote(m string, groups map[string]core.GroupState, delays map[string]api.NodeDelay, t text) string {
	note := ""
	if g, ok := groups[m]; ok && g.Type != "load-balance" {
		if now := g.Now; now != "" && now != m {
			note += Arrow + now
		} else if g.Selected != "" {
			note += Arrow + g.Selected
		}
	}
	if d, ok := delays[m]; ok {
		switch {
		case d.Error != "":
			note += "  ·  " + t.timeout
		case d.MS > 0:
			note += fmt.Sprintf("  ·  %d ms", d.MS)
		}
	}
	return note
}

// ProxyCommand is a shell command that sends a terminal's programs through
// Linker's proxy at listen: export for macOS and Linux shells, PowerShell
// on Windows. A listen address for every interface (allow LAN) is reached
// on loopback.
func ProxyCommand(listen, goos string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return ""
	}
	switch host {
	case "", "0.0.0.0", "::":
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, port)
	httpURL, socksURL := "http://"+addr, "socks5://"+addr
	if goos == "windows" {
		return fmt.Sprintf(`$env:HTTPS_PROXY="%s"; $env:HTTP_PROXY="%s"; $env:ALL_PROXY="%s"`, httpURL, httpURL, socksURL)
	}
	return fmt.Sprintf("export https_proxy=%s http_proxy=%s all_proxy=%s", httpURL, httpURL, socksURL)
}

// Speed is "↓ 1.2 MB/s  ↑ 80 KB/s".
func Speed(tr api.Traffic) string {
	return "↓ " + rate(tr.DownBPS) + "  ↑ " + rate(tr.UpBPS)
}

func rate(bps int64) string {
	switch {
	case bps >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", float64(bps)/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%d KB/s", bps>>10)
	}
	return fmt.Sprintf("%d B/s", bps)
}

// Compact formats bytes/s for the menu-bar title: 0, 980, 12K, 1.2M.
func Compact(bps int64) string {
	switch {
	case bps >= 10<<20:
		return fmt.Sprintf("%dM", bps>>20)
	case bps >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(bps)/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%dK", bps>>10)
	}
	return fmt.Sprintf("%d", bps)
}

// text holds the menu strings in one language.
type text struct {
	on, off, turnOn, turnOff, turnOffNote, turnOffTip, sysProxy, tun string
	tunUnavailable, tunInstall, tunUpgrade                           string
	mode, rule, global, direct, byPolicy                             string
	groups, moreGroups, allMembers, test, timeout                    string
	autoFastest, autoFallback, autoBalance, autoSmart, autoOther     string
	copyProxy, open, quit                                            string
	linesFrom, allLines, someLines, manual                           string
}

// Words is the menu's wording for the commands other menus offer too (the
// Windows jump list), so the same command reads the same everywhere.
type Words struct {
	Rule, Global, Direct string // the modes' names
	Open, Quit           string // "Open Linker", "Quit Linker"
}

// WordsFor returns Words in lang, for the app called name.
func WordsFor(lang i18n.Lang, name string) Words {
	t := texts(lang, name)
	return Words{Rule: t.rule, Global: t.global, Direct: t.direct, Open: t.open, Quit: t.quit}
}

func texts(lang i18n.Lang, name string) text {
	if lang == i18n.ZhTW {
		return text{
			on: name + " 已連線 · ", off: name + " 已關閉", turnOn: "開啟 " + name, turnOff: "完全關閉 " + name, turnOffNote: "（使用它連接埠的程式會斷網）", turnOffTip: "使用它連接埠的程式會斷網，直到重新開啟。",
			sysProxy: "設為系統代理", tun: "增強模式", tunUnavailable: "（這台電腦不支援）", tunInstall: "（第一次開啟需要輸入管理員密碼）", tunUpgrade: "（開啟時會先更新 Linker Helper）",
			mode: "出站模式", rule: "規則", global: "全域", direct: "直連", byPolicy: "（網路策略「%s」）",
			groups: "策略群組", moreGroups: "更多策略群組（%d 個）…", allMembers: "全部 %d 個…", test: "測速", timeout: "逾時",
			autoFastest: "自動選最快的", autoFallback: "依序使用第一個可用的", autoBalance: "連線分攤到各成員", autoSmart: "依網站自動挑最合適的", autoOther: "自動選擇",
			copyProxy: "複製終端機代理指令", open: "開啟 " + name, quit: "結束 " + name,
			linesFrom: "訂閱", allLines: "全部", someLines: "部分", manual: "手動新增",
		}
	}
	if lang == i18n.Zh {
		return text{
			on: name + " 已连接 · ", off: name + " 已关闭", turnOn: "开启 " + name, turnOff: "彻底关闭 " + name, turnOffNote: "（用它端口的程序会断网）", turnOffTip: "用它端口的程序会断网，直到重新开启。",
			sysProxy: "设为系统代理", tun: "增强模式", tunUnavailable: "（这台电脑不支持）", tunInstall: "（首次开启需要输入管理员密码）", tunUpgrade: "（开启时会先升级 Linker Helper）",
			mode: "出站模式", rule: "规则", global: "全局", direct: "直连", byPolicy: "（网络策略「%s」）",
			groups: "策略组", moreGroups: "更多策略组（%d 个）…", allMembers: "全部 %d 个…", test: "测速", timeout: "超时",
			autoFastest: "自动选最快的", autoFallback: "按顺序用第一个可用的", autoBalance: "连接分摊到各成员", autoSmart: "按网站自动挑最合适的", autoOther: "自动选择",
			copyProxy: "复制终端代理命令", open: "打开 " + name, quit: "退出 " + name,
			linesFrom: "订阅", allLines: "全部", someLines: "部分", manual: "手动添加",
		}
	}
	return text{
		on: name + " is on · ", off: name + " is off", turnOn: "Turn On " + name, turnOff: "Turn Off " + name, turnOffNote: " (apps using its port lose the network)", turnOffTip: "Apps using its port lose the network until it is on again.",
		sysProxy: "Set as System Proxy", tun: "Enhanced Mode", tunUnavailable: " (not available on this computer)", tunInstall: " (asks for the administrator password the first time)", tunUpgrade: " (upgrades the Linker Helper first)",
		mode: "Outbound Mode", rule: "Rule", global: "Global", direct: "Direct", byPolicy: " (network policy “%s”)",
		groups: "Policy Groups", moreGroups: "More Policy Groups (%d)…", allMembers: "All %d…", test: "Test Latency", timeout: "timeout",
		autoFastest: "Picks the fastest automatically", autoFallback: "Uses the first that works, in order", autoBalance: "Spreads connections over the members", autoSmart: "Picks the best for each site automatically", autoOther: "Picked automatically",
		copyProxy: "Copy Terminal Proxy Command", open: "Open " + name, quit: "Quit " + name,
		linesFrom: "Subscription", allLines: "All", someLines: "Some", manual: "Added by hand",
	}
}

// Dump renders a model as indented text, one item per line ("(x)" a
// checked radio, "[x]" a checked box, "~" disabled), for tests and for
// reviewing the menu without a Mac.
func Dump(m Model) string {
	var b strings.Builder
	var walk func(items []Item, depth int)
	walk = func(items []Item, depth int) {
		for _, it := range items {
			pad := strings.Repeat("    ", depth)
			mark := ""
			switch it.Kind {
			case Separator:
				b.WriteString(pad + "----\n")
				continue
			case Radio:
				mark = "( ) "
				if it.Checked {
					mark = "(x) "
				}
			case Check:
				mark = "[ ] "
				if it.Checked {
					mark = "[x] "
				}
			case Submenu:
				mark = "> "
			}
			if it.Disabled {
				mark = "~ " + mark
			}
			b.WriteString(pad + mark + it.Label + "\n")
			walk(it.Items, depth+1)
		}
	}
	walk(m.Items, 0)
	return b.String()
}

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
	Action   Action `json:"action,omitzero"`
	Items    []Item `json:"items,omitempty"` // a submenu's
}

// Model is the whole menu, plus what the icon shows.
type Model struct {
	Title   string // next to the macOS menu-bar icon ("" for none)
	Tooltip string // on hover (Windows has no title)
	Items   []Item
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

// Limits keep the menu short; the window shows the rest.
const (
	maxGroups  = 4  // the main group and three more
	maxMembers = 30 // per group
)

// Build makes the menu for in.
func Build(in Input) Model {
	t := texts(in.Lang, in.Name)
	st := in.Status
	var m Model
	add := func(it ...Item) { m.Items = append(m.Items, it...) }
	sep := Item{Kind: Separator}

	if st.Running {
		add(Item{Kind: Label, Label: t.on + st.Listen, Disabled: true})
		add(Item{ID: SpeedID, Kind: Label, Label: Speed(in.Traffic), Disabled: true})
		add(Item{Kind: Button, Label: t.turnOff, Action: Action{Kind: ActToggleCore}})
	} else {
		add(Item{Kind: Label, Label: t.off, Disabled: true})
		add(Item{Kind: Button, Label: t.turnOn, Action: Action{Kind: ActToggleCore, On: true}})
	}

	add(sep)
	for _, md := range []struct{ id, label string }{{"rule", t.rule}, {"global", t.global}, {"direct", t.direct}} {
		label := md.label
		if md.id == st.Mode && st.NetworkPolicy != "" {
			label += fmt.Sprintf(t.byPolicy, st.NetworkPolicy)
		}
		add(Item{Kind: Radio, Label: label, Checked: md.id == st.Mode, Action: Action{Kind: ActMode, Mode: md.id}})
	}

	if it, ok := linesFromItem(st, t); ok {
		add(sep, it)
	}

	add(sep)
	sysOn := st.SystemProxy != nil && st.SystemProxy.Enabled
	add(Item{Kind: Check, Label: t.sysProxy, Checked: sysOn, Action: Action{Kind: ActSystemProxy, On: !sysOn}})
	add(tunItem(st, t))

	if groups := menuGroups(st); len(groups) > 0 {
		add(sep)
		shown := groups[:min(len(groups), maxGroups)]
		for i, g := range shown {
			add(groupItem(g, i == 0, st, in.Delays, t))
		}
		if len(groups) > len(shown) {
			add(Item{Kind: Button, Label: fmt.Sprintf(t.moreGroups, len(groups)-len(shown)), Action: Action{Kind: ActOpen, Page: "policies"}})
		}
	}

	add(sep)
	add(Item{Kind: Button, Label: t.copyProxy, Disabled: st.Listen == "", Action: Action{Kind: ActCopy, Text: ProxyCommand(st.Listen, in.GOOS)}})
	add(sep)
	add(Item{Kind: Button, Label: t.open, Action: Action{Kind: ActOpen}})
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
	sub.Label = t.linesFrom + current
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

// menuGroups are the select groups worth a submenu: the main group first
// (the first select group, as on the home page), without the per-app
// groups (App: <name>), which the Apps page manages.
func menuGroups(st api.Status) []core.GroupState {
	var out []core.GroupState
	for _, g := range st.Groups {
		if g.Type == "select" && !strings.HasPrefix(g.Name, "App: ") {
			out = append(out, g)
		}
	}
	return out
}

func groupItem(g core.GroupState, main bool, st api.Status, delays map[string]api.NodeDelay, t text) Item {
	label := g.Name
	if g.Selected != "" {
		label += ": " + g.Selected
	}
	sub := Item{Kind: Submenu, Label: label}
	members := g.Members
	if len(members) > maxMembers {
		members = members[:maxMembers]
	}
	for _, m := range members {
		ml := m + memberNote(m, st, delays, t)
		sub.Items = append(sub.Items, Item{Kind: Radio, Label: ml, Checked: m == g.Selected, Action: Action{Kind: ActSelect, Group: g.Name, Member: m}})
	}
	if len(g.Members) > len(members) {
		page := "policies"
		if main {
			page = "locations"
		}
		sub.Items = append(sub.Items, Item{Kind: Button, Label: fmt.Sprintf(t.allMembers, len(g.Members)), Action: Action{Kind: ActOpen, Page: page}})
	}
	sub.Items = append(sub.Items, Item{Kind: Separator},
		Item{Kind: Button, Label: t.test, Disabled: !st.Running, Action: Action{Kind: ActTest, Group: g.Name}})
	return sub
}

// memberNote is what follows a member's name: where a group member
// currently goes, and the last latency measured.
func memberNote(m string, st api.Status, delays map[string]api.NodeDelay, t text) string {
	note := ""
	for _, g := range st.Groups {
		if g.Name == m {
			if now := g.Now; now != "" && now != m {
				note += " → " + now
			} else if g.Selected != "" {
				note += " → " + g.Selected
			}
			break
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
	on, off, turnOn, turnOff, sysProxy, tun, tunUnavailable, tunInstall, tunUpgrade string
	rule, global, direct, byPolicy, moreGroups, allMembers, test, timeout           string
	copyProxy, open, quit                                                           string
	linesFrom, allLines, someLines, manual                                          string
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
			on: name + " 已連線 · ", off: name + " 已關閉", turnOn: "開啟 " + name, turnOff: "完全關閉 " + name + "（使用它連接埠的程式會斷網）",
			sysProxy: "設為系統代理", tun: "增強模式", tunUnavailable: "（這台電腦不支援）", tunInstall: "（第一次開啟需要輸入管理員密碼）", tunUpgrade: "（開啟時會先更新 Linker Helper）",
			rule: "規則", global: "全域", direct: "直連", byPolicy: "（網路策略「%s」）",
			moreGroups: "更多策略群組（%d 個）…", allMembers: "全部 %d 個…", test: "測速", timeout: "逾時",
			copyProxy: "複製終端機代理指令", open: "開啟 " + name, quit: "結束 " + name,
			linesFrom: "訂閱：", allLines: "全部", someLines: "部分", manual: "手動新增",
		}
	}
	if lang == i18n.Zh {
		return text{
			on: name + " 已连接 · ", off: name + " 已关闭", turnOn: "开启 " + name, turnOff: "彻底关闭 " + name + "（用它端口的程序会断网）",
			sysProxy: "设为系统代理", tun: "增强模式", tunUnavailable: "（这台电脑不支持）", tunInstall: "（首次开启需要输入管理员密码）", tunUpgrade: "（开启时会先升级 Linker Helper）",
			rule: "规则", global: "全局", direct: "直连", byPolicy: "（网络策略「%s」）",
			moreGroups: "更多策略组（%d 个）…", allMembers: "全部 %d 个…", test: "测速", timeout: "超时",
			copyProxy: "复制终端代理命令", open: "打开 " + name, quit: "退出 " + name,
			linesFrom: "订阅：", allLines: "全部", someLines: "部分", manual: "手动添加",
		}
	}
	return text{
		on: name + " is on · ", off: name + " is off", turnOn: "Turn On " + name, turnOff: "Turn Off " + name + " (apps using its port lose the network)",
		sysProxy: "Set as System Proxy", tun: "Enhanced Mode", tunUnavailable: " (not available on this computer)", tunInstall: " (asks for the administrator password the first time)", tunUpgrade: " (upgrades the Linker Helper first)",
		rule: "Rule", global: "Global", direct: "Direct", byPolicy: " (network policy “%s”)",
		moreGroups: "More Policy Groups (%d)…", allMembers: "All %d…", test: "Test Latency", timeout: "timeout",
		copyProxy: "Copy Terminal Proxy Command", open: "Open " + name, quit: "Quit " + name,
		linesFrom: "Subscription: ", allLines: "All", someLines: "Some", manual: "Added by hand",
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

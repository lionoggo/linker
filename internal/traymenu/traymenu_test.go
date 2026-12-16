package traymenu

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/sysproxy"
)

func status() api.Status {
	return api.Status{
		Running: true, Mode: "rule", Listen: "127.0.0.1:7890", Helper: "ready",
		SystemProxy: &sysproxy.Status{Enabled: true},
		Groups: []core.GroupState{
			{Name: "App: ChatGPT", Type: "select", Members: []string{"Proxy", "DIRECT"}, Selected: "Proxy"},
			{Name: "Proxy", Type: "select", Members: []string{"Auto", "hk-01", "jp-01"}, Selected: "Auto"},
			{Name: "Auto", Type: "url-test", Members: []string{"hk-01", "jp-01"}, Now: "jp-01"},
			{Name: "AI", Type: "select", Members: []string{"jp-01", "us-01"}, Selected: "us-01"},
		},
	}
}

func in(st api.Status) Input {
	return Input{Status: st, Traffic: api.Traffic{DownBPS: 1 << 21, UpBPS: 80 << 10}, ShowSpeed: true, GOOS: "darwin", Name: "Linker",
		Delays: map[string]api.NodeDelay{"hk-01": {MS: 120}, "jp-01": {Error: "timeout"}}}
}

func find(items []Item, prefix string) (Item, bool) {
	for _, it := range items {
		if strings.HasPrefix(it.Label, prefix) {
			return it, true
		}
	}
	return Item{}, false
}

func TestBuildRunning(t *testing.T) {
	m := Build(in(status()))
	if m.Title != "↓2.0M ↑80K" || !strings.Contains(m.Tooltip, "↓ 2.0 MB/s") {
		t.Fatalf("title %q tooltip %q", m.Title, m.Tooltip)
	}
	if sp, ok := m.Find(SpeedID); !ok || sp.Label != "↓ 2.0 MB/s  ↑ 80 KB/s" {
		t.Fatalf("speed = %+v", sp)
	}
	if it, _ := find(m.Items, "Turn Off"); it.Action.Kind != ActToggleCore || it.Action.On {
		t.Fatalf("toggle = %+v", it)
	}
	if r, _ := find(m.Items, "Rule"); !r.Checked || r.Kind != Radio || r.Action.Mode != "rule" {
		t.Fatalf("rule = %+v", r)
	}
	if g, _ := find(m.Items, "Global"); g.Checked {
		t.Fatal("global checked")
	}
	if sp, _ := find(m.Items, "Set as System Proxy"); !sp.Checked || sp.Action.On {
		t.Fatalf("system proxy = %+v (clicking turns it off)", sp)
	}
	// Groups: per-app groups are left out; the main group comes first.
	proxy, ok := find(m.Items, "Proxy: Auto")
	if !ok || proxy.Kind != Submenu {
		t.Fatalf("no Proxy submenu: %+v", m.Items)
	}
	if _, ok := find(m.Items, "App: "); ok {
		t.Fatal("per-app group in the menu")
	}
	auto, _ := find(proxy.Items, "Auto")
	hk, _ := find(proxy.Items, "hk-01")
	jp, _ := find(proxy.Items, "jp-01")
	if !auto.Checked || auto.Label != "Auto → jp-01  ·  timeout" && auto.Label != "Auto → jp-01" {
		t.Fatalf("auto = %+v", auto)
	}
	if hk.Label != "hk-01  ·  120 ms" || jp.Label != "jp-01  ·  timeout" || hk.Action != (Action{Kind: ActSelect, Group: "Proxy", Member: "hk-01"}) {
		t.Fatalf("members %+v %+v", hk, jp)
	}
	if test, _ := find(proxy.Items, "Test Latency"); test.Disabled || test.Action.Group != "Proxy" {
		t.Fatalf("test = %+v", test)
	}
	if cp, _ := find(m.Items, "Copy Terminal"); cp.Action.Text != "export https_proxy=http://127.0.0.1:7890 http_proxy=http://127.0.0.1:7890 all_proxy=socks5://127.0.0.1:7890" {
		t.Fatalf("copy = %+v", cp)
	}
}

func TestBuildStoppedAndOptions(t *testing.T) {
	st := status()
	st.Running = false
	i := in(st)
	m := Build(i)
	if m.Title != "" || m.Tooltip != "Linker is off" {
		t.Fatalf("stopped title %q tooltip %q", m.Title, m.Tooltip)
	}
	if _, ok := m.Find(SpeedID); ok {
		t.Fatal("speed shown while off")
	}
	if on, _ := find(m.Items, "Turn On"); !on.Action.On {
		t.Fatalf("turn on = %+v", on)
	}
	proxy, _ := find(m.Items, "Proxy:")
	if test, _ := find(proxy.Items, "Test Latency"); !test.Disabled {
		t.Fatal("test enabled while off")
	}
	// Speed in the menu bar is optional.
	st.Running = true
	i = in(st)
	i.ShowSpeed = false
	if m := Build(i); m.Title != "" {
		t.Fatalf("title with speed off = %q", m.Title)
	}
	// A mode set by a network policy says so.
	st.Mode, st.NetworkPolicy = "direct", "Home"
	if d, _ := find(Build(in(st)).Items, "Direct"); !d.Checked || d.Label != "Direct (network policy “Home”)" {
		t.Fatalf("direct = %+v", d)
	}
}

func TestTUNItem(t *testing.T) {
	for _, c := range []struct {
		helper, label string
		tun, disabled bool
	}{
		{"ready", "Enhanced Mode", false, false},
		{"", "Enhanced Mode (not available on this computer)", false, true},
		{"missing", "Enhanced Mode (asks for the administrator password the first time)", false, false},
		{"outdated", "Enhanced Mode (upgrades the Linker Helper first)", false, false},
		{"outdated", "Enhanced Mode", true, false}, // on already: just the switch
	} {
		st := status()
		st.Helper, st.TUN = c.helper, c.tun
		it, _ := find(Build(in(st)).Items, "Enhanced Mode")
		if it.Label != c.label || it.Disabled != c.disabled || it.Checked != c.tun || it.Action != (Action{Kind: ActTUN, On: !c.tun}) {
			t.Errorf("helper %q tun %v: %+v", c.helper, c.tun, it)
		}
	}
}

func TestGroupLimits(t *testing.T) {
	st := status()
	var members []string
	for i := range 45 {
		members = append(members, fmt.Sprintf("n%02d", i))
	}
	st.Groups = []core.GroupState{{Name: "Proxy", Type: "select", Members: members, Selected: "n40"}}
	for i := range 5 {
		st.Groups = append(st.Groups, core.GroupState{Name: fmt.Sprint("G", i), Type: "select", Members: []string{"n00"}, Selected: "n00"})
	}
	m := Build(in(st))
	proxy, _ := find(m.Items, "Proxy: n40")
	radios := 0
	for _, it := range proxy.Items {
		if it.Kind == Radio {
			radios++
		}
	}
	all, _ := find(proxy.Items, "All 45")
	if radios != maxMembers || all.Action != (Action{Kind: ActOpen, Page: "locations"}) {
		t.Fatalf("radios %d all %+v", radios, all)
	}
	subs := 0
	for _, it := range m.Items {
		if it.Kind == Submenu {
			subs++
		}
	}
	more, _ := find(m.Items, "More Policy Groups (2)")
	if subs != maxGroups || more.Action.Page != "policies" {
		t.Fatalf("submenus %d more %+v", subs, more)
	}
}

func TestKeyIgnoresSpeed(t *testing.T) {
	a := in(status())
	b := in(status())
	b.Traffic = api.Traffic{DownBPS: 5, UpBPS: 7}
	if Build(a).Key() != Build(b).Key() {
		t.Fatal("speed changed the key")
	}
	c := in(status())
	c.Status.Groups[1].Selected = "hk-01"
	if Build(a).Key() == Build(c).Key() {
		t.Fatal("a new selection kept the key")
	}
}

func TestProxyCommand(t *testing.T) {
	for _, c := range []struct{ listen, goos, want string }{
		{"127.0.0.1:7890", "linux", "export https_proxy=http://127.0.0.1:7890 http_proxy=http://127.0.0.1:7890 all_proxy=socks5://127.0.0.1:7890"},
		{"0.0.0.0:7890", "darwin", "export https_proxy=http://127.0.0.1:7890 http_proxy=http://127.0.0.1:7890 all_proxy=socks5://127.0.0.1:7890"},
		{"[::]:7890", "darwin", "export https_proxy=http://127.0.0.1:7890 http_proxy=http://127.0.0.1:7890 all_proxy=socks5://127.0.0.1:7890"},
		{"[::1]:7890", "darwin", "export https_proxy=http://[::1]:7890 http_proxy=http://[::1]:7890 all_proxy=socks5://[::1]:7890"},
		{"127.0.0.1:7890", "windows", `$env:HTTPS_PROXY="http://127.0.0.1:7890"; $env:HTTP_PROXY="http://127.0.0.1:7890"; $env:ALL_PROXY="socks5://127.0.0.1:7890"`},
		{"", "linux", ""},
	} {
		if got := ProxyCommand(c.listen, c.goos); got != c.want {
			t.Errorf("ProxyCommand(%q, %s) = %q", c.listen, c.goos, got)
		}
	}
}

func TestTraditionalChinese(t *testing.T) {
	i := in(status())
	i.Lang = i18n.ZhTW
	m := Build(i)
	for _, want := range []string{"Linker 已連線 · 127.0.0.1:7890", "規則", "全域", "設為系統代理", "複製終端機代理指令", "結束 Linker"} {
		if _, ok := find(m.Items, want); !ok {
			t.Errorf("no %q", want)
		}
	}
	if bad := i18n.SimplifiedIn(Dump(m)); bad != "" {
		t.Errorf("Simplified %q in the Traditional menu", bad)
	}
	// Every text, including the ones this status does not show.
	if bad := i18n.SimplifiedIn(fmt.Sprintf("%+v", texts(i18n.ZhTW, "Linker"))); bad != "" {
		t.Errorf("Simplified %q in the Traditional texts", bad)
	}
}

func TestChinese(t *testing.T) {
	i := in(status())
	i.Lang = i18n.Zh
	m := Build(i)
	for _, want := range []string{"Linker 已连接 · 127.0.0.1:7890", "规则", "设为系统代理", "复制终端代理命令", "退出 Linker"} {
		if _, ok := find(m.Items, want); !ok {
			t.Errorf("no %q", want)
		}
	}
}

// The current subscription: a submenu naming the source in use, with
// every source to pick; hidden when there is nothing to choose.
func TestLinesFromSubmenu(t *testing.T) {
	st := status()
	if _, ok := find(Build(in(st)).Items, "Subscription"); ok {
		t.Fatal("submenu without subscriptions")
	}
	st.Sources = []api.LineSource{{ID: "subscription:tapnow", Name: "tapnow", Lines: 12}}
	if _, ok := find(Build(in(st)).Items, "Subscription"); ok {
		t.Fatal("submenu with a single source")
	}
	st.Sources = []api.LineSource{{ID: "profile", Lines: 2}, {ID: "subscription:tapnow", Name: "tapnow", Lines: 12}, {ID: "subscription:other", Name: "other", Lines: 3}}
	st.LinesFrom = "subscription:tapnow"
	sub, ok := find(Build(in(st)).Items, "Subscription")
	if !ok || sub.Label != "Subscription: tapnow" || sub.Kind != Submenu || len(sub.Items) != 4 {
		t.Fatalf("submenu: %+v", sub)
	}
	want := []struct {
		label, source string
		on            bool
	}{{"All", "", false}, {"Added by hand (2)", "profile", false}, {"tapnow (12)", "subscription:tapnow", true}, {"other (3)", "subscription:other", false}}
	for i, w := range want {
		it := sub.Items[i]
		if it.Label != w.label || it.Action.Kind != ActLinesFrom || it.Action.Source != w.source || it.Checked != w.on {
			t.Errorf("item %d: %+v, want %+v", i, it, w)
		}
	}
	st.LinesFrom = ""
	in := in(st)
	in.Lang = i18n.Zh
	if sub, _ := find(Build(in).Items, "订阅"); sub.Label != "订阅：全部" || !sub.Items[0].Checked {
		t.Fatalf("zh: %+v", sub)
	}
}

// Package notify decides which events become notifications, and words
// them for the system notification the app shows. It is pure: callers
// keep the switches and what was sent when.
package notify

import (
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/i18n"
)

// Window is how long the same thing is not notified again.
const Window = time.Hour

// rule is where an event code goes: its category and the app page that
// shows more.
type rule struct{ category, page string }

var rules = map[string]rule{
	api.EvSubExpired:       {api.NoteSubscription, "subscriptions"},
	api.EvSubExhausted:     {api.NoteSubscription, "subscriptions"},
	api.EvSubExpiring:      {api.NoteSubscription, "subscriptions"},
	api.EvSubLow:           {api.NoteSubscription, "subscriptions"},
	api.EvGroupFailover:    {api.NoteFailover, "locations"},
	api.EvGroupSmart:       {api.NoteSmart, "locations"},
	api.EvUpdateAvailable:  {api.NoteUpdate, "whats-new"}, // Settings, with the release notes open
	api.EvTUNFailed:        {api.NoteEnhanced, "home"},
	api.EvHelperLost:       {api.NoteEnhanced, "home"},
	api.EvNetPolicy:        {api.NoteNetwork, "settings"},
	api.EvTempExpired:      {api.NoteTemporary, "rules"},
	api.EvModuleUpdate:     {api.NoteModules, "rules"},
	api.EvBackupFailed:     {api.NoteBackup, "backups"},
	api.EvUploadFailed:     {api.NoteBackup, "backups"},
	api.EvTaildropReceived: {api.NoteTailnet, "devices"},
	api.EvTailnetLogin:     {api.NoteTailnet, "devices"},
	api.EvMemoryHigh:       {api.NotePerformance, "home"},
	api.EvMemoryGrowing:    {api.NotePerformance, "home"},
	api.EvHelperReconnect:  {api.NoteEnhanced, "home"},
	api.EvHelperRecovered:  {api.NoteEnhanced, "home"},
	api.EvHelperGaveUp:     {api.NoteEnhanced, "home"},
}

// Category is the category of an event code, if it has one.
func Category(code string) (string, bool) {
	r, ok := rules[code]
	return r.category, ok
}

// On says whether a category is on: the person's choice, else the default.
func On(settings map[string]bool, category string) bool {
	if v, ok := settings[category]; ok {
		return v
	}
	return api.NoteDefaults[category]
}

// Key identifies "the same thing" for throttling: the code and what it is
// about (a subscription, a group, a version, a network policy, a module, the
// site or app of a temporary rule).
func Key(code string, args map[string]string) string {
	k := code
	for _, a := range []string{"name", "group", "version", "subject"} {
		if v := args[a]; v != "" {
			k += "|" + v
		}
	}
	return k
}

// Decide turns an event into a notification, or says no: the event has no
// code worth notifying, its category is off, or the same thing was
// notified less than Window ago (last holds when each key was notified).
// The caller records key at now when it sends.
func Decide(ev api.Event, settings map[string]bool, last map[string]time.Time, now time.Time) (n api.Notification, key string, ok bool) {
	r, known := rules[ev.Code]
	if !known || !On(settings, r.category) {
		return api.Notification{}, "", false
	}
	key = Key(ev.Code, ev.Args)
	if t, seen := last[key]; seen && now.Sub(t) < Window {
		return api.Notification{}, key, false
	}
	return api.Notification{Time: ev.Time, Category: r.category, Code: ev.Code, Args: ev.Args, Text: ev.Text, Page: r.page}, key, true
}

// texts are the system notification's title and body per code, English,
// Simplified Chinese, then Traditional Chinese; {name} and the like are the
// event's values. The app's pages have the same texts in web/src/i18n.tsx
// (note.<code>); a test keeps them in step.
var texts = map[string][3][2]string{
	api.EvSubExpired:       {{"Subscription expired", "{name}: the plan expired on {date}."}, {"订阅已到期", "{name}：套餐已于 {date} 到期。"}, {"訂閱已到期", "{name}：方案已於 {date} 到期。"}},
	api.EvSubExhausted:     {{"Subscription out of data", "{name}: the plan has no data left."}, {"订阅流量用完", "{name}：套餐流量已经用完。"}, {"訂閱流量用完", "{name}：方案流量已經用完。"}},
	api.EvSubExpiring:      {{"Subscription expires soon", "{name}: the plan expires on {date}."}, {"订阅快到期", "{name}：套餐将于 {date} 到期。"}, {"訂閱快到期", "{name}：方案將於 {date} 到期。"}},
	api.EvSubLow:           {{"Subscription data running low", "{name}: 90% of the plan's data is used."}, {"订阅流量快用完", "{name}：套餐流量已用 90%。"}, {"訂閱流量快用完", "{name}：方案流量已用 90%。"}},
	api.EvGroupFailover:    {{"Switched lines", "{group}: {from} stopped answering; now using {to}."}, {"已自动切换线路", "{group}：{from} 连不上，已改用 {to}。"}, {"已自動切換線路", "{group}：{from} 連不上，已改用 {to}。"}},
	api.EvGroupSmart:       {{"Switched to a better line", "{group}: now using {to}, which works better than {from}."}, {"已换到更好的线路", "{group}：{to} 比 {from} 更好，已改用 {to}。"}, {"已換到更好的線路", "{group}：{to} 比 {from} 更好，已改用 {to}。"}},
	api.EvUpdateAvailable:  {{"Linker {version} is out", "Open Linker to update."}, {"Linker {version} 已发布", "打开 Linker 即可更新。"}, {"Linker {version} 已發布", "開啟 Linker 即可更新。"}},
	api.EvTUNFailed:        {{"Enhanced mode could not start", "Linker went back to normal mode."}, {"增强模式无法启动", "Linker 已回到普通模式。"}, {"增強模式無法啟動", "Linker 已回到普通模式。"}},
	api.EvHelperLost:       {{"Linker Helper stopped", "Enhanced mode is not working until the Helper answers again."}, {"Linker Helper 已停止", "在 Helper 恢复之前，增强模式不起作用。"}, {"Linker Helper 已停止", "在 Helper 恢復之前，增強模式不起作用。"}},
	api.EvNetPolicy:        {{"Network policy applied", "{name} is in effect on this network."}, {"网络策略已生效", "当前网络已启用「{name}」。"}, {"網路策略已生效", "目前網路已啟用「{name}」。"}},
	api.EvTempExpired:      {{"Temporary rule ended", "{subject} goes the usual way again."}, {"临时规则已到期", "{subject} 恢复按原来的规则走。"}, {"臨時規則已到期", "{subject} 恢復按原來的規則走。"}},
	api.EvModuleUpdate:     {{"Module update", "{name} has a newer version. Look at the changes before applying it."}, {"模块有更新", "「{name}」有新版本，看过改动后再应用。"}, {"模組有更新", "「{name}」有新版本，看過變更後再套用。"}},
	api.EvUploadFailed:     {{"Backups are not reaching WebDAV", "Uploads to WebDAV keep failing. Open Backups to see why."}, {"备份未能上传到 WebDAV", "上传到 WebDAV 接连失败，打开「备份」查看原因。"}, {"備份未能上傳到 WebDAV", "上傳到 WebDAV 接連失敗，開啟「備份」查看原因。"}},
	api.EvBackupFailed:     {{"Scheduled backups are failing", "Scheduled backups keep failing. Open Backups to see why."}, {"自动备份失败", "自动备份接连失败，打开「备份」查看原因。"}, {"自動備份失敗", "自動備份接連失敗，開啟「備份」查看原因。"}},
	api.EvTaildropReceived: {{"File received", "{sender} sent {name} over the tailnet."}, {"收到文件", "{sender} 通过 tailnet 发来了 {name}。"}, {"收到檔案", "{sender} 透過 tailnet 傳來了 {name}。"}},
	api.EvTailnetLogin:     {{"Tailnet login needed", "Log in to the tailnet to reach its devices."}, {"tailnet 需要登录", "登录 tailnet 后才能访问其中的设备。"}, {"tailnet 需要登入", "登入 tailnet 後才能存取其中的裝置。"}},
	api.EvMemoryHigh:       {{"Linker is using a lot of memory", "Linker's processes use {memory}. Restarting Linker gives it back."}, {"Linker 占用内存过高", "Linker 的进程共占用 {memory}，重启 Linker 可以释放。"}, {"Linker 佔用記憶體過高", "Linker 的程序共佔用 {memory}，重新啟動 Linker 可以釋放。"}},
	api.EvMemoryGrowing:    {{"Linker's memory keeps rising", "From {from} to {to} in {minutes} minutes. The Overview page's performance card shows more."}, {"Linker 内存持续上涨", "{minutes} 分钟内从 {from} 涨到 {to}，概览页的性能卡片里可以看详情。"}, {"Linker 記憶體持續上漲", "{minutes} 分鐘內從 {from} 漲到 {to}，總覽頁的效能卡片裡可以看詳情。"}},
	api.EvHelperReconnect:  {{"Linker did not reconnect", "The Linker Helper was updated, but Linker could not connect again. Turn it on again on Overview."}, {"Linker 没能重新连接", "Linker Helper 已更新，但 Linker 没能重新连接。请在概览重新开启。"}, {"Linker 沒能重新連線", "Linker Helper 已更新，但 Linker 沒能重新連線。請在總覽重新開啟。"}},
	api.EvHelperRecovered:  {{"Linker reconnected", "The Linker Helper restarted unexpectedly; Linker connected again by itself."}, {"Linker 已重新连接", "Linker Helper 意外重启，Linker 已自动重新连接。"}, {"Linker 已重新連線", "Linker Helper 意外重新啟動，Linker 已自動重新連線。"}},
	api.EvHelperGaveUp:     {{"Linker did not reconnect", "The Linker Helper restarted unexpectedly and Linker could not connect again. Turn Linker on again on Overview."}, {"Linker 没能重新连接", "Linker Helper 意外重启，Linker 没能重新连接。请在概览点「开启」。"}, {"Linker 沒能重新連線", "Linker Helper 意外重新啟動，Linker 沒能重新連線。請在總覽點「開啟」。"}},
}

// Text is the title and body of a notification in lang.
func Text(n api.Notification, lang i18n.Lang) (title, body string) {
	t, ok := texts[n.Code]
	if !ok {
		return "Linker", n.Text
	}
	i := 0
	switch lang {
	case i18n.Zh:
		i = 1
	case i18n.ZhTW:
		i = 2
	}
	fill := func(s string) string {
		for k, v := range n.Args {
			s = strings.ReplaceAll(s, "{"+k+"}", v)
		}
		return s
	}
	return fill(t[i][0]), fill(t[i][1])
}

// Texts are the templates, for tests that compare them with the app's.
func Texts() map[string][3][2]string { return texts }

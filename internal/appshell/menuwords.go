package appshell

import (
	"errors"
	"net/url"
	"strings"

	"github.com/chenhg5/linker/internal/i18n"
)

// HelpURL is the page the Help menu opens in the browser.
const HelpURL = "https://github.com/chenhg5/linker#readme"

// HelpTitle is the menu bar's Help menu.
func HelpTitle(l i18n.Lang) string {
	return i18n.Pick(l, "Help", "帮助", "輔助說明")
}

// HelpItem is its one item, opening HelpURL.
func HelpItem(l i18n.Lang, app string) string {
	return i18n.Pick(l, app+" Help", app+" 帮助", app+" 輔助說明")
}

// menuWords are the Chinese texts of the macOS menu bar's standard menus,
// by the English label Wails gives them, in the words macOS itself uses.
var menuWords = map[string][2]string{
	"File":                  {"文件", "檔案"},
	"Edit":                  {"编辑", "編輯"},
	"View":                  {"显示", "顯示方式"},
	"Window":                {"窗口", "視窗"},
	"Services":              {"服务", "服務"},
	"Hide Others":           {"隐藏其他", "隱藏其他"},
	"Show All":              {"全部显示", "顯示全部"},
	"Close":                 {"关闭", "關閉"},
	"Undo":                  {"撤销", "還原"},
	"Redo":                  {"重做", "重做"},
	"Cut":                   {"剪切", "剪下"},
	"Copy":                  {"拷贝", "拷貝"},
	"Paste":                 {"粘贴", "貼上"},
	"Paste and Match Style": {"粘贴并匹配样式", "貼上並符合樣式"},
	"Delete":                {"删除", "刪除"},
	"Select All":            {"全选", "全選"},
	"Speech":                {"语音", "語音"},
	"Start Speaking":        {"开始朗读", "開始朗讀"},
	"Stop Speaking":         {"停止朗读", "停止朗讀"},
	"Reload":                {"重新载入", "重新載入"},
	"Force Reload":          {"强制重新载入", "強制重新載入"},
	"Actual Size":           {"实际大小", "實際大小"},
	"Zoom In":               {"放大", "放大"},
	"Zoom Out":              {"缩小", "縮小"},
	"Toggle Full Screen":    {"切换全屏幕", "切換全螢幕"},
	"Minimize":              {"最小化", "縮到最小"},
	"Zoom":                  {"缩放", "縮放"},
	"Bring All to Front":    {"前置全部窗口", "將此程式所有視窗移至最前"},
}

// menuAppWords are those followed by the app's name ("Quit Linker").
var menuAppWords = map[string][2]string{
	"About": {"关于", "關於"},
	"Hide":  {"隐藏", "隱藏"},
	"Quit":  {"退出", "結束"},
}

// MenuLabel is a standard menu label in l. One it does not know (the app
// menu's own name, a new Wails item) stays as it is.
func MenuLabel(l i18n.Lang, label, app string) string {
	if w, ok := menuWords[label]; ok {
		return i18n.Pick(l, label, w[0], w[1])
	}
	if verb, ok := strings.CutSuffix(label, " "+app); ok {
		if w, ok := menuAppWords[verb]; ok {
			return i18n.Pick(l, label, w[0]+" "+app, w[1]+" "+app)
		}
	}
	return label
}

// WebURL checks an address the UI asks to open in the browser: only web
// pages, never a file or another app's link.
func WebURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", errors.New("not a web address")
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return "", errors.New("only http and https addresses open in the browser")
	}
	return u.String(), nil
}

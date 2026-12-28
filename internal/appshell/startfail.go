package appshell

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/i18n"
)

// busyListen matches a listen that failed because another program holds
// the address (Unix and Windows wording).
var busyListen = regexp.MustCompile(`listen tcp ([^ ]+?): bind: (?:address already in use|Only one usage of each socket address)`)

// BusyPort reports the local TCP port a failed start could not listen on
// because another program holds it (#237: Clash Verge on 9097), or 0.
func BusyPort(err error) int {
	if err == nil {
		return 0
	}
	m := busyListen.FindStringSubmatch(err.Error())
	if m == nil {
		return 0
	}
	_, p, e := net.SplitHostPort(m[1])
	if e != nil {
		return 0
	}
	n, e := strconv.Atoi(p)
	if e != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}

// StartFailMessage is the text of the dialog the app shows when it
// cannot start; holder names the program
// listening on a port ("" when the system does not say).
func StartFailMessage(err error, lang i18n.Lang, logPath string, holder func(port int) string) string {
	t := startFailTexts(lang)
	port := BusyPort(err)
	if port == 0 {
		return fmt.Sprintf(t.generic, err, logPath)
	}
	name := holder(port)
	if name == "" {
		return fmt.Sprintf(t.portUnknown, port)
	}
	msg := fmt.Sprintf(t.port, port, name, name)
	if l := strings.ToLower(name); strings.Contains(l, "clash") || strings.Contains(l, "verge") || strings.Contains(l, "mihomo") {
		msg += t.clash
	}
	return msg
}

type startFailText struct{ port, portUnknown, clash, generic string }

func startFailTexts(lang i18n.Lang) startFailText {
	switch lang {
	case i18n.Zh:
		return startFailText{
			port:        "Linker 无法启动：本机的 %d 端口已被 %s 占用。\n\nLinker 需要这个端口来控制自己。请退出 %s（或修改它占用的端口），然后重新打开 Linker。",
			portUnknown: "Linker 无法启动：本机的 %d 端口已被另一个程序占用。\n\nLinker 需要这个端口来控制自己。请退出占用它的程序，然后重新打开 Linker。",
			clash:       "\n\nClash Verge / mihomo 默认用这个端口做「外部控制」，可在它的设置里改成别的端口。",
			generic:     "Linker 无法启动：%v\n\n详细信息见 %s。",
		}
	case i18n.ZhTW:
		return startFailText{
			port:        "Linker 無法啟動：本機的 %d 連接埠已被 %s 佔用。\n\nLinker 需要這個連接埠來控制自己。請結束 %s（或修改它佔用的連接埠），然後重新開啟 Linker。",
			portUnknown: "Linker 無法啟動：本機的 %d 連接埠已被另一個程式佔用。\n\nLinker 需要這個連接埠來控制自己。請結束佔用它的程式，然後重新開啟 Linker。",
			clash:       "\n\nClash Verge / mihomo 預設用這個連接埠做「外部控制」，可在它的設定裡改成別的連接埠。",
			generic:     "Linker 無法啟動：%v\n\n詳細資訊見 %s。",
		}
	}
	return startFailText{
		port:        "Linker could not start: port %d on this computer is in use by %s.\n\nLinker needs this port for its own control connection. Quit %s (or change the port it uses), then open Linker again.",
		portUnknown: "Linker could not start: port %d on this computer is in use by another program.\n\nLinker needs this port for its own control connection. Quit the program using it, then open Linker again.",
		clash:       "\n\nClash Verge and mihomo use this port for their external controller by default; you can change it in their settings.",
		generic:     "Linker could not start: %v\n\nThe details are in %s.",
	}
}

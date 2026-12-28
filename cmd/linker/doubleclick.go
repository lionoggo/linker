package main

import "github.com/chenhg5/linker/internal/i18n"

// doubleClickText says that this is the command-line tool, and that the app
// is another file. It names no download: this is a customized build, and the
// official releases are not its app (version.NoSelfUpdate).
func doubleClickText(l i18n.Lang) string {
	return i18n.Pick(l,
		"This is Linker's command-line tool. It has no window of its own.\n\n"+
			"For the Linker app, open Linker.exe instead; it comes as a separate file.\n\n"+
			"To use this tool, run it in a terminal (PowerShell), for example: linker --help\n\n"+
			"Press Enter to close.",
		"这是 Linker 的命令行工具，没有界面。\n\n"+
			"想用 Linker 桌面版，请打开 Linker.exe，它是另外一个文件。\n\n"+
			"要用这个命令行工具，请在终端（PowerShell）里运行，例如：linker --help\n\n"+
			"按回车键关闭。",
		"這是 Linker 的命令列工具，沒有介面。\n\n"+
			"想用 Linker 桌面版，請開啟 Linker.exe，它是另外一個檔案。\n\n"+
			"要用這個命令列工具，請在終端機（PowerShell）裡執行，例如：linker --help\n\n"+
			"按 Enter 鍵關閉。")
}

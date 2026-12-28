package main

import (
	"log"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/wininstall"
)

// webView2URL is Microsoft's own link to the WebView2 installer.
const webView2URL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"

// needWebView2 tells a person whose Windows has no WebView2 why no window
// would open, and offers Microsoft's installer. It reports whether Linker
// should quit (the installer was opened). Cancel goes on: should the check
// be wrong, Linker still starts.
func needWebView2() bool {
	if wininstall.WebView2Installed() {
		return false
	}
	log.Printf("WebView2 is not installed")
	if !nativeConfirm(appName(), i18n.Pick(appLang(),
		"Linker needs Microsoft Edge WebView2 to show its window, and this computer does not have it.\n\nOK downloads the installer from Microsoft. Run it, then open Linker again.",
		"Linker 需要 Microsoft Edge WebView2 才能显示窗口，这台电脑还没有安装。\n\n点「确定」会从微软下载安装程序。装好后，再重新打开 Linker。",
		"Linker 需要 Microsoft Edge WebView2 才能顯示視窗，這台電腦還沒有安裝。\n\n按「確定」會從微軟下載安裝程式。裝好後，再重新開啟 Linker。"), "", "") {
		return false
	}
	if err := shellOpen(webView2URL); err != nil {
		log.Printf("open the WebView2 download: %v", err)
		nativeAlert(appName(), webView2URL)
	}
	return true
}

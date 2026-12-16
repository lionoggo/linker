package main

import (
	"log"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/jumplist"
)

// previewAppUserModelID is the preview app's taskbar identity. The release
// app sets none, so Windows derives one from its exe's path (Wails sets
// none either); the jump list is written for that one ("" below). The
// preview app takes this explicit one instead, so its jump list never
// replaces the release app's, even when both run from the same path.
const previewAppUserModelID = "dev.linker.app.preview"

func jumpAppID() string {
	if isPreview() {
		return previewAppUserModelID
	}
	return ""
}

var procSetAppUserModelID = windows.NewLazySystemDLL("shell32.dll").NewProc("SetCurrentProcessExplicitAppUserModelID")

// setAppUserModelID gives the preview app its own taskbar identity. It
// runs before any window exists, as Windows asks.
func setAppUserModelID() {
	id := jumpAppID()
	if id == "" {
		return
	}
	p, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return
	}
	if err := procSetAppUserModelID.Find(); err != nil {
		log.Printf("taskbar identity: %v", err)
		return
	}
	if hr, _, _ := procSetAppUserModelID.Call(uintptr(unsafe.Pointer(p))); hr != 0 {
		log.Printf("taskbar identity: HRESULT 0x%08X", uint32(hr))
	}
}

// setJumpList writes the taskbar jump list (modes, open, quit) in lang,
// pointing at this exe. It runs at every start, so the list follows the
// exe when it moves and the system language when it changes (the tray
// menu also picks its language at start). Failures are only logged.
func setJumpList(lang i18n.Lang) {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("jump list: %v", err)
		return
	}
	if err := jumplist.Set(jumpAppID(), exe, jumplist.Tasks(lang, appName())); err != nil {
		log.Printf("jump list: %v", err)
	}
}

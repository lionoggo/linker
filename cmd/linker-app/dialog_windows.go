package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var procMessageBox = windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW")

const (
	mbOKCancel     = 0x1
	mbIconWarning  = 0x30
	mbSetForegrund = 0x10000
	idOK           = 1
)

func messageBox(title, msg string, flags uintptr) uintptr {
	t, _ := windows.UTF16PtrFromString(title)
	m, _ := windows.UTF16PtrFromString(msg)
	r, _, _ := procMessageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags)
	return r
}

// nativeConfirm asks before the app's window exists: true for OK. The
// buttons are the system's OK and Cancel (ok and cancel are for macOS).
func nativeConfirm(title, msg, _, _ string) bool {
	return messageBox(title, msg, mbOKCancel|mbIconWarning|mbSetForegrund) == idOK
}

// nativeAlert tells something before the app's window exists.
func nativeAlert(title, msg string) { messageBox(title, msg, mbIconWarning|mbSetForegrund) }

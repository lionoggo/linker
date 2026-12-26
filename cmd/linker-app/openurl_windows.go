package main

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"

	"github.com/chenhg5/linker/internal/wincom"
)

// webOpener is how the app opens a web page in the person's browser. On
// Windows that is ShellExecuteW itself: Wails' Browser.OpenURL starts
// `rundll32 url.dll,FileProtocolHandler`, a pattern security software
// flags (V2EX #318).
func webOpener(*application.App) func(string) error { return shellOpen }

// shellOpen opens target with the program Windows has for it (the default
// browser for a web address), as double-clicking it would.
func shellOpen(target string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	// The shell may hand the request to COM objects (browser handlers).
	return wincom.With(func() error {
		return windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL)
	})
}

package main

import (
	"net/http"
	"os"
	"runtime"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/hotkey"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func newHotkeys(app *application.App, svc *daemon.Service, toggleWindow func(), refreshTray func()) *hotkey.Manager {
	var backend hotkey.Backend
	// Wails' Wayland backend reports registration errors asynchronously and
	// cannot confirm which keys the compositor actually bound. Hide this UI
	// there until those results are observable through the same interface.
	supported := runtime.GOOS == "darwin" || runtime.GOOS == "windows" ||
		runtime.GOOS == "linux" && os.Getenv("DISPLAY") != "" &&
			strings.ToLower(os.Getenv("XDG_SESSION_TYPE")) != "wayland" && os.Getenv("WAYLAND_DISPLAY") == ""
	if supported {
		backend = app.GlobalShortcut
	}
	m := hotkey.New(backend, runtime.GOOS, svc.GlobalHotkeys(), svc.SaveGlobalHotkeys, func(action string) (hotkey.Result, error) {
		if action != "window" {
			// State-changing actions update checkmarks at once. The window
			// action must not wait for a busy core just to read the tray model.
			defer refreshTray()
		}
		var err error
		var change api.Change
		switch action {
		case "mode_rule", "mode_global", "mode_direct":
			change, err = svc.SetMode(api.ModeRequest{Mode: strings.TrimPrefix(action, "mode_")})
		case "system_proxy":
			st := svc.Status()
			change, err = svc.SetSystemProxy(api.SystemProxyRequest{Enabled: st.SystemProxy == nil || !st.SystemProxy.Enabled})
		case "tun":
			change, err = svc.SetTUN(api.TUNRequest{Enabled: !svc.Status().TUN})
		case "window":
			toggleWindow()
		}
		if err != nil {
			application.InvokeAsync(func() {
				app.Dialog.Error().SetTitle(appName()).SetMessage("Shortcut action failed: " + err.Error()).Show()
			})
		}
		return hotkey.Result{Warnings: change.Warnings}, err
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go m.Start()
	})
	return m
}

// App-local routes are served only to the desktop webview, like app/restart.
// The headless daemon and LAN web UI cannot register keys on someone's desktop.
func hotkeyRoutes(m *hotkey.Manager, w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v1/app/hotkeys" {
		return false
	}
	switch r.Method {
	case http.MethodGet:
		writeAppJSON(w, http.StatusOK, m.View())
	case http.MethodPatch:
		var req struct {
			Action string  `json:"action"`
			Key    *string `json:"key"`
		}
		if err := decodeAppJSON(r, &req); err != nil || req.Key == nil {
			writeAppJSON(w, http.StatusBadRequest, api.Error{Code: api.CodeBadRequest, Message: "action and key are required; an empty key clears the binding"})
			return true
		}
		if err := m.Set(req.Action, *req.Key); err != nil {
			writeAppJSON(w, http.StatusConflict, api.Error{Code: api.CodeConflict, Message: err.Error(), Suggestion: "choose another shortcut or clear this binding"})
			return true
		}
		writeAppJSON(w, http.StatusOK, m.View())
	default:
		w.Header().Set("Allow", "GET, PATCH")
		writeAppJSON(w, http.StatusMethodNotAllowed, api.Error{Code: api.CodeBadRequest, Message: "use GET or PATCH"})
	}
	return true
}

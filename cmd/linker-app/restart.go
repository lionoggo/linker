package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/hotkey"
)

// restartedEnv marks a Linker the app started to replace itself, with the
// old process's id: it waits for that one to quit before it opens (see
// waitForPrevious).
const restartedEnv = "LINKER_RESTARTED"

// appRoutes are the app's own API, answered here rather than by the
// daemon's Service so they work even when the Service is stuck: the web
// UI asks GET /v1/app to know it runs in the app, and POST
// /v1/app/restart restarts Linker. Other paths go to next.
func appRoutes(svc *daemon.Service, links *linkHandler, shortcuts *hotkey.Manager, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if browserRoute(w, r, openDefaultBrowser) {
			return
		}
		if links.routes(w, r) || links.clash.routes(w, r) || hotkeyRoutes(shortcuts, w, r) {
			return
		}
		switch {
		case r.URL.Path == "/v1/app" && r.Method == http.MethodGet:
			writeAppJSON(w, http.StatusOK, map[string]any{"app": true, "restart": true, "open_url": true, "notifications": appNotifier != nil, "save": true, "lang": true, "open": true, "hotkeys": shortcuts.Supported()})
		case r.URL.Path == "/v1/app/notifications/authorize" && r.Method == http.MethodPost:
			// The person turned a kind of notification on: ask the system
			// for permission now (macOS asks once; elsewhere it is given).
			ok := appNotifier != nil && appNotifier.authorize()
			writeAppJSON(w, http.StatusOK, map[string]any{"authorized": ok})
		case r.URL.Path == "/v1/app/lang" && r.Method == http.MethodPut:
			// The language chosen in Settings, for the tray menu,
			// notifications and prompts ("system" follows the system).
			var req struct {
				Lang string `json:"lang"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
				writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid", "message": "body: " + err.Error(), "retryable": false})
				return
			}
			home, err := appHome()
			if err != nil {
				writeAppJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal", "message": err.Error(), "retryable": true})
				return
			}
			changed, err := setLangPref(home, req.Lang)
			if err != nil {
				writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid", "message": err.Error(), "suggestion": "use en, zh, zh-TW or system", "retryable": false})
				return
			}
			if changed && onLangChange != nil {
				go onLangChange()
			}
			writeAppJSON(w, http.StatusOK, map[string]any{"lang": string(appLang())})
		case r.URL.Path == "/v1/app/restart" && r.Method == http.MethodPost:
			if err := restartApp(svc); err != nil {
				writeAppJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal", "message": "restart: " + err.Error(), "retryable": true})
				return
			}
			writeAppJSON(w, http.StatusOK, map[string]any{"restarting": true})
		case r.URL.Path == "/v1/app/restart-as-admin" && r.Method == http.MethodPost:
			// Windows enhanced mode: ask for UAC and restart this app
			// elevated. The elevated copy turns enhanced mode on.
			if err := restartAsAdmin(); err != nil {
				body := map[string]any{"error": "unavailable", "message": err.Error(), "retryable": true}
				code := http.StatusInternalServerError
				switch {
				case errors.Is(err, elevation.ErrCancelled):
					code, body["reason_code"] = http.StatusConflict, api.ReasonAdminCancelled
				case errors.Is(err, elevation.ErrUnsupported):
					code, body["error"] = http.StatusNotImplemented, "unsupported"
				}
				writeAppJSON(w, code, body)
				return
			}
			writeAppJSON(w, http.StatusOK, map[string]any{"restarting": true})
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func decodeAppJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
}

func writeAppJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// restartApp opens a new Linker and quits this one, the way an update
// does: the core moves into the Linker Helper first when there is one, so
// the proxy keeps working (daemon.PrepareRestart). A Service that does not
// answer within a few seconds cancels preparation and keeps this app open.
// A late preparation restores the original core rather than orphaning it.
func restartApp(svc *daemon.Service) error {
	if err := svc.PrepareRestartForApp(); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return errors.Join(err, svc.CancelRestart())
	}
	cmd := relaunchCommand(exe, strconv.Itoa(os.Getpid()))
	cmd.Env = append(os.Environ(), restartedEnv+"="+strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return errors.Join(err, svc.CancelRestart())
	}
	_ = cmd.Process.Release()
	go quitForUpdate()
	return nil
}

// waitForPrevious: a Linker started by restartApp waits up to 15 seconds
// for the one it replaces to quit (its process: the single-instance lock is
// released last; then its daemon), and otherwise says so instead of
// competing with it for the profile and the proxy port.
func waitForPrevious(home string) error {
	v := os.Getenv(restartedEnv)
	if v == "" {
		return nil
	}
	os.Unsetenv(restartedEnv)
	deadline := time.Now().Add(15 * time.Second)
	if pid, err := strconv.Atoi(v); err == nil && pid > 0 && pid != os.Getpid() {
		for processAlive(pid) {
			if time.Now().After(deadline) {
				return fmt.Errorf("the previous Linker (process %d) did not quit within 15s; quit it and open Linker again", pid)
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	return client.WaitGone(home, time.Until(deadline)+time.Second)
}

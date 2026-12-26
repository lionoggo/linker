package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The app's web view does not save downloads (a link with a download
// attribute does nothing there), so the UI saves files through the app:
// POST /v1/app/save {"filename", "data" or "data_base64"} asks where with
// the system's Save dialog (starting in Downloads), writes the file (0600:
// a backup may hold passwords) and answers {"path"}, or {"canceled": true}.
// POST /v1/app/reveal {"path"} shows a file saved that way in Finder or
// Explorer.
type fileSaver struct {
	app *application.App
	win *mainWindow

	mu    sync.Mutex
	saved map[string]bool
}

// maxSave is the largest file the UI saves (a backup is at most 8 MB).
const maxSave = 32 << 20

func saveRoutes(app *application.App, win *mainWindow, next http.Handler) http.Handler {
	fs := &fileSaver{app: app, win: win, saved: map[string]bool{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/app/save" && r.Method == http.MethodPost:
			fs.save(w, r)
		case r.URL.Path == "/v1/app/reveal" && r.Method == http.MethodPost:
			fs.reveal(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func appError(w http.ResponseWriter, code int, kind, msg string) {
	writeAppJSON(w, code, map[string]any{"error": kind, "message": msg, "retryable": false})
}

func (fs *fileSaver) save(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Filename   string `json:"filename"`
		Data       string `json:"data"`
		DataBase64 string `json:"data_base64"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxSave*2)).Decode(&req); err != nil {
		appError(w, http.StatusBadRequest, "bad_request", "save: "+err.Error())
		return
	}
	data := []byte(req.Data)
	if req.DataBase64 != "" {
		b, err := base64.StdEncoding.DecodeString(req.DataBase64)
		if err != nil {
			appError(w, http.StatusBadRequest, "bad_request", "save: data_base64: "+err.Error())
			return
		}
		data = b
	}
	if len(data) > maxSave {
		appError(w, http.StatusBadRequest, "bad_request", "save: the file is too large")
		return
	}
	name := cleanFileName(req.Filename)
	d := fs.app.Dialog.SaveFile().SetFilename(name).CanCreateDirectories(true)
	if dir := downloadsDir(); dir != "" {
		d.SetDirectory(dir)
	}
	if win := fs.win.current(); win != nil {
		d.AttachToWindow(win)
	}
	path, err := d.PromptForSingleSelection()
	if err != nil {
		appError(w, http.StatusInternalServerError, "internal", "save: "+err.Error())
		return
	}
	if path == "" {
		writeAppJSON(w, http.StatusOK, map[string]any{"canceled": true})
		return
	}
	if err := writePrivate(path, data); err != nil {
		appError(w, http.StatusInternalServerError, "internal", "save: "+err.Error())
		return
	}
	fs.mu.Lock()
	fs.saved[path] = true
	fs.mu.Unlock()
	writeAppJSON(w, http.StatusOK, map[string]any{"path": path})
}

func (fs *fileSaver) reveal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := decodeAppJSON(r, &req); err != nil {
		appError(w, http.StatusBadRequest, "bad_request", "reveal: "+err.Error())
		return
	}
	fs.mu.Lock()
	ok := fs.saved[req.Path]
	fs.mu.Unlock()
	if !ok {
		appError(w, http.StatusNotFound, "not_found", "reveal: not a file Linker saved")
		return
	}
	if err := revealFile(req.Path); err != nil {
		appError(w, http.StatusInternalServerError, "internal", "reveal: "+err.Error())
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"revealed": true})
}

// writePrivate writes data to path readable by its owner only, also when
// it replaces a file that others could read (WriteFile keeps an existing
// file's mode).
func writePrivate(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// cleanFileName keeps a suggested name to one plain file name.
func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	if name == "" || name == "." || name == ".." {
		return "linker-file"
	}
	return name
}

// downloadsDir is the user's Downloads folder, when there is one.
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(home, "Downloads")
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return dir
	}
	return home
}

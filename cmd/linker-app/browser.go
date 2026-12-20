package main

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func openDefaultBrowser(raw string) error {
	a := application.Get()
	if a == nil {
		return errors.New("desktop application is unavailable")
	}
	return a.Browser.OpenURL(raw)
}

// Browser opening is an explicit desktop action, not webview navigation.
// Never log the URL: authentication links may contain a one-time token.
func browserRoute(w http.ResponseWriter, r *http.Request, open func(string) error) bool {
	if r.URL.Path != "/v1/app/open-url" {
		return false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeAppJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "bad_request", "message": "POST required", "retryable": false})
		return true
	}
	var req api.OpenBrowserRequest
	err := decodeAppJSON(r, &req)
	req.URL = strings.TrimSpace(req.URL)
	u, parseErr := url.Parse(req.URL)
	if err != nil || parseErr != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "an HTTP or HTTPS URL is required", "retryable": false})
		return true
	}
	if err := open(req.URL); err != nil {
		writeAppJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal", "message": "could not open the default browser", "reason_code": "app.open_url_failed", "retryable": true})
		return true
	}
	writeAppJSON(w, http.StatusOK, api.OpenBrowserResult{Opened: true})
	return true
}

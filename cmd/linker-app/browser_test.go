package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestBrowserRouteDispatchesAndReportsFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		var opened string
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/app/open-url", strings.NewReader(`{"url":"https://example.test/login?token=fixture"}`))
		if !browserRoute(w, r, func(url string) error {
			opened = url
			if fail {
				return errors.New("fixture opener failed")
			}
			return nil
		}) {
			t.Fatal("browser route did not handle the request")
		}
		if opened != "https://example.test/login?token=fixture" {
			t.Fatal("the opener did not receive the full authentication URL")
		}
		if strings.Contains(w.Body.String(), "token=fixture") {
			t.Fatal("response exposed the authentication URL")
		}
		if fail {
			if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "app.open_url_failed") {
				t.Fatal("opening failure was not reported")
			}
		} else {
			var result api.OpenBrowserResult
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || !result.Opened {
				t.Fatal("opening success was not confirmed")
			}
		}
	}
}

func TestBrowserRouteRejectsInvalidURLsBeforeOpening(t *testing.T) {
	for _, raw := range []string{"javascript:alert(1)", "file:///tmp/test", "https://user:secret@example.test", "", "https://"} {
		body, _ := json.Marshal(api.OpenBrowserRequest{URL: raw})
		w := httptest.NewRecorder()
		browserRoute(w, httptest.NewRequest(http.MethodPost, "/v1/app/open-url", strings.NewReader(string(body))), func(string) error { t.Fatal("invalid URL reached opener"); return nil })
		if w.Code != http.StatusBadRequest {
			t.Fatal("invalid browser request was accepted")
		}
	}
}

// Explicit local-only desktop acceptance, never part of unattended CI.
func TestSystemBrowserLoadsLocalAcceptancePage(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("LINKER_BROWSER_E2E") != "1" {
		t.Skip("set LINKER_BROWSER_E2E=1 on a Mac to test the actual browser")
	}
	loaded := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := "<!doctype html><title>Linker browser acceptance</title><p>Local browser-opening check passed. This tab can be closed.</p>"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write([]byte(body))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		if r.URL.Path == "/linker-browser-acceptance" {
			select {
			case loaded <- struct{}{}:
			default:
			}
		}
	}))
	defer server.Close()
	url := server.URL + "/linker-browser-acceptance"
	body, _ := json.Marshal(api.OpenBrowserRequest{URL: url})
	w := httptest.NewRecorder()
	manager := new(application.BrowserManager)
	browserRoute(w, httptest.NewRequest(http.MethodPost, "/v1/app/open-url", strings.NewReader(string(body))), manager.OpenURL)
	if w.Code != http.StatusOK {
		t.Fatalf("native opener failed: %s", w.Body.String())
	}
	select {
	case <-loaded:
		t.Log("the system browser loaded the local acceptance page")
	case <-time.After(15 * time.Second):
		t.Fatal("the native opener returned, but the browser did not load the page")
	}
}

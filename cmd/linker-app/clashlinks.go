package main

import (
	"log"
	"net/http"
	"path/filepath"

	"github.com/chenhg5/linker/internal/clashlink"
)

// clashLinks is the Settings switch "Open clash:// links": providers'
// one-click import buttons open clash://install-config, which Linker then
// reads as linker://install-config (only that action). The rules (nothing
// claimed until it is on, the previous handler put back, the state read
// from the system) are internal/clashlink's; clashSystem is this system's
// registration (clashlinks_*.go). Not in Linker Preview.
type clashLinks struct{ m *clashlink.Manager }

func newClashLinks(home string) *clashLinks {
	if isPreview() {
		return &clashLinks{}
	}
	m := clashlink.Open(filepath.Join(home, "clash-links.json"), clashSystem{})
	m.Log = log.Printf
	return &clashLinks{m: m}
}

func (c *clashLinks) supported() bool { return c != nil && c.m != nil && c.m.Supported() }
func (c *clashLinks) on() bool        { return c.supported() && c.m.On() }

// routes: GET /v1/app/clash-links is {"supported", "on"} as the system
// has it now; PUT with {"on"} turns it on or off. The desktop app only
// (no CLI or MCP: it changes this computer's link handlers).
func (c *clashLinks) routes(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/v1/app/clash-links" {
		return false
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		var req struct {
			On bool `json:"on"`
		}
		if err := decodeAppJSON(r, &req); err != nil {
			writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": err.Error()})
			return true
		}
		if !c.supported() {
			writeAppJSON(w, http.StatusConflict, map[string]any{"error": "unavailable", "message": "this system or build cannot open clash:// links", "retryable": false})
			return true
		}
		if err := c.m.Set(req.On); err != nil {
			writeAppJSON(w, http.StatusConflict, map[string]any{"error": "unavailable", "message": err.Error(), "retryable": false, "on": c.on()})
			return true
		}
	default:
		return false
	}
	writeAppJSON(w, http.StatusOK, map[string]any{"supported": c.supported(), "on": c.on()})
	return true
}

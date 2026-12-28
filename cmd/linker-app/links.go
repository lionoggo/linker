package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/quickaction"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// linkScheme is the URL scheme this app registers: the preview app has its
// own, so links never reach the wrong Linker.
func linkScheme() string {
	if isPreview() {
		return "linker-preview"
	}
	return "linker"
}

// singleInstance makes a second launch (Windows and Linux open a link by
// starting the app with it) hand its arguments to the running app and
// exit inside application.New, before it reads the daemon file, binds a
// port or touches the system proxy. Its ID is per home, so the preview
// app is separate.
func singleInstance(home string, links *linkHandler, jumps *jumpRunner) *application.SingleInstanceOptions {
	if !singleInstanceAvailable() {
		return nil
	}
	sum := sha256.Sum256([]byte(home))
	return &application.SingleInstanceOptions{
		// D-Bus (the lock on Linux) refuses a name element that starts
		// with a digit, and Wails then stops the app: the hash is prefixed.
		UniqueID:               "dev.linker.app.h" + hex.EncodeToString(sum[:6]),
		OnSecondInstanceLaunch: func(d application.SecondInstanceData) { secondLaunch(links, jumps, d.Args) },
	}
}

// secondLaunch handles Linker opened again while it runs: by Wails'
// single-instance check, or by the instance lock (POST /v1/app/show).
func secondLaunch(links *linkHandler, jumps *jumpRunner, args []string) {
	// A jump list task (Windows taskbar) comes first and runs at once,
	// without asking; why that is safe: jumpRunner.
	if a, ok := secondLaunchJump(args); ok {
		jumps.handle(a)
		return
	}
	opened := false
	for _, arg := range args {
		if links.isLink(arg) {
			links.handle(arg)
			opened = true
		}
	}
	if !opened {
		links.show("") // opened again: bring the window up
	}
}

// linkHandler runs linker:// links: open shows a page; actions that change
// something wait in broker for the person to allow them in the window,
// unless they trusted that kind before. Anything that does not parse only
// brings the window up. Links that arrive before the daemon is up wait.
type linkHandler struct {
	scheme string
	broker quickaction.Broker
	// clash: whether clash:// links (providers' one-click import) are
	// taken too; only their install-config action is.
	clash *clashLinks

	mu      sync.Mutex
	svc     *daemon.Service
	showFn  func(page string)
	waiting []string
}

func (h *linkHandler) isLink(arg string) bool {
	l := strings.ToLower(arg)
	return strings.HasPrefix(l, h.scheme+":") || (strings.HasPrefix(l, "clash:") && h.clash.on())
}

// ready is called once the daemon and the window exist.
func (h *linkHandler) ready(svc *daemon.Service, show func(page string)) {
	h.mu.Lock()
	h.svc, h.showFn = svc, show
	waiting := h.waiting
	h.waiting = nil
	h.mu.Unlock()
	for _, l := range waiting {
		h.handle(l)
	}
}

func (h *linkHandler) show(page string) {
	h.mu.Lock()
	show := h.showFn
	h.mu.Unlock()
	if show != nil {
		application.InvokeAsync(func() { show(page) })
	}
}

func (h *linkHandler) handle(raw string) {
	h.mu.Lock()
	svc := h.svc
	if svc == nil {
		if len(h.waiting) < 4 {
			h.waiting = append(h.waiting, raw)
		}
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	var (
		a       quickaction.Action
		outcome quickaction.Outcome
		err     error
	)
	if _, clash := quickaction.FromClash(raw, h.scheme); clash {
		if !h.clash.on() {
			h.show("") // the takeover is off: only bring the window up
			return
		}
		a, outcome, err = quickaction.DecideClash(raw, h.scheme)
	} else {
		a, outcome, err = quickaction.Decide(raw, h.scheme, svc.QuickLinkTrusted)
	}
	switch outcome {
	case quickaction.ShowWindow:
		// The reason, never the link itself: it came from elsewhere.
		log.Printf("link not run (%v); opening the window", err)
		h.show("")
	case quickaction.ShowPage:
		h.show(a.Page)
	case quickaction.RunNow:
		if _, err := quickaction.Run(svc, a); err != nil {
			log.Printf("link: %s failed: %v", a.Kind, err)
			h.show("")
		}
	case quickaction.AskFirst:
		if a.Kind == quickaction.KindInstall {
			// The dialog says when this adds nothing new: the address is
			// subscribed already, and allowing updates that subscription.
			a.Existing = svc.SubscriptionWithURL(a.SubURL)
		}
		h.broker.Offer(a)
		h.show("")
	}
}

// routes serves the window's side of a pending link: GET /v1/app/action
// is the action waiting to be allowed (204 when none), and POST
// /v1/app/action/{id} answers it with {"allow", "remember"}.
func (h *linkHandler) routes(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case r.URL.Path == "/v1/app/action" && r.Method == http.MethodGet:
		p, ok := h.broker.Current()
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return true
		}
		writeAppJSON(w, http.StatusOK, p)
		return true
	case strings.HasPrefix(r.URL.Path, "/v1/app/action/") && r.Method == http.MethodPost:
		var req struct {
			Allow    bool `json:"allow"`
			Remember bool `json:"remember"`
		}
		if err := decodeAppJSON(r, &req); err != nil {
			writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": err.Error()})
			return true
		}
		h.mu.Lock()
		svc := h.svc
		h.mu.Unlock()
		id := strings.TrimPrefix(r.URL.Path, "/v1/app/action/")
		ch, done, err := quickaction.Answer(&h.broker, id, req.Allow, req.Remember, svc, svc.TrustQuickLink)
		switch {
		case errors.Is(err, quickaction.ErrNotPending):
			writeAppJSON(w, http.StatusConflict, map[string]any{"error": "conflict", "message": err.Error(), "retryable": false})
			return true
		case err != nil:
			writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid", "message": err.Error()})
			return true
		case !done:
			writeAppJSON(w, http.StatusOK, map[string]any{"done": false})
			return true
		}
		writeAppJSON(w, http.StatusOK, map[string]any{"done": true, "change": ch})
		return true
	}
	return false
}

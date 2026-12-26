package main

import (
	"log"
	"net/http"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/i18n"
)

// appMenuRoles are the menus of Wails' default macOS menu bar, without its
// Help: that one's "Learn More" loads wails.io into Linker's window, with
// no way back. Edit also gives text fields their shortcuts (Cmd+C, V, Z, A).
var appMenuRoles = []application.Role{
	application.AppMenu, application.FileMenu, application.EditMenu, application.ViewMenu, application.WindowMenu,
}

// newAppMenu builds the macOS menu bar in lang, with Linker's own Help.
func newAppMenu(app *application.App, lang i18n.Lang) *application.Menu {
	menu := application.NewMenu()
	for _, r := range appMenuRoles {
		menu.AddRole(r)
	}
	translateMenu(menu, lang)
	menu.AddSubmenu(appshell.HelpTitle(lang)).Add(appshell.HelpItem(lang, appName())).OnClick(func(*application.Context) {
		if err := app.Browser.OpenURL(appshell.HelpURL); err != nil {
			log.Printf("help: %v", err)
		}
	})
	return menu
}

func translateMenu(m *application.Menu, lang i18n.Lang) {
	for i := 0; ; i++ {
		item := m.ItemAt(i)
		if item == nil {
			return
		}
		item.SetLabel(appshell.MenuLabel(lang, item.Label(), appName()))
		if sub := item.GetSubmenu(); sub != nil {
			translateMenu(sub, lang)
		}
	}
}

// setAppMenu puts up the menu bar before the app runs. Only macOS has one:
// elsewhere Linker's window shows no menu, and on Linux setting it would
// add one.
func setAppMenu(app *application.App) {
	if runtime.GOOS == "darwin" {
		app.Menu.SetApplicationMenu(newAppMenu(app, appLang()))
	}
}

// refreshAppMenu puts it up again in the language now in use. The language
// is read on the UI thread, so of two quick changes the last one stays.
func refreshAppMenu(app *application.App) {
	if runtime.GOOS == "darwin" {
		application.InvokeAsync(func() { setAppMenu(app) })
	}
}

// openRoutes serves POST /v1/app/open: the UI's links to web pages open in
// the person's browser. The window itself never leaves Linker's pages: it
// has no way back.
func openRoutes(open func(url string) error, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/app/open" || r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		var req struct {
			URL string `json:"url"`
		}
		if err := decodeAppJSON(r, &req); err != nil {
			appError(w, http.StatusBadRequest, "bad_request", "open: "+err.Error())
			return
		}
		u, err := appshell.WebURL(req.URL)
		if err != nil {
			appError(w, http.StatusBadRequest, "invalid", "open: "+err.Error())
			return
		}
		if err := open(u); err != nil {
			appError(w, http.StatusInternalServerError, "internal", "open: "+err.Error())
			return
		}
		writeAppJSON(w, http.StatusOK, map[string]any{"opened": true})
	})
}

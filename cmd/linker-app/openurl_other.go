//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// webOpener is how the app opens a web page in the person's browser.
func webOpener(app *application.App) func(string) error { return app.Browser.OpenURL }

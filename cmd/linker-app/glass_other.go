//go:build !(darwin && cgo && private_mac_apis)

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// The glass sidebar is macOS only (glass_darwin.go): elsewhere the page's
// question goes unanswered and Settings offers no switch.
var glassMessage func(application.Window, string, *application.OriginInfo)

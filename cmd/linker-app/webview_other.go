//go:build (!linux && !darwin) || !cgo

package main

import "unsafe"

// freeWebView: Windows ends a web view's processes with the view (and a
// build without cgo has no WebKit to reach).
func freeWebView(unsafe.Pointer) bool { return false }

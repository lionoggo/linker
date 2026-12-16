//go:build !linux || !cgo

package main

import "unsafe"

// freeWebView: macOS and Windows end a web view's processes with the view
// (and a build without cgo has no WebKit to reach).
func freeWebView(unsafe.Pointer) bool { return false }

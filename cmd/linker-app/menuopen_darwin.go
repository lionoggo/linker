//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

// A menu on screen runs the main run loop in the event tracking mode until
// it closes (so does dragging or resizing a window). Wails' callbacks are
// scheduled in the common modes, so they run meanwhile.
static bool linker_menu_open(void) {
	return [[[NSRunLoop mainRunLoop] currentMode] isEqualToString:NSEventTrackingRunLoopMode];
}
*/
import "C"

// menuOpen reports whether a menu may be on screen. Main thread only.
func menuOpen() bool { return bool(C.linker_menu_open()) }

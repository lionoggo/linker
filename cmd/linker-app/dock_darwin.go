//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

// Regular: the Dock icon and the app menu; accessory: the menu bar icon
// only. Main thread only.
static void linker_dock_policy(int regular) {
	[NSApp setActivationPolicy:(regular ? NSApplicationActivationPolicyRegular : NSApplicationActivationPolicyAccessory)];
}

// Brings the app to the front, so its window gets the keyboard. Main
// thread only, in a turn after the policy change.
static void linker_activate(void) {
	[NSApp activateIgnoringOtherApps:YES];
}
*/
import "C"

// setDockIcon shows or hides the app's Dock icon (the regular or the
// accessory activation policy). Call it on the main thread
// (application.InvokeAsync).
func setDockIcon(shown bool) {
	r := 0
	if shown {
		r = 1
	}
	C.linker_dock_policy(C.int(r))
}

// activateApp brings the app to the front. Main thread only.
func activateApp() { C.linker_activate() }

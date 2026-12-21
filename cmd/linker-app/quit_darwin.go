//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation -framework CoreServices
#import <Foundation/Foundation.h>
#import <CoreServices/CoreServices.h>

// A quit Apple event sent for a logout, restart or shutdown carries a
// reason; Cmd+Q, the menu and the Dock do not.
static int linker_session_ending(void) {
	NSAppleEventDescriptor *ev = [[NSAppleEventManager sharedAppleEventManager] currentAppleEvent];
	if (ev == nil) return 0;
	NSAppleEventDescriptor *reason = [ev attributeDescriptorForKeyword:kAEQuitReason];
	if (reason == nil) return 0;
	switch ([reason enumCodeValue]) {
	case kAELogOut: case kAEReallyLogOut:
	case kAEShowRestartDialog: case kAERestart:
	case kAEShowShutdownDialog: case kAEShutDown:
		return 1;
	}
	return 0;
}
*/
import "C"

// systemSessionEnding runs inside applicationShouldTerminate:, on the
// main thread, where the quit Apple event is still current.
func systemSessionEnding() bool { return C.linker_session_ending() != 0 }

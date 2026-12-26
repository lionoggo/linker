//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#include <stdlib.h>
#include <string.h>

// The front app's bundle path (or its program's, for an app without a
// bundle), or NULL; the caller frees it. NSWorkspace knows this without
// any permission: no Accessibility, no Automation, no screen recording.
static char *linker_front_app(void) {
	@autoreleasepool {
		NSRunningApplication *a = [[NSWorkspace sharedWorkspace] frontmostApplication];
		if (a == nil) return NULL;
		NSURL *u = a.bundleURL;
		if (u == nil) u = a.executableURL;
		if (u == nil || u.path == nil) return NULL;
		return strdup(u.path.fileSystemRepresentation);
	}
}
*/
import "C"

import "unsafe"

// frontApp is the path of the app in front, or "".
func frontApp() string {
	p := C.linker_front_app()
	if p == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(p))
	return C.GoString(p)
}

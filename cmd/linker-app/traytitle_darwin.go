//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>

static bool linker_steady_title_in(NSView *v) {
	if ([v isKindOfClass:[NSStatusBarButton class]]) {
		NSStatusBarButton *b = (NSStatusBarButton *)v;
		CGFloat size = b.font != nil ? b.font.pointSize : [NSFont systemFontSize];
		b.font = [NSFont monospacedSystemFontOfSize:size - 1 weight:NSFontWeightRegular];
		return true;
	}
	bool found = false;
	for (NSView *s in v.subviews) {
		if (linker_steady_title_in(s)) found = true;
	}
	return found;
}

// The app's own status item is the only status bar button in its windows.
static bool linker_steady_title(void) {
	@autoreleasepool {
		bool found = false;
		for (NSWindow *w in [NSApp windows]) {
			if (w.contentView != nil && linker_steady_title_in(w.contentView)) found = true;
		}
		return found;
	}
}
*/
import "C"

// steadyTitle has the menu bar draw the speed in a fixed-width font, one
// point smaller since it is wider: with traymenu's fixed number of
// characters, the title then keeps its width. The menu bar's own font does
// not: its digits, letters and even its figure space differ in width.
// Wails has no call for the font, so it is set on the status item's button.
// Call it on the UI thread; false when there is no status item yet.
func steadyTitle() bool { return bool(C.linker_steady_title()) }

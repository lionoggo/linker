//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#import <AppKit/AppKit.h>
#import <objc/runtime.h>

extern void linkerMenuWillShow(void);

// AppKit sends this to a menu's delegate just before it puts the menu on
// screen, on the main thread: the place to fill it.
static void linker_menu_needs_update(id self, SEL cmd, NSMenu *menu) {
	linkerMenuWillShow();
}

// Wails makes its status item controller the tray menu's delegate and has
// no hook of its own for this, so the method is added to it. False when the
// class is gone or already answers it (another Wails).
static bool linker_watch_menu(void) {
	Class c = NSClassFromString(@"StatusItemController");
	if (c == nil) return false;
	return class_addMethod(c, @selector(menuNeedsUpdate:), (IMP)linker_menu_needs_update, "v@:@");
}
*/
import "C"

// menuWillShow is what watchMenu was given.
var menuWillShow func()

// watchMenu calls show on the main thread each time the tray menu is about
// to come on screen; false when that cannot be watched. Call it once,
// before the tray runs.
func watchMenu(show func()) bool {
	menuWillShow = show
	return bool(C.linker_watch_menu())
}

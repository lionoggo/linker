//go:build darwin && cgo && private_mac_apis

package main

// The glass sidebar (Settings, macOS 26 or later; docs/appearance.md): the
// sidebar and the title bar strip above it show Liquid Glass, the rest of
// the window stays solid. The page keeps the choice and asks; nothing here
// changes the window until it asks for glass.
//
// Making a WKWebView clear has no public API: drawsBackground is a private
// key. It is compiled only with -tags private_mac_apis, the tag Wails uses
// for the same key, so a build without it (an App Store build would have to
// be one) offers no switch.

/*
#cgo CFLAGS: -x objective-c -mmacosx-version-min=12.0
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <objc/runtime.h>
#include <stdlib.h>

// The width of the web sidebar (web/src/App.tsx).
static const CGFloat linkerSidebarWidth = 220;

static WKWebView *linkerWeb(NSWindow *window) {
	for (NSView *v in window.contentView.subviews)
		if ([v isKindOfClass:[WKWebView class]])
			return (WKWebView *)v;
	return nil;
}

// LinkerGlass is what one window has changed for the glass sidebar, so that
// turning it off puts everything back.
@interface LinkerGlass : NSObject
@property (assign) WKWebView *web;
@property (retain) NSView *backdrop; // nil while the window is solid
@property (retain) NSColor *background;
@property (retain) id draws;
@property (assign) BOOL opaque;
@end

@implementation LinkerGlass
- (void)optionsChanged:(NSNotification *)n {
	// The page asks again, and gets the answer for the new settings.
	dispatch_async(dispatch_get_main_queue(), ^{
		if (self.web.window != nil)
			[self.web evaluateJavaScript:@"window.dispatchEvent(new Event('linker-glass-recheck'))" completionHandler:nil];
	});
}
- (void)dealloc {
	[[[NSWorkspace sharedWorkspace] notificationCenter] removeObserver:self];
	[_backdrop release];
	[_background release];
	[_draws release];
	[super dealloc];
}
@end

static char linkerGlassKey;

static void linker_glass_system(void *ptr, int *supported, int *transparency, int *contrast) {
	NSWindow *window = (NSWindow *)ptr;
	NSWorkspace *ws = [NSWorkspace sharedWorkspace];
	*supported = 0;
	if (@available(macOS 26.0, *))
		*supported = NSClassFromString(@"NSGlassEffectView") != nil && linkerWeb(window) != nil;
	*transparency = ws.accessibilityDisplayShouldReduceTransparency;
	*contrast = ws.accessibilityDisplayShouldIncreaseContrast;
}

static NSColor *linkerPageColour(void) {
	return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *a) {
		BOOL dark = [[a bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]]
			isEqualToString:NSAppearanceNameDarkAqua];
		CGFloat v = (dark ? 26 : 255) / 255.0;
		return [NSColor colorWithSRGBRed:v green:v blue:v alpha:1];
	}];
}

// The glass under the sidebar, and a solid fill under the content so that
// nothing of the desktop shows there while the page loads or resizes.
static NSView *linkerBackdrop(NSRect all) {
	if (@available(macOS 26.0, *)) {
		NSView *back = [[[NSView alloc] initWithFrame:all] autorelease];
		back.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
		NSBox *content = [[[NSBox alloc] initWithFrame:NSMakeRect(linkerSidebarWidth, 0,
			all.size.width - linkerSidebarWidth, all.size.height)] autorelease];
		content.boxType = NSBoxCustom;
		content.borderWidth = 0;
		content.cornerRadius = 0;
		content.titlePosition = NSNoTitle;
		content.fillColor = linkerPageColour();
		content.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
		// NSGlassEffectView by name: an SDK before macOS 26 (CI's) does not
		// declare it. Its style is NSGlassEffectViewStyleRegular unless set.
		NSView *glass = [[[NSClassFromString(@"NSGlassEffectView") alloc]
			initWithFrame:NSMakeRect(0, 0, linkerSidebarWidth, all.size.height)] autorelease];
		if (glass == nil)
			return nil;
		[glass setValue:@0 forKey:@"cornerRadius"];
		glass.autoresizingMask = NSViewHeightSizable;
		[back addSubview:content];
		[back addSubview:glass];
		return back;
	}
	return nil;
}

static void linkerSolid(NSWindow *window, LinkerGlass *g) {
	if (g.backdrop == nil)
		return;
	@try {
		[g.web setValue:g.draws forKey:@"drawsBackground"];
	} @catch (NSException *e) {
		NSLog(@"linker: glass: restoring the web view: %@", e.reason);
	}
	[g.backdrop removeFromSuperview];
	g.backdrop = nil;
	window.opaque = g.opaque;
	window.backgroundColor = g.background;
	window.appearance = nil;
}

// Makes the window clear behind the sidebar or puts it back. broken is for
// tests (preview builds): 1 uses a key that does not exist, 2 behaves as a
// WebKit that accepts the key and ignores it. Returns 0 when glass was
// asked for and could not be shown.
static int linker_glass_apply(void *ptr, int asked, int show, const char *theme, int broken) {
	NSWindow *window = (NSWindow *)ptr;
	LinkerGlass *g = objc_getAssociatedObject(window, &linkerGlassKey);
	if (g == nil) {
		if (!asked)
			return 1; // never asked for: the window stays as built
		g = [[[LinkerGlass alloc] init] autorelease];
		g.web = linkerWeb(window);
		if (g.web == nil)
			return 0;
		[[[NSWorkspace sharedWorkspace] notificationCenter] addObserver:g selector:@selector(optionsChanged:)
			name:NSWorkspaceAccessibilityDisplayOptionsDidChangeNotification object:nil];
		objc_setAssociatedObject(window, &linkerGlassKey, g, OBJC_ASSOCIATION_RETAIN_NONATOMIC);
	}
	if (!show) {
		linkerSolid(window, g);
		return 1;
	}
	if (g.backdrop == nil) {
		NSString *key = broken == 1 ? @"linkerNoSuchKey" : @"drawsBackground";
		@try {
			g.draws = [g.web valueForKey:key];
			if (broken != 2) {
				[g.web setValue:@NO forKey:key];
				if ([[g.web valueForKey:key] boolValue])
					return 0;
			}
		} @catch (NSException *e) {
			NSLog(@"linker: glass: the web view cannot be made clear: %@", e.reason);
			return 0;
		}
		NSView *back = linkerBackdrop(window.contentView.bounds);
		if (back == nil)
			return 0;
		g.opaque = window.opaque;
		g.background = window.backgroundColor;
		g.backdrop = back;
		window.opaque = NO;
		window.backgroundColor = [NSColor clearColor];
		[window.contentView addSubview:back positioned:NSWindowBelow relativeTo:g.web];
	}
	if (strcmp(theme, "light") == 0)
		window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
	else if (strcmp(theme, "dark") == 0)
		window.appearance = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
	else
		window.appearance = nil;
	return 1;
}

static void linker_glass_reply(void *ptr, const char *json) {
	WKWebView *web = linkerWeb((NSWindow *)ptr);
	NSString *js = [NSString stringWithFormat:@"window.dispatchEvent(new CustomEvent('linker-glass',{detail:%s}))", json];
	[web evaluateJavaScript:js completionHandler:nil];
}
*/
import "C"

import (
	"encoding/json"
	"log"
	"os"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/chenhg5/linker/internal/glass"
)

// glassTest fakes a system for tests, in Linker Preview only:
// LINKER_GLASS_TEST = reduce-transparency, increase-contrast, unsupported,
// no-key or ignored-key.
func glassTest() string {
	if !isPreview() {
		return ""
	}
	return os.Getenv("LINKER_GLASS_TEST")
}

func glassMessage(w application.Window, message string, _ *application.OriginInfo) {
	want, theme, ok := glass.Parse(message)
	if !ok {
		return
	}
	application.InvokeAsync(func() {
		native := w.NativeWindow()
		if native == nil {
			return
		}
		var supported, transparency, contrast C.int
		C.linker_glass_system(native, &supported, &transparency, &contrast)
		test := glassTest()
		state := glass.Plan(want, glass.System{
			Supported:          supported != 0 && test != "unsupported",
			ReduceTransparency: transparency != 0 || test == "reduce-transparency",
			IncreaseContrast:   contrast != 0 || test == "increase-contrast",
		})
		broken := map[string]C.int{"no-key": 1, "ignored-key": 2}[test]
		t := C.CString(theme)
		defer C.free(unsafe.Pointer(t))
		if C.linker_glass_apply(native, cbool(want), cbool(state.Clear), t, broken) == 0 {
			log.Print("glass sidebar: the window cannot show it; the sidebar stays solid")
			state = glass.Failed()
		}
		reply, err := json.Marshal(state)
		if err != nil {
			return
		}
		r := C.CString(string(reply))
		defer C.free(unsafe.Pointer(r))
		C.linker_glass_reply(native, r)
	})
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

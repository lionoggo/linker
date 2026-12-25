//go:build darwin && cgo

package main

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

static WKWebView *linker_find_web_view(NSView *v) {
	if ([v isKindOfClass:[WKWebView class]])
		return (WKWebView *)v;
	for (NSView *s in v.subviews) {
		WKWebView *w = linker_find_web_view(s);
		if (w != nil)
			return w;
	}
	return nil;
}

static int linker_close_page(void *window) {
	if (window == NULL)
		return 0;
	WKWebView *v = linker_find_web_view(((NSWindow *)window).contentView);
	if (v == nil)
		return 0;
	// -[WKWebView _close] is WebKit SPI: it closes the page at once, however
	// many references to the view remain.
	SEL close = NSSelectorFromString(@"_close");
	if ([v respondsToSelector:close]) {
		[v performSelector:close];
		return 1;
	}
	// Without it, at least replace the document so its scripts stop.
	[v stopLoading];
	[v loadHTMLString:@"" baseURL:nil];
	return 0;
}
*/
import "C"

import "unsafe"

// freeWebView closes the page of the window's web view (NSWindow native),
// which a window closed in lightweight mode no longer needs. Closing the
// window does not by itself end the page: AppKit can keep a closed window
// alive, and its page then goes on polling. Wails no longer knows the window
// and never answers those requests, so WebKit keeps every one of them and
// the app's memory grows for as long as it runs. Call it on the main thread
// (application.InvokeSync), before the window goes.
func freeWebView(native unsafe.Pointer) bool { return C.linker_close_page(native) == 1 }

//go:build linux && cgo

package main

/*
#cgo linux pkg-config: webkitgtk-6.0
#include <webkit/webkit.h>

static GtkWidget *linker_find_web_view(GtkWidget *w) {
	if (WEBKIT_IS_WEB_VIEW(w))
		return w;
	for (GtkWidget *c = gtk_widget_get_first_child(w); c != NULL; c = gtk_widget_get_next_sibling(c)) {
		GtkWidget *v = linker_find_web_view(c);
		if (v != NULL)
			return v;
	}
	return NULL;
}

static int linker_end_web_process(void *window) {
	if (window == NULL)
		return 0;
	GtkWidget *v = linker_find_web_view(GTK_WIDGET(window));
	if (v == NULL)
		return 0;
	webkit_web_view_terminate_web_process(WEBKIT_WEB_VIEW(v));
	return 1;
}
*/
import "C"

import "unsafe"

// freeWebView ends the web process of the window's web view (GtkWindow
// native), which a window closed in lightweight mode no longer needs:
// destroying the window alone leaves WebKit's web process, about 300 MB,
// running. Call it on the GTK main thread (application.InvokeSync), before
// the window goes.
func freeWebView(native unsafe.Pointer) bool { return C.linker_end_web_process(native) == 1 }

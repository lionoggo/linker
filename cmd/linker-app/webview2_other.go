//go:build !windows

package main

// needWebView2: only Windows draws the window with WebView2.
func needWebView2() bool { return false }

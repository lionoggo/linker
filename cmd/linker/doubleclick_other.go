//go:build !windows

package main

// explainDoubleClick: only Windows opens a console for a program started
// from its file manager.
func explainDoubleClick([]string) bool { return false }

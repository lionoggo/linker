//go:build darwin && cgo

package main

// A file that exports may only declare in its preamble, so this one is
// apart from menushow_darwin.go.

import "C"

//export linkerMenuWillShow
func linkerMenuWillShow() {
	if menuWillShow != nil {
		menuWillShow()
	}
}

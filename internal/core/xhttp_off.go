//go:build !with_xhttp

package core

// XHTTPBuilt: this build runs TypeXHTTP lines (the with_xhttp tag).
const XHTTPBuilt = false

var xhttpFeature []string

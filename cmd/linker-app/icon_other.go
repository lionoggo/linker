//go:build !windows

package main

import _ "embed"

//go:embed build/icon-256.png
var appIcon []byte

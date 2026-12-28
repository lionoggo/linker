package main

import _ "embed"

// Match the full-canvas Windows exe icon, including for Wails' PNG fallback.
// Wails first loads RT_GROUP_ICON #3 from the executable.
//
//go:embed build/windows-icon/256.png
var appIcon []byte

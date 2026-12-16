//go:build !windows

package main

import "github.com/chenhg5/linker/internal/i18n"

// Only Windows has a taskbar jump list (jump_windows.go).

func setAppUserModelID() {}

func setJumpList(i18n.Lang) {}

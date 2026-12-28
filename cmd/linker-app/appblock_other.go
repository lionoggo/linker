//go:build !windows

package main

import "github.com/chenhg5/linker/internal/appblock"

// The app block is Windows-only for now (docs/app-block.md).

func appBlockFirewall() appblock.Firewall { return nil }

func dispatchAppBlockApply([]string) (bool, int) { return false, 0 }

func dispatchAppBlockClear([]string) (bool, error) { return false, nil }

//go:build !darwin || !cgo

package main

func systemSessionEnding() bool { return false }

//go:build !darwin && !windows

package main

import (
	"log"
	"os/exec"
)

// nativeConfirm asks before the app's window exists, with zenity where
// the desktop has it; without it the answer is no (and the log says why).
func nativeConfirm(title, msg, ok, cancel string) bool {
	z, err := exec.LookPath("zenity")
	if err != nil {
		log.Printf("%s: %s (no zenity to ask)", title, msg)
		return false
	}
	return exec.Command(z, "--question", "--title", title, "--text", msg, "--ok-label", ok, "--cancel-label", cancel).Run() == nil
}

// nativeAlert tells something before the app's window exists.
func nativeAlert(title, msg string) {
	log.Printf("%s: %s", title, msg)
	if z, err := exec.LookPath("zenity"); err == nil {
		_ = exec.Command(z, "--warning", "--title", title, "--text", msg).Run()
	}
}

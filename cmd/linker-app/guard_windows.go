package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/autostart"
)

// guardArg runs this executable as the guardian (appshell.RunGuard):
// Windows has no /bin/sh. It is handled before anything else in main.
const guardArg = "--crash-guard"

const (
	detachedProcess = 0x00000008 // DETACHED_PROCESS
)

// guardCommand is this executable as the guardian, detached so it
// outlives Linker.
func guardCommand(exe string) *exec.Cmd {
	cmd := exec.Command(exe, guardArg, strconv.Itoa(int(appshell.GuardMinUp/time.Second)))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
	return cmd
}

// dispatchGuard runs the guardian when args ask for it.
func dispatchGuard(args []string) bool {
	if len(args) != 2 || args[0] != guardArg {
		return false
	}
	secs, _ := strconv.Atoi(args[1])
	exe, err := os.Executable()
	if err != nil {
		return true
	}
	_ = appshell.RunGuard(os.Stdin, time.Duration(secs)*time.Second, func() error {
		cmd := exec.Command(exe, autostart.HiddenArg)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | detachedProcess}
		return cmd.Start()
	})
	return true
}

// disarmOnSignal: Windows ends a program without a signal it can catch
// (closing the window and signing out go through the app's quit).
func disarmOnSignal() {}

//go:build !windows

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/chenhg5/linker/internal/appshell"
)

// guardCommand is the /bin/sh guardian, in a session of its own so it
// outlives Linker and a signal to Linker's process group.
func guardCommand(exe string) *exec.Cmd {
	cmd := appshell.GuardCommand(appshell.GuardMinUp, crashRelaunch(exe))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// disarmOnSignal: SIGTERM, SIGINT and SIGHUP are someone ending Linker on
// purpose (kill, Ctrl-C in a terminal). Disarm the guardian, then let the
// signal end the process as it did before. SIGKILL cannot be caught: a
// Linker killed that way, like one that crashed, is started again.
func disarmOnSignal() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	go func() {
		sig := <-c
		guardian.Disarm()
		signal.Reset(sig)
		_ = syscall.Kill(os.Getpid(), sig.(syscall.Signal))
	}()
}

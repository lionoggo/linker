package main

import (
	"log"
	"os"

	"github.com/chenhg5/linker/internal/appshell"
)

// guardian relaunches Linker after a crash (appshell.StartGuard). It has
// nothing to disarm until armGuard. Every deliberate end disarms it first, or
// it would bring Linker back: a quit when it is asked for (quitController),
// a restart or an update (quitForUpdate), the shutdown (OnShutdown), a
// signal (disarmOnSignal), and exitApp for all the rest.
var guardian appshell.Guardian

// armGuard starts the guardian, once this Linker holds the instance lock
// and its daemon is up. Without one Linker still runs; a crash is then
// only repaired at the next start.
func armGuard() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	if err := guardian.Arm(func() (*appshell.Guard, error) { return appshell.StartGuard(guardCommand(exe)) }); err != nil {
		log.Printf("crash relaunch: %v", err)
	}
	disarmOnSignal()
}

// rearmGuard follows a quit that was given up: Linker stays open.
func rearmGuard() {
	if err := guardian.Rearm(); err != nil {
		log.Printf("crash relaunch: %v", err)
	}
}

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// exitApp ends the process: after the app has quit, or when quitting
// takes too long. Returning from main or os.Exit would call ExitProcess,
// whose DLL teardown can make WebView2 call back into Go after the runtime
// has begun exiting ("exitsyscall: syscall frame is no longer valid",
// #213), so a quit or an update could crash or hang. Linker's own cleanup
// runs before (OnShutdown): end the process without that teardown.
func exitApp(code int) {
	guardian.Disarm()
	if logOut != nil {
		logOut.Sync()
	}
	os.Stderr.Sync()
	windows.TerminateProcess(windows.CurrentProcess(), uint32(code))
	os.Exit(code) // not reached
}

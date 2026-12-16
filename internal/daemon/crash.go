package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

// CrashLogPath is where a daemon that dies of a panic or fatal error leaves
// the Go runtime's report.
func CrashLogPath(home string) string { return filepath.Join(home, "crash.log") }

// crashLogLimit: a bigger crash log starts over at the next daemon start.
const crashLogLimit = 1 << 20

// KeepCrashOutput sends the runtime's report of a fatal panic to
// <home>/crash.log as well as stderr. Stderr is lost when nothing keeps it
// (the desktop app, a closed terminal), and then a daemon that vanished
// leaves no trace. Earlier reports stay until the file passes 1 MiB.
func KeepCrashOutput(home string) error {
	path := CrashLogPath(home)
	flag := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > crashLogLimit {
		flag |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flag, 0o600)
	if err != nil {
		return err
	}
	defer f.Close() // SetCrashOutput keeps its own duplicate
	fmt.Fprintf(f, "\n=== linkerd pid %d started %s; a crash report follows only if it crashed ===\n", os.Getpid(), time.Now().Format(time.RFC3339))
	return debug.SetCrashOutput(f, debug.CrashOptions{})
}

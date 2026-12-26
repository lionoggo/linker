// Package portowner finds the process listening on a local TCP port, for
// a start that failed on a busy port: Linker can then name the program
// that holds it.
package portowner

import (
	"path"
	"strings"
)

// Owner is the process listening on a port.
type Owner struct {
	PID int
	Exe string // full path when the OS tells, else the command name
}

// Name is the program's name for people: its file name, without ".exe",
// or the app's name for a macOS app bundle.
func (o Owner) Name() string {
	if o.Exe == "" {
		return ""
	}
	// Either separator, whatever this OS: the path may be Windows'.
	exe := strings.ReplaceAll(o.Exe, `\`, "/")
	for d := exe; d != "/" && d != "." && d != ""; d = path.Dir(d) {
		if b := path.Base(d); path.Ext(b) == ".app" {
			return strings.TrimSuffix(b, ".app")
		}
	}
	b := path.Base(exe)
	if e := path.Ext(b); strings.EqualFold(e, ".exe") {
		b = b[:len(b)-len(e)]
	}
	return b
}

// Listening finds the process listening on TCP port (any local address).
func Listening(port int) (Owner, bool) {
	if port <= 0 || port > 65535 {
		return Owner{}, false
	}
	return listening(port)
}

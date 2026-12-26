package main

import (
	"log"
	"path/filepath"

	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/portowner"
)

// startFailed says why Linker could not start, before any window exists.
// The Windows app has no console: without this a failed start (another
// program on Linker's control port, #237) only reached app.log and the
// app seemed not to open at all.
func startFailed(err error) {
	home, _ := appHome()
	msg := appshell.StartFailMessage(err, appLang(), filepath.Join(home, "app.log"), func(port int) string {
		if o, ok := portowner.Listening(port); ok {
			return o.Name()
		}
		return ""
	})
	log.Printf("start failed: %v", err)
	nativeAlert(appName(), msg)
}

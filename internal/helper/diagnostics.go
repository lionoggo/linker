package helper

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/chenhg5/linker/internal/helperrev"
)

// WithManagedDiagnostics is for the process's one managed Helper run.
// SMAppService does not redirect stderr to helper.log. log.SetOutput alone
// misses unrecovered panics and fatal runtime errors, which write to stderr.
func WithManagedDiagnostics(dir string, run func() error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	open := func(name string) (*os.File, error) {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Chmod(0o600); err != nil {
			f.Close()
			return nil, err
		}
		return f, nil
	}
	f, err := openCappedLog(filepath.Join(dir, "helper.log"), HelperLogMax)
	if err != nil {
		log.Printf("linker helper: opening Helper log: %v", err)
		return run() // Diagnostics must not prevent the core from starting.
	}
	previous := log.Writer()
	log.SetOutput(f)
	defer func() {
		log.SetOutput(previous)
		f.Close()
	}()
	crash, err := open("crash.log")
	if err != nil {
		log.Printf("linker helper: opening crash log: %v", err)
	} else {
		err = debug.SetCrashOutput(crash, debug.CrashOptions{})
		crash.Close() // SetCrashOutput keeps its own file descriptor.
		if err != nil {
			log.Printf("linker helper: setting crash output: %v", err)
		}
	}
	// Keep the crash output set when run panics: the runtime prints after
	// unwinding defers. The CLI process exits when this Helper run ends.
	log.Printf("linker helper: starting pid %d, revision %s", os.Getpid(), helperrev.Revision)
	err = run()
	if err != nil {
		// CLI errors otherwise go to launchd's unrecorded stderr, too.
		log.Printf("linker helper: stopped with error: %v", err)
	} else {
		log.Printf("linker helper: stopped normally")
	}
	return err
}

package update

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// FinishUpdateArg starts a downloaded Windows update in its finishing
// role: it waits for the running Linker to quit, copies itself over that
// Linker's executable and starts it again (InstallWindows). The new
// executable does the work itself, so no script host (PowerShell) is
// started for an update (V2EX #318: security software blocks programs
// that run hidden PowerShell, and flagged Linker for it).
const FinishUpdateArg = "--finish-update"

// FinishedUpdateEnv names, for the Linker an update relaunches, the update
// executable that finished it: it cannot delete itself while it runs, so
// the relaunched Linker deletes it once it has exited
// (RemoveFinishedUpdate).
const FinishedUpdateEnv = "LINKER_FINISHED_UPDATE"

// finishArgs are the finishing role's arguments.
type finishArgs struct {
	pid      int    // the Linker that quits for the update
	target   string // its executable, which the update replaces
	ready    string // file written once the finishing role runs
	relaunch bool   // start target again afterwards
}

func (a finishArgs) argv() []string {
	args := []string{FinishUpdateArg, "--pid", strconv.Itoa(a.pid), "--target", a.target, "--ready", a.ready}
	if a.relaunch {
		args = append(args, "--relaunch")
	}
	return args
}

// IsFinishArgs reports whether args (without the program name) start the
// finishing role.
func IsFinishArgs(args []string) bool { return len(args) > 0 && args[0] == FinishUpdateArg }

func parseFinish(args []string) (finishArgs, error) {
	var a finishArgs
	if !IsFinishArgs(args) {
		return a, errors.New("not an update finishing command")
	}
	fs := flag.NewFlagSet(FinishUpdateArg, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.IntVar(&a.pid, "pid", 0, "")
	fs.StringVar(&a.target, "target", "", "")
	fs.StringVar(&a.ready, "ready", "", "")
	fs.BoolVar(&a.relaunch, "relaunch", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return a, fmt.Errorf("update finishing arguments: %w", err)
	}
	switch {
	case fs.NArg() != 0:
		return a, errors.New("update finishing arguments: unexpected " + fs.Arg(0))
	case a.pid <= 0:
		return a, errors.New("update finishing arguments: no --pid")
	case !filepath.IsAbs(a.target) || !strings.EqualFold(filepath.Ext(a.target), ".exe"):
		return a, errors.New("update finishing arguments: --target must be the full path of an .exe")
	case !filepath.IsAbs(a.ready):
		return a, errors.New("update finishing arguments: --ready must be a full path")
	}
	return a, nil
}

// swapExe puts a copy of src at target. The copy is written next to
// target first, so a failed copy leaves target as it was; then target
// moves to target.old (retried for a while: Windows can hold a quitting
// program's image a moment longer), the copy takes its place, and .old is
// removed. Should the last step fail, target.old is put back.
func swapExe(src, target string, tries int, pause time.Duration) error {
	tmp := target + ".new"
	if err := copyTo(src, tmp); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("copy the update: %w", err)
	}
	old := target + ".old"
	os.Remove(old)
	var err error
	for i := 0; i < tries; i++ {
		if i > 0 {
			time.Sleep(pause)
		}
		if err = os.Rename(target, old); err == nil || os.IsNotExist(err) {
			err = nil
			break
		}
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("move the old Linker aside: %w", err)
	}
	if err := placeExe(tmp, target); err != nil {
		if rerr := os.Rename(old, target); rerr != nil {
			return fmt.Errorf("put the update in place: %w (and restoring the old Linker: %v)", err, rerr)
		}
		os.Remove(tmp)
		return fmt.Errorf("put the update in place: %w", err)
	}
	os.Remove(old)
	return nil
}

// placeExe moves the copied update into place; tests make it fail.
var placeExe = os.Rename

func copyTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// RemoveFinishedUpdate deletes, in the background, the update executable
// that just relaunched this Linker (FinishedUpdateEnv), once it has exited
// and lets go of its file. The variable is cleared so programs this
// Linker starts do not see it. Only a downloaded update executable
// (UpdateExePattern) is ever deleted.
func RemoveFinishedUpdate() {
	path := os.Getenv(FinishedUpdateEnv)
	if path == "" {
		return
	}
	os.Unsetenv(FinishedUpdateEnv)
	if ok, _ := filepath.Match(UpdateExePattern, filepath.Base(path)); !ok || !filepath.IsAbs(path) {
		return
	}
	go removeWhenFree(path, 60, time.Second)
}

func removeWhenFree(path string, tries int, pause time.Duration) bool {
	for i := 0; i < tries; i++ {
		if i > 0 {
			time.Sleep(pause)
		}
		if err := os.Remove(path); err == nil || os.IsNotExist(err) {
			return true
		}
	}
	return false
}

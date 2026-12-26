package update

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// createNewProcessGroup: the finishing update runs in its own process
// group, so it outlives the Linker that started it.
const createNewProcessGroup = 0x00000200

// installerStartWait is how long InstallWindows waits for the update to
// say it is running before giving up (the app then stays open).
var installerStartWait = 20 * time.Second

// oldExitWait is how long the finishing update waits for the old Linker
// to quit before it gives up without replacing anything.
var oldExitWait = 5 * time.Minute

// InstallWindows replaces exe with newExe (checksum verified) once process
// pid exits, putting the old one back if the copy fails, and with relaunch
// starts it again. newExe does that itself: it is started with
// FinishUpdateArg (FinishWindows), and no script or shell is involved. The
// caller then quits. It returns only once newExe says it is running, so an
// update that never starts leaves the app open with an error instead of
// quitting without updating (#242).
func InstallWindows(newExe, exe string, pid int, relaunch bool) error {
	ready := newExe + ".started"
	os.Remove(ready)
	args := finishArgs{pid: pid, target: exe, ready: ready, relaunch: relaunch}
	cmd := exec.Command(newExe, args.argv()...)
	cmd.Dir = filepath.Dir(newExe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("the update installer did not start: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.After(installerStartWait)
	for {
		if _, err := os.Stat(ready); err == nil {
			os.Remove(ready)
			return nil
		}
		select {
		case err := <-exited:
			// A quick update may have written the file and finished
			// between two looks.
			if _, serr := os.Stat(ready); serr == nil {
				os.Remove(ready)
				return nil
			}
			if err == nil {
				err = errors.New("it ended without running")
			}
			return fmt.Errorf("the update installer did not start: %w", err)
		case <-deadline:
			cmd.Process.Kill()
			return errors.New("the update installer did not start in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// FinishWindows is the finishing role of a downloaded update (args start
// with FinishUpdateArg): it says it runs (the ready file InstallWindows
// waits for; a program that ignored the argument and exited would not
// write it), waits for the old Linker to quit, copies this executable
// over the old one (swapExe, which restores the old one on failure),
// removes the other downloaded updates (#294) and, when asked, starts the
// installed Linker again. It runs before Linker reads its home or starts
// a window, and logs to finish-update.log next to this executable.
func FinishWindows(args []string) error {
	a, err := parseFinish(args)
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(self)
	if f, err := os.OpenFile(filepath.Join(dir, "finish-update.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		log.SetOutput(f)
	}
	// A handle on the old Linker before it is told to quit, so its pid
	// cannot be reused by another process in between.
	old, oerr := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(a.pid))
	if err := os.WriteFile(a.ready, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		if oerr == nil {
			windows.CloseHandle(old)
		}
		return fmt.Errorf("update: %w", err)
	}
	// The file stays: InstallWindows may look for it only after this
	// process has finished, and removes it itself.
	log.Printf("update: %s replaces %s once process %d has quit", self, a.target, a.pid)
	if oerr == nil {
		ev, err := windows.WaitForSingleObject(old, uint32(oldExitWait/time.Millisecond))
		windows.CloseHandle(old)
		if err != nil || ev != windows.WAIT_OBJECT_0 {
			log.Printf("update: Linker (process %d) did not quit; nothing replaced", a.pid)
			return errors.New("update: the old Linker did not quit")
		}
	}
	swapped := true
	if err := swapExe(self, a.target, 50, 200*time.Millisecond); err != nil {
		log.Printf("update: %v", err)
		swapped = false
	} else {
		log.Printf("update: installed")
		if removed := PruneUpdates(dir, filepath.Base(self)); len(removed) > 0 {
			log.Printf("update: removed %d old update file(s)", len(removed))
		}
		// Left by updates of Linker 0.7.14 and older, which used a script.
		os.Remove(filepath.Join(dir, "install.ps1"))
		os.Remove(filepath.Join(dir, "install.ps1.started"))
	}
	if !a.relaunch {
		return nil
	}
	// Started again either way: the new Linker, or the old one put back.
	cmd := exec.Command(a.target)
	cmd.Dir = filepath.Dir(a.target)
	cmd.Env = os.Environ()
	if swapped {
		cmd.Env = append(cmd.Env, FinishedUpdateEnv+"="+self)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("update: start %s: %v", a.target, err)
		return err
	}
	cmd.Process.Release()
	return nil
}

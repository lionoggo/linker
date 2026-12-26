//go:build windows

package instance

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

var caseInsensitiveFS = true

type platformLock interface{ release() }

type winLock struct {
	f     *os.File
	mutex windows.Handle
}

func (l *winLock) release() {
	ol := new(windows.Overlapped)
	_ = windows.UnlockFileEx(windows.Handle(l.f.Fd()), 0, 1, 0, ol)
	_ = l.f.Close()
	if l.mutex != 0 {
		_ = windows.ReleaseMutex(l.mutex)
		_ = windows.CloseHandle(l.mutex)
	}
}

// mutexName is the named mutex for home: per session (Local\), so two
// people signed in at once each have their own Linker.
func mutexName(home string) string {
	abs, err := filepath.Abs(home)
	if err != nil {
		abs = home
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(abs))))
	return `Local\Linker-` + hex.EncodeToString(sum[:8])
}

// takeMutex creates and owns the named mutex for home; ErrHeld when
// another process has it.
func takeMutex(home string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(mutexName(home))
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateMutex(nil, true, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		// It exists: owned by another process, or left by one that
		// ended (then the wait below returns at once, abandoned).
		ev, werr := windows.WaitForSingleObject(h, 0)
		if werr == nil && (ev == windows.WAIT_OBJECT_0 || ev == windows.WAIT_ABANDONED) {
			return h, nil
		}
		windows.CloseHandle(h)
		return 0, ErrHeld
	}
	if err != nil {
		return 0, err
	}
	return h, nil
}

func lockPlatform(home string) (platformLock, error) {
	m, err := takeMutex(home)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath(home), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		windows.ReleaseMutex(m)
		windows.CloseHandle(m)
		return nil, err
	}
	ol := new(windows.Overlapped)
	err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, ol)
	if err != nil {
		f.Close()
		windows.ReleaseMutex(m)
		windows.CloseHandle(m)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, ErrHeld
		}
		return nil, err
	}
	return &winLock{f: f, mutex: m}, nil
}

// Alive reports whether process pid runs.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		// Access denied: it runs, as someone else.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	ev, err := windows.WaitForSingleObject(h, 0)
	return err == nil && ev == uint32(windows.WAIT_TIMEOUT)
}

// ExeOf is process pid's executable, when this user may know it.
func ExeOf(pid int) (string, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buf[:n]), true
}

// SameUser: a process this user may end is this user's (OpenProcess with
// PROCESS_TERMINATE fails for other users' processes without admin
// rights, and Linker does not run elevated).
func SameUser(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

// terminate: Windows has no polite signal for a GUI process from outside;
// End's grace period then ends it.
func terminate(pid int) error {
	if !SameUser(pid) {
		return errors.New("process " + strconv.Itoa(pid) + " belongs to another user")
	}
	return nil
}

func kill(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.TerminateProcess(h, 1)
}

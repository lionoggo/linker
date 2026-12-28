//go:build !windows

package instance

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

var caseInsensitiveFS = runtime.GOOS == "darwin"

type platformLock interface{ release() }

type flockLock struct{ f *os.File }

func (l *flockLock) release() {
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
}

func lockPlatform(home string) (platformLock, error) {
	f, err := os.OpenFile(lockPath(home), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, ErrHeld
		}
		return nil, err
	}
	return &flockLock{f: f}, nil
}

// Alive reports whether process pid runs.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// ExeOf is process pid's executable, when this user may know it.
func ExeOf(pid int) (string, bool) {
	if runtime.GOOS == "linux" {
		p, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
		return strings.TrimSuffix(p, " (deleted)"), err == nil
	}
	// macOS: ps prints the executable's full path for comm.
	out, err := exec.Command("/bin/ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	p := strings.TrimSpace(string(out))
	if err != nil || p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	return p, true
}

// SameUser reports whether process pid runs as this user.
func SameUser(pid int) bool {
	out, err := exec.Command("/bin/ps", "-o", "uid=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		if runtime.GOOS == "linux" {
			fi, err := os.Stat("/proc/" + strconv.Itoa(pid))
			if err != nil {
				return false
			}
			st, ok := fi.Sys().(*syscall.Stat_t)
			return ok && int(st.Uid) == os.Getuid()
		}
		return false
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	return err == nil && uid == os.Getuid()
}

func terminate(pid int) error {
	if !SameUser(pid) {
		return errors.New("process " + strconv.Itoa(pid) + " belongs to another user")
	}
	return syscall.Kill(pid, syscall.SIGTERM)
}

func kill(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) }

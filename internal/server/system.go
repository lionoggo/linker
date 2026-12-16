package server

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// RealSystem is this machine. SetPassword stores the web password (the
// daemon's own function, passed in to keep this package small).
type RealSystem struct {
	SetPassword func(home, password string) error
}

func (RealSystem) Root() bool { return os.Geteuid() == 0 }

func (RealSystem) Systemd() bool {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return false
	}
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}

func (RealSystem) UserExists(name string) bool {
	_, err := user.Lookup(name)
	return err == nil
}

func (RealSystem) Exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (RealSystem) ReadFile(p string) ([]byte, error) { return os.ReadFile(p) }

func (RealSystem) WriteFile(p string, data []byte, mode os.FileMode) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (RealSystem) InstallBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	// A rename replaces a running binary; writing over it would fail.
	return os.Rename(tmp, dst)
}

func (RealSystem) MakeHome(dir, name string) error {
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(u.Gid)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

func (s RealSystem) SetWebPassword(home, password string) error {
	if s.SetPassword == nil {
		return errors.New("no password store")
	}
	return s.SetPassword(home, password)
}

func (RealSystem) Remove(p string) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (RealSystem) RemoveAll(p string) error { return os.RemoveAll(p) }

func (RealSystem) Run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return string(out), errors.New(msg)
		}
	}
	return string(out), err
}

//go:build darwin || linux

package helper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	maxInputFiles      = 64
	maxInputBytes      = 32 << 20
	maxTotalInputBytes = 128 << 20
)

// A directory capability, not a previously checked pathname. Every child is
// opened relative to the preceding handle without following symbolic links.
type inputHome struct {
	fd         int
	name, real string
	uid        uint32
}

func openDirectoryTree(path string, storage bool) (int, error) {
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, err
		}
		fd = next
		if storage {
			var st unix.Stat_t
			err := unix.Fstat(fd, &st)
			if err == nil && (st.Uid != 0 && st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 && !(st.Uid == 0 && st.Mode&unix.S_ISVTX != 0)) {
				err = errors.New("helper input storage has an untrusted ancestor")
			}
			if err != nil {
				unix.Close(fd)
				return -1, err
			}
		}
	}
	return fd, nil
}

func openInputHome(home string, owner int) (*inputHome, error) {
	if !filepath.IsAbs(home) {
		return nil, errors.New("helper home must be absolute")
	}
	real, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	real = filepath.Clean(real)
	if real == "/" {
		return nil, errors.New("helper home must not be a filesystem root")
	}
	fd, err := openDirectoryTree(real, false)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	err = unix.Fstat(fd, &st)
	if err == nil && owner >= 0 && st.Uid != uint32(owner) {
		err = errors.New("helper home owner does not match the installed user")
	}
	if err != nil {
		unix.Close(fd)
		return nil, err
	}
	return &inputHome{fd: fd, name: filepath.Clean(home), real: real, uid: st.Uid}, nil
}

func (h *inputHome) open(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("helper input must be a clean absolute path inside home")
	}
	var rel string
	for _, home := range []string{h.name, h.real} {
		r, err := filepath.Rel(home, path)
		if err == nil && r != "." && r != ".." && !strings.HasPrefix(r, "../") {
			rel = r
			break
		}
	}
	if rel == "" {
		return nil, errors.New("helper input is outside the owner's home")
	}
	fd, err := unix.FcntlInt(uintptr(h.fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer func() { unix.Close(fd) }()
	parts := strings.Split(rel, "/")
	for _, part := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		unix.Close(fd)
		fd = next
	}
	leaf := parts[len(parts)-1]
	// Reject special files before opening, then verify the opened object again.
	var before unix.Stat_t
	if err := unix.Fstatat(fd, leaf, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil, err
	}
	if err := h.check(&before); err != nil {
		return nil, err
	}
	f, err := unix.Openat(fd, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	var after unix.Stat_t
	err = unix.Fstat(f, &after)
	if err == nil {
		err = h.check(&after)
	}
	if err == nil && (before.Dev != after.Dev || before.Ino != after.Ino) {
		err = errors.New("helper input changed while opening")
	}
	if err != nil {
		unix.Close(f)
		return nil, err
	}
	return os.NewFile(uintptr(f), "helper-input"), nil
}

func (h *inputHome) check(st *unix.Stat_t) error {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != h.uid || st.Mode&0400 == 0 || st.Nlink != 1 {
		return errors.New("helper input must be a readable regular file owned by the installed user, without hard links")
	}
	return nil
}

func validateInputPath(path, home string) (string, error) {
	if path == "" {
		return path, nil
	}
	h, err := openInputHome(home, -1)
	if err != nil {
		return "", err
	}
	defer unix.Close(h.fd)
	f, err := h.open(path)
	if err != nil {
		return "", err
	}
	f.Close()
	return path, nil
}

func privateInputDirectory(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("helper input storage must be absolute")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	fd, err := openDirectoryTree(real, true)
	if err != nil {
		return "", err
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		return "", errors.New("helper input storage must be helper-owned and not writable by other users")
	}
	return os.MkdirTemp(real, "config-inputs-")
}

func prepareConfig(config []byte, home, dir string, owner int) (result preparedConfig, err error) {
	var h *inputHome
	var generation string
	var total int64
	files := make(map[string]string)
	defer func() {
		if h != nil {
			unix.Close(h.fd)
		}
		if err != nil && generation != "" {
			_ = os.RemoveAll(generation)
		}
	}()
	result.data, err = sanitizeConfig(config, dir, owner, func(path string) (string, error) {
		if path == "" {
			return path, nil
		}
		if copy, ok := files[path]; ok {
			return copy, nil
		}
		if len(files) >= maxInputFiles {
			return "", errors.New("too many helper input files")
		}
		if h == nil {
			var err error
			h, err = openInputHome(home, owner)
			if err != nil {
				return "", err
			}
		}
		src, err := h.open(path)
		if err != nil {
			return "", err
		}
		defer src.Close()
		st, err := src.Stat()
		if err != nil {
			return "", err
		}
		if st.Size() > maxInputBytes {
			return "", errors.New("helper input file size limit exceeded")
		}
		if generation == "" {
			generation, err = privateInputDirectory(dir)
			if err != nil {
				return "", err
			}
		}
		// Preserve extensions because a local rule set may infer its format.
		dest := filepath.Join(generation, fmt.Sprintf("%d%s", len(files), filepath.Ext(path)))
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		n, copyErr := io.Copy(out, io.LimitReader(src, maxInputBytes+1))
		closeErr := out.Close()
		if err := errors.Join(copyErr, closeErr); err != nil {
			return "", err
		}
		total += n
		if n > maxInputBytes || total > maxTotalInputBytes {
			return "", errors.New("helper input file size limit exceeded")
		}
		files[path] = dest
		return dest, nil
	})
	if err == nil && generation != "" {
		result.release = func() error { return os.RemoveAll(generation) }
	}
	return result, err
}

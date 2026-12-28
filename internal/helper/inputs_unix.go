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

	"github.com/chenhg5/linker/internal/core"
)

const (
	maxInputFiles      = 64
	maxInputBytes      = core.MaxInputBytes
	maxTotalInputBytes = core.MaxTotalInputBytes
	// inputsPrefix starts the names of the folders with private copies.
	inputsPrefix = "config-inputs-"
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

// inputStorage is dir without symbolic links, once it and its ancestors are
// found to be the Helper's alone to change.
func inputStorage(dir string) (string, error) {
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
	return real, nil
}

func privateInputDirectory(dir string) (string, error) {
	real, err := inputStorage(dir)
	if err != nil {
		return "", err
	}
	return os.MkdirTemp(real, inputsPrefix)
}

// removeLeftInputs removes the private copies of a Helper that was killed.
// Only this Helper may be using dir: call it once the socket is taken.
func removeLeftInputs(dir string) error {
	real, err := inputStorage(dir)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return err
	}
	var result error
	for _, e := range entries {
		// IsDir is false for a symbolic link.
		if e.IsDir() && strings.HasPrefix(e.Name(), inputsPrefix) {
			result = errors.Join(result, os.RemoveAll(filepath.Join(real, e.Name())))
		}
	}
	return result
}

// inputCopies makes the private copies of one config's files.
type inputCopies struct {
	home, dir  string
	owner      int
	h          *inputHome
	generation string // their folder, made for the first one
	n          int
	total      int64
}

// add copies path. A rule set's copy gets a folder of its own, since the
// core watches the whole folder a rule set lies in. Names are numbers: tags
// come from the names people give their lists.
func (c *inputCopies) add(path string, ruleSet bool) (dest string, size int64, err error) {
	if c.n >= maxInputFiles {
		return "", 0, errors.New("too many helper input files")
	}
	if c.h == nil {
		if c.h, err = openInputHome(c.home, c.owner); err != nil {
			return "", 0, err
		}
	}
	src, err := c.h.open(path)
	if err != nil {
		return "", 0, err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return "", 0, err
	}
	if st.Size() > maxInputBytes {
		return "", 0, errors.New("helper input file size limit exceeded")
	}
	if c.generation == "" {
		if c.generation, err = privateInputDirectory(c.dir); err != nil {
			return "", 0, err
		}
	}
	folder := c.generation
	if ruleSet {
		folder = filepath.Join(folder, "rs", fmt.Sprint(c.n))
		if err := os.MkdirAll(folder, 0700); err != nil {
			return "", 0, err
		}
	}
	dest = filepath.Join(folder, fmt.Sprintf("%d%s", c.n, copyExt(path)))
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", 0, err
	}
	size, copyErr := io.Copy(out, io.LimitReader(src, maxInputBytes+1))
	if err := errors.Join(copyErr, out.Close()); err != nil {
		return "", 0, err
	}
	c.total += size
	if size > maxInputBytes || c.total > maxTotalInputBytes {
		return "", 0, errors.New("helper input file size limit exceeded")
	}
	c.n++
	return dest, size, nil
}

// copyExt is the extension a copy of path keeps, because a local rule set
// may infer its format from it. None with a brace: sing-box replaces "{tag}"
// in a rule set's path with the tag, and one like "/../../x" would lead the
// core out of the Helper's folder.
func copyExt(path string) string {
	ext := filepath.Ext(path)
	if strings.ContainsAny(ext, "{}") {
		return ""
	}
	return ext
}

func prepareConfig(config []byte, home, dir string, owner int) (result preparedConfig, err error) {
	copies := &inputCopies{home: home, dir: dir, owner: owner}
	files := make(map[string]string)
	sets := make(map[string]*ruleSetCopy)
	defer func() {
		if copies.h != nil {
			unix.Close(copies.h.fd)
		}
		if err != nil && copies.generation != "" {
			_ = os.RemoveAll(copies.generation)
		}
	}()
	result.data, err = sanitizeConfigSets(config, dir, owner, func(path string) (string, error) {
		if path == "" {
			return path, nil
		}
		if copy, ok := files[path]; ok {
			return copy, nil
		}
		dest, _, err := copies.add(path, false)
		if err != nil {
			return "", err
		}
		files[path] = dest
		return dest, nil
	}, func(tag, format, path string) (string, error) {
		// Never shared, not even with a certificate read from the same
		// file: UpdateRuleSet replaces this copy and nothing else.
		dest, size, err := copies.add(path, true)
		if err != nil {
			return "", err
		}
		sets[tag] = &ruleSetCopy{path: dest, format: format, size: size, updating: make(chan struct{}, 1)}
		return dest, nil
	})
	if err == nil && copies.generation != "" {
		generation := copies.generation
		result.release = func() error { return os.RemoveAll(generation) }
		result.sets, result.total = sets, copies.total
	}
	return result, err
}

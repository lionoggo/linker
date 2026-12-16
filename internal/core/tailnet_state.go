package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// TailnetState is a tailnet node's identity: the files of its state
// folder that make it the same node (machine key, node key, login
// profiles, Tailnet Lock state). The daemon and the Linker Helper pass it
// to each other so normal and enhanced mode run one node, never two.
// Its contents are secret: never logged.
type TailnetState struct {
	// Name is the tailnet's folder name (TailnetSlug of its policy name).
	Name string
	// Generation is the daemon's count of hand-overs: the Helper keeps
	// the one it was given, so the daemon can tell its own latest copy
	// from an older one the Helper still holds.
	Generation uint64
	// Files are paths relative to the state folder ('/'-separated).
	Files map[string][]byte
}

// Bounds of a TailnetState (a node's state is a few kilobytes; Tailnet
// Lock adds some).
const (
	TailnetStateMaxFiles = 256
	TailnetStateMaxBytes = 8 << 20
)

// TailnetStateFile is the file that holds the node's keys and login
// profiles.
const TailnetStateFile = "tailscaled.state"

// tailnetLockDir holds Tailnet Lock state, per login profile.
const tailnetLockDir = "tka-profiles"

// TailnetSlug is a tailnet's policy name as a folder (and secret) name:
// lower case a-z, 0-9 and '-', at most 40 characters.
func TailnetSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		s = "tailnet"
	}
	return s
}

// ValidTailnetStatePath reports whether p may be part of a TailnetState:
// the state file, or a file under the Tailnet Lock folder; relative,
// clean, no "..", at most three levels deep. Logs and caches never are.
func ValidTailnetStatePath(p string) bool {
	if p == TailnetStateFile {
		return true
	}
	if p == "" || strings.ContainsAny(p, "\\\x00") || path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) < 2 || len(parts) > 4 || parts[0] != tailnetLockDir {
		return false
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

// ReadTailnetState reads the identity files of the state folder dir
// (none: an empty map). Symbolic links and other non-regular files are
// skipped, never followed.
func ReadTailnetState(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	total := 0
	add := func(rel, full string) error {
		fi, err := os.Lstat(full)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil
		}
		if len(files) >= TailnetStateMaxFiles || total+int(fi.Size()) > TailnetStateMaxBytes {
			return errors.New("tailnet state: too large")
		}
		b, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		total += len(b)
		files[rel] = b
		return nil
	}
	if err := add(TailnetStateFile, filepath.Join(dir, TailnetStateFile)); err != nil {
		return nil, err
	}
	lock := filepath.Join(dir, tailnetLockDir)
	if fi, err := os.Lstat(lock); err != nil || !fi.IsDir() {
		return files, nil
	}
	err := filepath.WalkDir(lock, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil // WalkDir does not follow it either
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if strings.Count(rel, "/") >= 3 {
				return fs.SkipDir
			}
			return nil
		}
		if !ValidTailnetStatePath(rel) {
			return nil
		}
		return add(rel, full)
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// WriteTailnetState replaces the state folder dir with files (0700
// folders, 0600 files): written in a new folder next to it, which then
// takes its place, so a crash leaves the old state or the new one. Caches
// and logs of the old folder go with it.
func WriteTailnetState(dir string, files map[string][]byte) error {
	if len(files) > TailnetStateMaxFiles {
		return errors.New("tailnet state: too many files")
	}
	total := 0
	for p, b := range files {
		if !ValidTailnetStatePath(p) {
			return fmt.Errorf("tailnet state: unexpected file %q", p)
		}
		total += len(b)
	}
	if total > TailnetStateMaxBytes {
		return errors.New("tailnet state: too large")
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, "."+filepath.Base(dir)+".new-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o700); err != nil {
		return err
	}
	for p, b := range files {
		full := filepath.Join(tmp, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, b, 0o600); err != nil {
			return err
		}
	}
	old := filepath.Join(parent, "."+filepath.Base(dir)+".old")
	_ = os.RemoveAll(old)
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		_ = os.Rename(old, dir)
		return err
	}
	return os.RemoveAll(old)
}

// SameTailnetState reports whether a and b hold the same files.
func SameTailnetState(a, b map[string][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || string(v) != string(w) {
			return false
		}
	}
	return true
}

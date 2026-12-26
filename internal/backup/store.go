package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

const Keep = 10

var validID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type Info struct {
	ID              string    `json:"id"`
	CreatedAt       time.Time `json:"created_at"`
	Reason          string    `json:"reason"`
	IncludesSecrets bool      `json:"includes_secrets"`
	Size            int64     `json:"size"`
	// Kind is "auto" for a scheduled backup; empty for a recovery point
	// saved before a change or on request.
	Kind string `json:"kind,omitempty"`
	Change
}

// Change is the change a recovery point was saved before, as a summary
// code with its values (docs/api.md, summary codes), for apps that say the
// reason in their own language. Empty when the reason is all there is.
type Change struct {
	ChangeCode string            `json:"change_code,omitempty"`
	ChangeArgs map[string]string `json:"change_args,omitempty"`
}

type stored struct {
	Document *Document `json:"document"`
	Reason   string    `json:"reason"`
	Change
}

// Store keeps backups in Dir, the newest Keep of them (Keep 0: the
// package's Keep). Kind is set on the Info of each.
type Store struct {
	Dir  string
	Keep int
	Kind string
}

func (s Store) keep() int {
	if s.Keep > 0 {
		return s.Keep
	}
	return Keep
}

// WriteFile creates an owner-only file and refuses existing destinations.
// It also works for a CLI's explicitly selected export path.
func WriteFile(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	if _, err = f.Write(b); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	ok = true
	return nil
}
func (s Store) ready() error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return errors.New("cannot create backup directory")
	}
	st, err := os.Lstat(s.Dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return errors.New("backup directory must be a real directory")
	}
	if err = os.Chmod(s.Dir, 0700); err != nil {
		return errors.New("cannot secure backup directory")
	}
	return nil
}
func (s Store) Save(d *Document, reason string) (Info, error) {
	return s.SaveBefore(d, reason, Change{})
}

// SaveBefore is Save, also keeping which change comes next.
func (s Store) SaveBefore(d *Document, reason string, change Change) (Info, error) {
	if err := s.ready(); err != nil {
		return Info{}, err
	}
	b, err := encodeStored(stored{d, reason, change})
	if err != nil {
		return Info{}, err
	}
	id := ID()
	path := filepath.Join(s.Dir, id+".json")
	if len(b) > MaxSize {
		return Info{}, errors.New("recovery point exceeds 8 MiB")
	}
	temp := filepath.Join(s.Dir, ".tmp-"+id)
	if err = WriteFile(temp, b); err != nil {
		return Info{}, errors.New("cannot write recovery point")
	}
	if err = os.Rename(temp, path); err != nil {
		os.Remove(temp)
		return Info{}, errors.New("cannot finalize recovery point")
	}
	if err = syncDirectory(s.Dir); err != nil {
		return Info{}, errors.New("cannot sync completed recovery point")
	}
	info := Info{ID: id, CreatedAt: d.CreatedAt, Reason: reason, IncludesSecrets: d.IncludesSecrets, Size: int64(len(b)), Kind: s.Kind, Change: change}
	if err := s.prune(id); err != nil {
		return info, fmt.Errorf("%w: %v", ErrNotPruned, err)
	}
	return info, nil
}

// ErrNotPruned is Save's error when the backup was saved but older ones
// could not be removed: the Info is good, the error a warning.
var ErrNotPruned = errors.New("backup saved, but older backups could not be removed")

// Prune removes all but the newest Keep backups (after the keep count
// was lowered).
func (s Store) Prune() error { return s.prune("") }

// prune keeps the newest backups, always keeping keepID (the one just
// written, even after a clock adjustment).
func (s Store) prune(keepID string) error {
	list, err := s.List()
	if err != nil {
		return err
	}
	kept := 0
	if keepID != "" {
		kept = 1
	}
	removed := false
	for _, old := range list {
		if old.ID == keepID {
			continue
		}
		if kept < s.keep() {
			kept++
			continue
		}
		if err = os.Remove(filepath.Join(s.Dir, old.ID+".json")); err != nil && !os.IsNotExist(err) {
			return errors.New("recovery point saved but could not prune old backups")
		}
		removed = true
	}
	if removed {
		if err = syncDirectory(s.Dir); err != nil {
			return errors.New("cannot sync recovery-point retention")
		}
	}
	return nil
}

func (s Store) read(id string) (stored, int64, error) {
	if !validID.MatchString(id) {
		return stored{}, 0, errors.New("invalid backup ID")
	}
	st, err := os.Lstat(s.Dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return stored{}, 0, errors.New("backup directory unavailable")
	}
	path := filepath.Join(s.Dir, id+".json")
	st, err = os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0 {
		return stored{}, 0, errors.New("backup not found or not a regular file")
	}
	if st.Size() > MaxSize {
		return stored{}, 0, errors.New("backup is too large")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return stored{}, 0, errors.New("cannot read backup")
	}
	v, err := decodeStored(b)
	return v, st.Size(), err
}
func (s Store) Read(id string) (*Document, error) { v, _, err := s.read(id); return v.Document, err }

// List is Scan without the unreadable files.
func (s Store) List() ([]Info, error) {
	out, _, err := s.Scan()
	return out, err
}

// Count is how many readable backups the folder holds (unreadable files
// are not counted, as List leaves them out).
func (s Store) Count() int {
	list, _ := s.List()
	return len(list)
}

func backupName(name string) bool {
	return len(name) == 37 && filepath.Ext(name) == ".json" && validID.MatchString(name[:32])
}

// Scan lists the backups, newest first, and the IDs of the files that
// could not be read (damaged, too large, not a regular file): one bad
// file neither hides the others nor stops retention.
func (s Store) Scan() (list []Info, unreadable []string, err error) {
	out := []Info{}
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return out, nil, nil
	}
	if err != nil {
		return nil, nil, errors.New("cannot list backups")
	}
	for _, e := range entries {
		name := e.Name()
		if !backupName(name) {
			continue
		}
		v, size, err := s.read(name[:32])
		if err != nil {
			unreadable = append(unreadable, name[:32])
			continue
		}
		out = append(out, Info{ID: name[:32], CreatedAt: v.Document.CreatedAt, Reason: v.Reason, IncludesSecrets: v.Document.IncludesSecrets, Size: size, Kind: s.Kind, Change: v.Change})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out, unreadable, nil
}

func encodeStored(s stored) ([]byte, error) { return json.MarshalIndent(s, "", "  ") }
func decodeStored(b []byte) (stored, error) {
	var s stored
	if json.Unmarshal(b, &s) != nil || s.Document == nil {
		return s, errors.New("invalid recovery point")
	}
	body, err := Encode(s.Document)
	if err != nil {
		return s, errors.New("invalid recovery point")
	}
	if _, err = Decode(body); err != nil {
		return s, err
	}
	return s, nil
}

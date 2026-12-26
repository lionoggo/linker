// Package lanforward turns IP forwarding on for the desktop gateway mode
// (LAN devices that use this computer as their gateway) and puts it back.
//
// Every change is recorded first in a journal file, written atomically and
// synced, so that a crash, a power cut or a reboot cannot leave forwarding
// on: whoever starts next (the Linker Helper, or the elevated app) restores
// from the journal. A switch is put back only while it still holds the
// value Linker set; one someone else changed since is left alone.
package lanforward

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Backend reads and sets forwarding switches by key: "ipv4" for a system
// wide switch (macOS, Linux), "luid:<n>" for one Windows interface.
type Backend interface {
	Get(key string) (bool, error)
	Set(key string, on bool) error
}

// Statuses of a journal entry.
const (
	StatusApplied  = "applied"  // on, as Linker set it
	StatusRestored = "restored" // put back
	StatusExternal = "external_change"
	StatusFailed   = "failed"
)

// Entry is one switch Linker turned on: what it was before.
type Entry struct {
	Key    string `json:"key"`
	Before bool   `json:"before"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

// Journal is the recovery record (JournalFile in the state directory).
type Journal struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
	Entries []Entry   `json:"entries"`
}

// JournalFile is the journal's name in the state directory.
const JournalFile = "forwarding-backup.json"

func journalPath(dir string) string { return filepath.Join(dir, JournalFile) }

func load(dir string) (*Journal, error) {
	b, err := os.ReadFile(journalPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var j Journal
	if err := json.Unmarshal(b, &j); err != nil || j.Version != 1 {
		return nil, errors.New("forwarding recovery record unreadable; leaving forwarding and the record as they are")
	}
	return &j, nil
}

func save(dir string, j *Journal) error {
	j.At = time.Now().UTC()
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".forwarding-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), journalPath(dir))
}

// Enable turns forwarding on for keys. What each switch was before is
// recorded before it is changed; switches recorded earlier keep their
// first "before". Switches recorded earlier that are not in keys any more
// (another interface now) are put back. On failure every switch this call
// turned on is put back.
func Enable(dir string, b Backend, keys []string) error {
	if len(keys) == 0 {
		return errors.New("lanforward: no interface to forward on")
	}
	j, err := load(dir)
	if err != nil {
		return err
	}
	if j == nil {
		j = &Journal{Version: 1}
	}
	// Switches no longer wanted go back first.
	var keep []Entry
	for _, e := range j.Entries {
		if slices.Contains(keys, e.Key) && e.Status == StatusApplied {
			keep = append(keep, e)
			continue
		}
		if e.Status == StatusApplied {
			restoreEntry(b, &e)
		}
		if e.Status == StatusFailed {
			keep = append(keep, e) // retried by the next Restore
		}
	}
	j.Entries = keep
	var added []int
	for _, k := range keys {
		if slices.ContainsFunc(j.Entries, func(e Entry) bool { return e.Key == k && e.Status == StatusApplied }) {
			continue
		}
		before, err := b.Get(k)
		if err != nil {
			return errors.Join(fmt.Errorf("lanforward: reading %s: %w", k, err), undo(dir, b, j, added))
		}
		j.Entries = append(j.Entries, Entry{Key: k, Before: before, Status: StatusApplied})
		added = append(added, len(j.Entries)-1)
		// Recorded before the change: a crash in between restores a
		// switch that may still be off, which is harmless.
		if err := save(dir, j); err != nil {
			return errors.Join(fmt.Errorf("lanforward: recording %s: %w", k, err), undo(dir, b, j, added[:len(added)-1]))
		}
		if !before {
			if err := b.Set(k, true); err != nil {
				return errors.Join(fmt.Errorf("lanforward: turning on %s: %w", k, err), undo(dir, b, j, added))
			}
			if on, err := b.Get(k); err != nil || !on {
				return errors.Join(fmt.Errorf("lanforward: %s did not turn on", k), undo(dir, b, j, added))
			}
		}
	}
	return save(dir, j)
}

// undo puts back the entries at idx (added by a failed Enable).
func undo(dir string, b Backend, j *Journal, idx []int) error {
	var errs []error
	for _, i := range idx {
		restoreEntry(b, &j.Entries[i])
		if j.Entries[i].Status == StatusFailed {
			errs = append(errs, errors.New(j.Entries[i].Error))
		}
	}
	return errors.Join(append(errs, finish(dir, j))...)
}

// restoreEntry puts e back when Linker changed it and it still holds what
// Linker set.
func restoreEntry(b Backend, e *Entry) {
	if e.Before {
		e.Status = StatusRestored // it was on already: nothing to undo
		return
	}
	on, err := b.Get(e.Key)
	switch {
	case err != nil:
		e.Status, e.Error = StatusFailed, fmt.Sprintf("reading %s: %v", e.Key, err)
	case !on:
		e.Status = StatusExternal // turned off by someone else: leave it
	default:
		if err := b.Set(e.Key, false); err != nil {
			e.Status, e.Error = StatusFailed, fmt.Sprintf("turning off %s: %v", e.Key, err)
			return
		}
		if on, err := b.Get(e.Key); err != nil || on {
			e.Status, e.Error = StatusFailed, fmt.Sprintf("%s is still on", e.Key)
			return
		}
		e.Status, e.Error = StatusRestored, ""
	}
}

// finish removes the journal when nothing in it is left to do, else saves
// it for the next Restore.
func finish(dir string, j *Journal) error {
	pending := slices.ContainsFunc(j.Entries, func(e Entry) bool { return e.Status == StatusApplied || e.Status == StatusFailed })
	if !pending {
		if err := os.Remove(journalPath(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return save(dir, j)
}

// Restore puts back every switch in the journal (none: nothing to do). A
// switch that cannot be put back keeps its entry for the next Restore.
func Restore(dir string, b Backend) error {
	j, err := load(dir)
	if err != nil || j == nil {
		return err
	}
	var errs []error
	for i := range j.Entries {
		e := &j.Entries[i]
		if e.Status != StatusApplied && e.Status != StatusFailed {
			continue
		}
		restoreEntry(b, e)
		if e.Status == StatusFailed {
			errs = append(errs, fmt.Errorf("lanforward: %s", e.Error))
		}
	}
	return errors.Join(append(errs, finish(dir, j))...)
}

// Active reports the switches Linker has on now (from the journal).
func Active(dir string) ([]string, error) {
	j, err := load(dir)
	if err != nil || j == nil {
		return nil, err
	}
	var out []string
	for _, e := range j.Entries {
		if e.Status == StatusApplied {
			out = append(out, e.Key)
		}
	}
	return out, nil
}

var privateNets = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), // CGNAT
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("::1/128"),
}

// PrivateNets are the source ranges the gateway serves: RFC 1918, CGNAT,
// link-local, loopback and unique local IPv6.
func PrivateNets() []netip.Prefix { return slices.Clone(privateNets) }

// Private reports whether a is in PrivateNets.
func Private(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range privateNets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// LANAddrs are the addresses LAN devices can use as their gateway: the
// private IPv4 addresses among addrs (the default-route interface's),
// without loopback and link-local ones.
func LANAddrs(addrs []netip.Prefix) []netip.Prefix {
	var out []netip.Prefix
	for _, p := range addrs {
		a := p.Addr().Unmap()
		if !a.Is4() || !Private(a) || a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, netip.PrefixFrom(a, p.Bits()))
	}
	return out
}

package lanforward

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

type fake struct {
	on      map[string]bool
	failSet map[string]bool
	sets    int
}

func (f *fake) Get(k string) (bool, error) {
	if _, ok := f.on[k]; !ok {
		return false, errors.New("no such switch")
	}
	return f.on[k], nil
}

func (f *fake) Set(k string, v bool) error {
	if f.failSet[k] {
		return errors.New("refused")
	}
	f.sets++
	f.on[k] = v
	return nil
}

func journalExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, JournalFile))
	return err == nil
}

func TestEnableRestore(t *testing.T) {
	dir := t.TempDir()
	b := &fake{on: map[string]bool{"a": false, "b": true}}
	if err := Enable(dir, b, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if !b.on["a"] || !b.on["b"] || !journalExists(dir) {
		t.Fatalf("enable: %v", b.on)
	}
	if fi, _ := os.Stat(filepath.Join(dir, JournalFile)); fi.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Fatalf("journal mode %v", fi.Mode())
	}
	act, _ := Active(dir)
	if len(act) != 2 {
		t.Fatalf("active %v", act)
	}
	// A reload keeps the first "before".
	if err := Enable(dir, b, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, b); err != nil {
		t.Fatal(err)
	}
	// a goes back off; b was on before Linker, so it stays on.
	if b.on["a"] || !b.on["b"] || journalExists(dir) {
		t.Fatalf("restore: %v journal %v", b.on, journalExists(dir))
	}
	// Nothing recorded: nothing to do.
	if err := Restore(dir, b); err != nil {
		t.Fatal(err)
	}
}

// A switch someone else turned off meanwhile is left alone.
func TestRestoreExternalChange(t *testing.T) {
	dir := t.TempDir()
	b := &fake{on: map[string]bool{"a": false}}
	if err := Enable(dir, b, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	b.on["a"] = false // turned off by hand
	sets := b.sets
	if err := Restore(dir, b); err != nil {
		t.Fatal(err)
	}
	if b.sets != sets || journalExists(dir) {
		t.Fatalf("touched an external change: sets %d→%d", sets, b.sets)
	}
}

// A crash leaves the journal: the next start restores from it; a switch
// that cannot be put back keeps its entry.
func TestRecoveryAndFailedRestore(t *testing.T) {
	dir := t.TempDir()
	b := &fake{on: map[string]bool{"a": false}}
	if err := Enable(dir, b, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	// "Crash": a new process with the same state directory.
	b.failSet = map[string]bool{"a": true}
	if err := Restore(dir, b); err == nil || !journalExists(dir) {
		t.Fatalf("a failed restore must keep the record: %v", err)
	}
	b.failSet = nil
	if err := Restore(dir, b); err != nil || b.on["a"] || journalExists(dir) {
		t.Fatalf("retry: %v %v", err, b.on)
	}
}

// Moving to another interface puts the old one back; a failed enable
// undoes what it turned on.
func TestEnableChangesAndFailures(t *testing.T) {
	dir := t.TempDir()
	b := &fake{on: map[string]bool{"a": false, "b": false, "c": false}}
	if err := Enable(dir, b, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := Enable(dir, b, []string{"b"}); err != nil {
		t.Fatal(err)
	}
	if b.on["a"] || !b.on["b"] {
		t.Fatalf("switch: %v", b.on)
	}
	b.failSet = map[string]bool{"c": true}
	if err := Enable(dir, b, []string{"b", "c"}); err == nil {
		t.Fatal("no error")
	}
	if b.on["c"] || !b.on["b"] {
		t.Fatalf("after a failed enable: %v", b.on)
	}
	if err := Enable(dir, b, []string{"missing"}); err == nil {
		t.Fatal("unknown switch")
	}
	if err := Enable(dir, b, nil); err == nil {
		t.Fatal("no keys")
	}
	b.failSet = nil
	if err := Restore(dir, b); err != nil || b.on["b"] {
		t.Fatalf("restore: %v %v", err, b.on)
	}
}

func TestUnreadableJournal(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, JournalFile), []byte("{"), 0o600)
	b := &fake{on: map[string]bool{"a": true}}
	if err := Restore(dir, b); err == nil || b.sets != 0 {
		t.Fatalf("%v sets %d", err, b.sets)
	}
	if err := Enable(dir, b, []string{"a"}); err == nil {
		t.Fatal("enabled over an unreadable record")
	}
}

func TestPrivate(t *testing.T) {
	for s, want := range map[string]bool{
		"10.1.2.3": true, "172.16.0.1": true, "172.32.0.1": false, "192.168.1.5": true, "100.64.0.1": true, "100.128.0.1": false,
		"169.254.1.1": true, "127.0.0.1": true, "8.8.8.8": false, "fd00::1": true, "fe80::1": true, "2001:db8::1": false, "::ffff:192.168.1.1": true,
	} {
		if got := Private(netip.MustParseAddr(s)); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
	got := LANAddrs([]netip.Prefix{netip.MustParsePrefix("192.168.1.20/24"), netip.MustParsePrefix("169.254.3.4/16"), netip.MustParsePrefix("fd00::5/64"), netip.MustParsePrefix("203.0.113.9/24")})
	if len(got) != 1 || got[0].String() != "192.168.1.20/24" {
		t.Fatalf("LANAddrs %v", got)
	}
}

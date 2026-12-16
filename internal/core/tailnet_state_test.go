package core

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestValidTailnetStatePath(t *testing.T) {
	for p, ok := range map[string]bool{
		"tailscaled.state":             true,
		"tka-profiles/abc/chonk":       true,
		"tka-profiles/abc/x/y":         true,
		"tka-profiles/abc/x/y/z":       false, // too deep
		"tka-profiles":                 false,
		"tailscaled.log.conf":          false,
		"profile-data/abc/netmap":      false, // a cache
		"../tailscaled.state":          false,
		"/tailscaled.state":            false,
		"tka-profiles/../x":            false,
		"tka-profiles/./x":             false,
		"tka-profiles//x":              false,
		"tka-profiles/.hidden":         false,
		`tka-profiles\x`:               false,
		"tka-profiles/abc/chonk\x00ab": false,
	} {
		if ValidTailnetStatePath(p) != ok {
			t.Errorf("%q: want %v", p, ok)
		}
	}
}

func TestTailnetStateRoundTrip(t *testing.T) {
	src := filepath.Join(t.TempDir(), "state")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(src, "tka-profiles", "p1"), 0o700))
	must(os.MkdirAll(filepath.Join(src, "profile-data", "p1"), 0o700))
	must(os.WriteFile(filepath.Join(src, "tailscaled.state"), []byte(`{"_current-profile":"cDE="}`), 0o600))
	must(os.WriteFile(filepath.Join(src, "tka-profiles", "p1", "chonk"), []byte("lock"), 0o600))
	must(os.WriteFile(filepath.Join(src, "profile-data", "p1", "netmap-cache"), []byte("cache"), 0o600))
	must(os.WriteFile(filepath.Join(src, "tailscaled.log.conf"), []byte("log"), 0o600))
	outside := filepath.Join(t.TempDir(), "secret")
	must(os.WriteFile(outside, []byte("not mine"), 0o600))
	if runtime.GOOS != "windows" {
		must(os.Symlink(outside, filepath.Join(src, "tka-profiles", "p1", "link")))
	}
	files, err := ReadTailnetState(src)
	must(err)
	if len(files) != 2 || string(files["tailscaled.state"]) == "" || string(files["tka-profiles/p1/chonk"]) != "lock" {
		t.Fatalf("read %v", keys(files))
	}

	dst := filepath.Join(t.TempDir(), "x", "state")
	must(os.MkdirAll(dst, 0o700))
	must(os.WriteFile(filepath.Join(dst, "stale"), []byte("old"), 0o600))
	must(WriteTailnetState(dst, files))
	got, err := ReadTailnetState(dst)
	must(err)
	if !SameTailnetState(files, got) {
		t.Fatalf("round trip: %v", keys(got))
	}
	if _, err := os.Stat(filepath.Join(dst, "stale")); !os.IsNotExist(err) {
		t.Fatal("old files of the folder should be gone")
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(filepath.Join(dst, "tailscaled.state"))
		di, _ := os.Stat(dst)
		if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
			t.Fatalf("modes %v %v", fi.Mode(), di.Mode())
		}
	}
	ents, _ := os.ReadDir(filepath.Dir(dst))
	if len(ents) != 1 {
		t.Fatalf("leftovers next to the folder: %v", ents)
	}
	// Empty: a node without identity (after a logout).
	must(WriteTailnetState(dst, map[string][]byte{}))
	if got, _ := ReadTailnetState(dst); len(got) != 0 {
		t.Fatalf("empty: %v", keys(got))
	}
	// Nothing outside the identity files is written.
	if err := WriteTailnetState(dst, map[string][]byte{"../escape": nil}); err == nil {
		t.Fatal("a path outside the folder was accepted")
	}
	if err := WriteTailnetState(dst, map[string][]byte{"tailscaled.state": make([]byte, TailnetStateMaxBytes+1)}); err == nil {
		t.Fatal("too large accepted")
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

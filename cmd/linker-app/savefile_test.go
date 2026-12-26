package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCleanFileName(t *testing.T) {
	for in, want := range map[string]string{
		"linker-backup-2026-12-07.json": "linker-backup-2026-12-07.json",
		"../../etc/passwd":              "passwd",
		`C:\Users\x\a.json`:             "a.json",
		"a:b*c?.zip":                    "a_b_c_.zip",
		"":                              "linker-file",
		"..":                            "linker-file",
	} {
		if got := cleanFileName(in); got != want {
			t.Errorf("cleanFileName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWritePrivateReplacesOpenMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	fi, err := os.Stat(path)
	if err != nil || string(b) != "new" {
		t.Fatalf("%q %v", b, err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode().Perm())
	}
}

package update

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestPruneUpdatesRemovesOldDownloads(t *testing.T) {
	dir := t.TempDir()
	files := []string{
		"Linker_v0.3.30_windows_amd64.exe",
		"Linker_v0.3.37_windows_amd64.exe",
		"Linker_v0.3.38_windows_amd64.exe",
		"install.ps1",
		"install.ps1.started",
		"notes.txt",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removed := PruneUpdates(dir, "")
	sort.Strings(removed)
	want := []string{
		"Linker_v0.3.30_windows_amd64.exe",
		"Linker_v0.3.37_windows_amd64.exe",
		"Linker_v0.3.38_windows_amd64.exe",
	}
	if len(removed) != len(want) {
		t.Fatalf("removed %v, want %v", removed, want)
	}
	for i := range want {
		if removed[i] != want[i] {
			t.Fatalf("removed %v, want %v", removed, want)
		}
	}
	// Everything else stays.
	for _, name := range []string{"install.ps1", "install.ps1.started", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s removed: %v", name, err)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 3 {
		t.Errorf("%d files left, want 3", len(left))
	}
}

func TestPruneUpdatesKeepsNamedFile(t *testing.T) {
	dir := t.TempDir()
	keep := "Linker_v0.3.39_windows_amd64.exe"
	for _, name := range []string{"Linker_v0.3.38_windows_amd64.exe", keep} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removed := PruneUpdates(dir, keep)
	if len(removed) != 1 || removed[0] != "Linker_v0.3.38_windows_amd64.exe" {
		t.Fatalf("removed %v, want only the older one", removed)
	}
	if _, err := os.Stat(filepath.Join(dir, keep)); err != nil {
		t.Errorf("kept file removed: %v", err)
	}
}

func TestPruneUpdatesMissingDir(t *testing.T) {
	if removed := PruneUpdates(filepath.Join(t.TempDir(), "absent"), ""); len(removed) != 0 {
		t.Fatalf("removed %v from a missing folder", removed)
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewHomeIsConfinedToAcceptanceDirectory(t *testing.T) {
	oldFlavor, oldHome := flavor, previewHome
	t.Cleanup(func() { flavor, previewHome = oldFlavor, oldHome })
	flavor = "preview"
	dir, err := os.MkdirTemp("", "linker-exit-acceptance-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	previewHome = dir
	got, err := appHome()
	if err != nil || !strings.Contains(got, "linker-exit-acceptance-") {
		t.Fatalf("home=%s err=%v", got, err)
	}
	previewHome = t.TempDir()
	if _, err := appHome(); err == nil {
		t.Fatal("arbitrary home accepted")
	}
	previewHome = filepath.Join(dir, "nested")
	if err := os.Mkdir(previewHome, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := appHome(); err == nil {
		t.Fatal("nested home accepted")
	}
}

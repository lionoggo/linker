package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDropFromMimeappsKeepsOtherApps(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mimeapps.list")
	in := "[Default Applications]\nx-scheme-handler/clash=dev.linker.app-clash.desktop;\ntext/html=firefox.desktop;\n\n" +
		"[Added Associations]\nx-scheme-handler/clash=other.desktop;dev.linker.app-clash.desktop;\n"
	if err := os.WriteFile(p, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := dropFromMimeapps(p, clashMime, clashDesktopID); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	want := "[Default Applications]\ntext/html=firefox.desktop;\n\n[Added Associations]\nx-scheme-handler/clash=other.desktop;\n"
	if string(got) != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if err := dropFromMimeapps(filepath.Join(t.TempDir(), "none"), clashMime, clashDesktopID); err != nil {
		t.Fatalf("missing file: %v", err)
	}
}

func TestDesktopQuote(t *testing.T) {
	if got, want := desktopQuote(`/opt/My "Apps"/$x\100%linker`), `"/opt/My \\"Apps\\"/\\$x\\\\100%%linker"`; got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

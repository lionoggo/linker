package appicon

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNoIconForPlainBinary(t *testing.T) {
	c := NewCache(t.TempDir())
	if _, err := c.Get("/usr/libexec/syspolicyd"); !errors.Is(err, ErrNoIcon) {
		t.Fatalf("err = %v, want ErrNoIcon", err)
	}
}

func TestIconSource(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS bundle layout")
	}
	got := iconSource("/Applications/Google Chrome.app/Contents/Frameworks/Google Chrome Framework.framework/Helpers/Google Chrome Helper.app/Contents/MacOS/Google Chrome Helper")
	if got != "/Applications/Google Chrome.app" {
		t.Fatalf("got %q", got)
	}
}

func TestRealIconOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs macOS")
	}
	c := NewCache(t.TempDir())
	b, err := c.Get("/System/Applications/Calculator.app/Contents/MacOS/Calculator")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 100 || string(b[1:4]) != "PNG" {
		t.Fatalf("not a PNG (%d bytes)", len(b))
	}
}

// TestRealIconOnWindows reads a system program's icon without any helper
// program.
func TestRealIconOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs Windows")
	}
	c := NewCache(t.TempDir())
	b, err := c.Get(`C:\Windows\explorer.exe`)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 100 || string(b[1:4]) != "PNG" {
		t.Fatalf("not a PNG (%d bytes)", len(b))
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if r := img.Bounds(); r.Dx() < 16 || r.Dx() != r.Dy() {
		t.Fatalf("icon is %v", r)
	}
	// Some pixel is visible.
	visible := false
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y && !visible; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				visible = true
				break
			}
		}
	}
	if !visible {
		t.Fatal("icon is fully transparent")
	}
}

// TestIconsOfListedExes extracts the icons of the executables listed in
// LINKER_TEST_ICON_EXES (separated by ';') into LINKER_TEST_ICON_DIR, for
// looking at them on a real machine. It is skipped unless both are set.
func TestIconsOfListedExes(t *testing.T) {
	list, dir := os.Getenv("LINKER_TEST_ICON_EXES"), os.Getenv("LINKER_TEST_ICON_DIR")
	if list == "" || dir == "" {
		t.Skip("set LINKER_TEST_ICON_EXES and LINKER_TEST_ICON_DIR")
	}
	c := NewCache(t.TempDir())
	for i, exe := range strings.Split(list, ";") {
		b, err := c.Get(exe)
		if err != nil {
			t.Errorf("%s: %v", exe, err)
			continue
		}
		out := filepath.Join(dir, fmt.Sprintf("%02d-%s.png", i, strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe))))
		if err := os.WriteFile(out, b, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s -> %s (%d bytes)", exe, out, len(b))
	}
}

package appicon

import "testing"

func TestIconImageKeepsAlpha(t *testing.T) {
	// Two pixels: opaque blue-ish, half transparent red-ish (BGRA).
	color := []byte{0x10, 0x20, 0x30, 0xFF, 0x00, 0x00, 0xF0, 0x80}
	mask := []byte{0xFF, 0xFF, 0xFF, 0x00, 0xFF, 0xFF, 0xFF, 0x00} // ignored: the icon has alpha
	img := iconImage(color, mask, 2, 1)
	want := []byte{0x30, 0x20, 0x10, 0xFF, 0xF0, 0x00, 0x00, 0x80}
	if string(img.Pix) != string(want) {
		t.Fatalf("pix = % x, want % x", img.Pix, want)
	}
}

func TestIconImageUsesMaskWithoutAlpha(t *testing.T) {
	color := []byte{0x10, 0x20, 0x30, 0x00, 0x40, 0x50, 0x60, 0x00}
	mask := []byte{0x00, 0x00, 0x00, 0x00, 0xFF, 0xFF, 0xFF, 0x00} // second pixel transparent
	img := iconImage(color, mask, 2, 1)
	want := []byte{0x30, 0x20, 0x10, 0xFF, 0x60, 0x50, 0x40, 0x00}
	if string(img.Pix) != string(want) {
		t.Fatalf("pix = % x, want % x", img.Pix, want)
	}
	// No mask at all: opaque.
	if img := iconImage(color, nil, 2, 1); img.Pix[7] != 0xFF {
		t.Fatalf("pix = % x", img.Pix)
	}
}

func TestIconImageShortInput(t *testing.T) {
	if img := iconImage([]byte{1, 2, 3}, nil, 2, 2); img.Bounds().Dx() != 2 || img.Pix[3] != 0 {
		t.Fatalf("short input: %v", img.Pix)
	}
}

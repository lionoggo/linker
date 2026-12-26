package appicon

import (
	"errors"
	"fmt"
	"image/png"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func iconSource(exe string) string {
	if !strings.HasSuffix(strings.ToLower(exe), ".exe") {
		return ""
	}
	return exe
}

var (
	shell32               = windows.NewLazySystemDLL("shell32.dll")
	user32                = windows.NewLazySystemDLL("user32.dll")
	gdi32                 = windows.NewLazySystemDLL("gdi32.dll")
	procSHDefExtractIconW = shell32.NewProc("SHDefExtractIconW")
	procGetIconInfo       = user32.NewProc("GetIconInfo")
	procDestroyIcon       = user32.NewProc("DestroyIcon")
	procGetDC             = user32.NewProc("GetDC")
	procReleaseDC         = user32.NewProc("ReleaseDC")
	procGetDIBits         = gdi32.NewProc("GetDIBits")
	procGetObjectW        = gdi32.NewProc("GetObjectW")
	procDeleteObject      = gdi32.NewProc("DeleteObject")
)

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  windows.Handle
	hbmColor windows.Handle
}

type bitmap struct {
	bmType       int32
	bmWidth      int32
	bmHeight     int32
	bmWidthBytes int32
	bmPlanes     uint16
	bmBitsPixel  uint16
	bmBits       uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

// bitmapInfo is a BITMAPINFO with room for the colour table GetDIBits may
// write for a mask bitmap.
type bitmapInfo struct {
	header bitmapInfoHeader
	colors [256]uint32
}

const sOK = 0

// extract writes the first icon of the executable src, Size pixels
// across, to out as a PNG. It reads the icon resource directly
// (SHDefExtractIconW, then the icon's bitmaps through GDI): no PowerShell
// or other helper program is started (V2EX #318). An executable without an
// icon of its own has none.
func extract(src, out string) error {
	path, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	var icon windows.Handle
	// nIconSize: the large icon's size in the low word, no small icon.
	hr, _, _ := procSHDefExtractIconW.Call(uintptr(unsafe.Pointer(path)), 0, 0, uintptr(unsafe.Pointer(&icon)), 0, Size)
	if hr != sOK || icon == 0 {
		return ErrNoIcon
	}
	defer procDestroyIcon.Call(uintptr(icon))

	var info iconInfo
	if ok, _, err := procGetIconInfo.Call(uintptr(icon), uintptr(unsafe.Pointer(&info))); ok == 0 {
		return fmt.Errorf("GetIconInfo: %w", err)
	}
	if info.hbmMask != 0 {
		defer procDeleteObject.Call(uintptr(info.hbmMask))
	}
	if info.hbmColor == 0 {
		return errors.New("monochrome icon")
	}
	defer procDeleteObject.Call(uintptr(info.hbmColor))

	var bm bitmap
	if n, _, _ := procGetObjectW.Call(uintptr(info.hbmColor), unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm))); n == 0 {
		return errors.New("GetObject failed")
	}
	w, h := int(bm.bmWidth), int(bm.bmHeight)
	if w <= 0 || h <= 0 || w > 1024 || h > 1024 {
		return fmt.Errorf("icon is %dx%d", w, h)
	}
	dc, _, _ := procGetDC.Call(0)
	if dc == 0 {
		return errors.New("GetDC failed")
	}
	defer procReleaseDC.Call(0, dc)
	color, err := dibits(dc, info.hbmColor, w, h)
	if err != nil {
		return err
	}
	var mask []byte
	if info.hbmMask != 0 {
		mask, _ = dibits(dc, info.hbmMask, w, h)
	}

	f, err := os.OpenFile(out, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := png.Encode(f, iconImage(color, mask, w, h)); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// dibits reads bitmap bm as 32-bit top-down pixels.
func dibits(dc uintptr, bm windows.Handle, w, h int) ([]byte, error) {
	buf := make([]byte, w*h*4)
	bi := &bitmapInfo{header: bitmapInfoHeader{
		biWidth:    int32(w),
		biHeight:   -int32(h), // top row first
		biPlanes:   1,
		biBitCount: 32,
	}}
	bi.header.biSize = uint32(unsafe.Sizeof(bi.header))
	const dibRGBColors = 0
	if n, _, _ := procGetDIBits.Call(dc, uintptr(bm), 0, uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(bi)), dibRGBColors); int(n) != h {
		return nil, errors.New("GetDIBits failed")
	}
	return buf, nil
}

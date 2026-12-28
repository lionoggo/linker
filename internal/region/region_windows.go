package region

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	getUserDefaultGeoName    = kernel32.NewProc("GetUserDefaultGeoName") // Windows 10 1709
	getUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")
)

// systemCountry: Settings › Time & language › Region › Country or region;
// before Windows 10 1709, the regional format's country.
func systemCountry() string {
	if getUserDefaultGeoName.Find() == nil {
		var buf [16]uint16
		if n, _, _ := getUserDefaultGeoName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
			// "RU", or a UN area code such as "001" when none is set.
			if name := windows.UTF16ToString(buf[:]); len(name) == 2 {
				return name
			}
		}
	}
	var buf [85]uint16 // LOCALE_NAME_MAX_LENGTH
	if n, _, _ := getUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
		if c := localeCountry(windows.UTF16ToString(buf[:])); c != "" {
			return c
		}
	}
	return envCountry(os.Getenv)
}

// systemLangs: the user's preferred display languages (Settings › Time &
// language), such as zh-TW or en-US.
func systemLangs() []string {
	if tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(tags) > 0 {
		return tags
	}
	return envLangs(os.Getenv)
}

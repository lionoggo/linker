package helper

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Parse only: do not clean/expand, stat, resolve symlinks, or consult Windows.
// Accept a conservative local drive-absolute spelling before any privileged
// lookup. Authorization still requires the verified client token and held
// object handles; neither case folding nor this spelling check proves ancestry.
func validateWindowsPathSyntax(path string) error {
	bad := func() error { return errors.New("helper: input requires an unambiguous local Windows drive path") }
	if len(path) < 4 || len(path) > 32760 || !utf8.ValidString(path) {
		return bad()
	}
	drive := path[0]
	if !(drive >= 'A' && drive <= 'Z' || drive >= 'a' && drive <= 'z') || path[1] != ':' || path[2] != '\\' {
		return bad()
	}
	for _, part := range strings.Split(path[3:], `\`) {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, " ") || strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".") {
			return bad()
		}
		for _, ch := range part {
			if ch < 32 || ch == 127 || strings.ContainsRune(`<>:"/|?*`, ch) {
				return bad()
			}
		}
		// DOS devices remain reserved with an extension, with spaces before it,
		// or with Windows' ISO-8859-1 superscript COM/LPT digits.
		stem, _, _ := strings.Cut(part, ".")
		stem = strings.ToUpper(strings.TrimRight(stem, " "))
		switch stem {
		case "CON", "PRN", "AUX", "NUL", "CLOCK$", "CONIN$", "CONOUT$", "GLOBALROOT":
			return bad()
		}
		for _, prefix := range []string{"COM", "LPT"} {
			if strings.HasPrefix(stem, prefix) {
				suffix := strings.TrimPrefix(stem, prefix)
				if len(suffix) == 1 && suffix[0] >= '0' && suffix[0] <= '9' || suffix == "¹" || suffix == "²" || suffix == "³" {
					return bad()
				}
			}
		}
	}
	return nil
}

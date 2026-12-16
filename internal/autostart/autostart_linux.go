package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// On Linux, desktops start the entries in $XDG_CONFIG_HOME/autostart at
// login (the XDG Autostart specification).

func entryPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "autostart", Label+".desktop"), nil
}

func enabled() (bool, error) {
	p, err := entryPath()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// execQuote quotes an argument for a desktop entry's Exec key.
func execQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`).Replace(s) + `"`
}

func set(on bool, exe string, hidden bool) error {
	p, err := entryPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	// An AppImage runs from a temporary mount: start the image itself.
	if img := os.Getenv("APPIMAGE"); img != "" {
		exe = img
	}
	if exe == "" {
		return errors.New("launch at login needs the Linker app")
	}
	arg := ""
	if hidden {
		arg = " " + HiddenArg
	}
	entry := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Linker\n" +
		"Exec=" + strings.ReplaceAll(execQuote(exe), "%", "%%") + arg + "\n" +
		"Icon=" + Label + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	if b, err := os.ReadFile(p); err == nil && string(b) == entry {
		return nil // already so
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(entry), 0o644)
}

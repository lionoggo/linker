package autostart

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
)

func plistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", Label+".plist"), nil
}

func enabled() (bool, error) {
	p, err := plistPath()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// bundleOf returns /Applications/Linker.app for .../Linker.app/Contents/MacOS/linker-app.
func bundleOf(exe string) string {
	if i := strings.Index(exe, ".app/Contents/"); i >= 0 {
		return exe[:i+len(".app")]
	}
	return ""
}

func set(on bool, exe string, hidden bool) error {
	p, err := plistPath()
	if err != nil {
		return err
	}
	if !on {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	bundle := bundleOf(exe)
	if bundle == "" {
		return fmt.Errorf("launch at login needs the Linker app (not found from %s)", exe)
	}
	// "open -a" starts the bundle the normal way (Dock, menu bar, single
	// instance); "--args" passes the rest to the app.
	args := ""
	if hidden {
		args = "\n\t\t<string>--args</string>\n\t\t<string>" + HiddenArg + "</string>"
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/bin/open</string>
		<string>-a</string>
		<string>%s</string>%s
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, Label, html.EscapeString(bundle), args)
	if b, err := os.ReadFile(p); err == nil && string(b) == plist {
		return nil // already so
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(plist), 0o644)
}

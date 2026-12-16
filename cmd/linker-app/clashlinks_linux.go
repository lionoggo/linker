package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	clashMime = "x-scheme-handler/clash"
	// clashDesktopID is a per-user .desktop file that exists only while the
	// switch is on. The packaged dev.linker.app.desktop does not list
	// x-scheme-handler/clash (that would offer Linker for clash:// links
	// with the switch off), and desktops may ignore a default whose
	// .desktop file does not declare the scheme.
	clashDesktopID = "dev.linker.app-clash.desktop"
)

// clashSystem is clash:// through xdg-mime and mimeapps.list. A snapshot
// is the previous default's desktop ID.
type clashSystem struct{}

func (clashSystem) Supported() bool {
	_, err := exec.LookPath("xdg-mime")
	return err == nil
}

func (clashSystem) ID() string { return clashDesktopID }

func (clashSystem) Current() (string, error) {
	out, err := exec.Command("xdg-mime", "query", "default", clashMime).Output()
	if err != nil {
		return "", fmt.Errorf("xdg-mime query: %w", err)
	}
	cur := strings.TrimSpace(string(out))
	if cur == clashDesktopID {
		// The app may have moved (an AppImage, a new package path): keep
		// the file pointing at this executable.
		_ = writeClashDesktop(false)
	}
	return cur, nil
}

func (s clashSystem) Snapshot() (string, error) {
	cur, err := s.Current()
	if cur == clashDesktopID {
		cur = ""
	}
	return cur, err
}

func (clashSystem) TakeOver() error {
	if err := writeClashDesktop(true); err != nil {
		return err
	}
	if out, err := exec.Command("xdg-mime", "default", clashDesktopID, clashMime).CombinedOutput(); err != nil {
		os.Remove(clashDesktopPath())
		return fmt.Errorf("xdg-mime could not set the handler: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Restore makes prev the default again; with none, Linker's entry is taken
// out of mimeapps.list (xdg-mime cannot unset a default). Other apps on the
// same line stay. The per-user .desktop file is removed.
func (clashSystem) Restore(prev string) error {
	var errs []error
	if prev != "" {
		if out, err := exec.Command("xdg-mime", "default", prev, clashMime).CombinedOutput(); err != nil {
			errs = append(errs, fmt.Errorf("xdg-mime default %s: %v %s", prev, err, strings.TrimSpace(string(out))))
		}
	}
	for _, p := range mimeappsLists() {
		if err := dropFromMimeapps(p, clashMime, clashDesktopID); err != nil {
			errs = append(errs, err)
		}
	}
	if err := os.Remove(clashDesktopPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func clashDesktopPath() string {
	return filepath.Join(dataHome(), "applications", clashDesktopID)
}

// writeClashDesktop writes the .desktop file for this executable; create
// false only refreshes one that exists.
func writeClashDesktop(create bool) error {
	path := clashDesktopPath()
	old, err := os.ReadFile(path)
	if err != nil && !create {
		return nil
	}
	exe := os.Getenv("APPIMAGE") // the AppImage itself, not its mount
	if exe == "" {
		if exe, err = os.Executable(); err != nil {
			return err
		}
	}
	body := "[Desktop Entry]\nType=Application\nName=Linker\nIcon=dev.linker.app\nNoDisplay=true\n" +
		"Exec=" + desktopQuote(exe) + " %u\nMimeType=" + clashMime + ";\n"
	if string(old) == body {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return err
	}
	if _, err := exec.LookPath("update-desktop-database"); err == nil {
		_ = exec.Command("update-desktop-database", filepath.Dir(path)).Run()
	}
	return nil
}

// desktopQuote quotes an Exec argument (Desktop Entry spec; % starts a
// field code, so a literal one is %%).
func desktopQuote(s string) string {
	r := strings.NewReplacer(`%`, `%%`, `\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", `$`, `\\$`)
	return `"` + r.Replace(s) + `"`
}

// mimeappsLists are the per-user files a default can be written to.
func mimeappsLists() []string {
	return []string{
		filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config")), "mimeapps.list"),
		filepath.Join(dataHome(), "applications", "mimeapps.list"),
	}
}

// dropFromMimeapps removes id from mime's lines (in every section) and
// drops a line left empty.
func dropFromMimeapps(path, mime, id string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var out []string
	changed := false
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		line := sc.Text()
		key, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != mime {
			out = append(out, line)
			continue
		}
		var keep []string
		removed := false
		for _, v := range strings.Split(val, ";") {
			switch v = strings.TrimSpace(v); {
			case v == id:
				removed = true
			case v != "":
				keep = append(keep, v)
			}
		}
		if !removed {
			out = append(out, line)
			continue
		}
		changed = true
		if len(keep) > 0 {
			out = append(out, mime+"="+strings.Join(keep, ";")+";")
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return os.WriteFile(path, []byte(strings.Join(out, "\n")+"\n"), 0o644)
}

func dataHome() string {
	return envOr("XDG_DATA_HOME", filepath.Join(os.Getenv("HOME"), ".local", "share"))
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

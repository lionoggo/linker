//go:build windows

package wininstall

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// testLayout is a layout whose folders are under a temporary directory and
// whose uninstall entry goes to its own registry key, so a test never
// touches the user's real install, shortcut or uninstall entry.
func testLayout(t *testing.T) Layout {
	t.Helper()
	base := t.TempDir()
	l := NewLayout(
		filepath.Join(base, "Local"),
		filepath.Join(base, "Roaming"),
		filepath.Join(base, "User"),
		filepath.Join(base, "Roaming", "linker"),
	)
	l.UninstallKeyPath = `Software\Microsoft\Windows\CurrentVersion\Uninstall\LinkerTest-` + strings.ReplaceAll(t.Name(), "/", "-")
	l.noLogin = true
	t.Cleanup(func() {
		_ = registry.DeleteKey(registry.CURRENT_USER, l.UninstallKey())
	})
	return l
}

func writeFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestEnsureInstalledCopiesAndReconciles: running from a download moves
// the executable to the fixed install location, points the shortcut and
// the uninstall entry there, keeps the CLI shim at its stable path and
// removes stale downloaded updates (#294).
func TestEnsureInstalledCopiesAndReconciles(t *testing.T) {
	l := testLayout(t)
	src := filepath.Join(filepath.Dir(l.LocalAppData), "Downloads", "Linker_v0.3.38_windows_amd64.exe")
	writeFile(t, src, "linker-app-bytes")
	// The zip release ships the CLI beside the app.
	writeFile(t, filepath.Join(filepath.Dir(src), "linker-windows-amd64.exe"), "linker-cli-bytes")
	for _, name := range []string{"Linker_v0.3.30_windows_amd64.exe", "Linker_v0.3.37_windows_amd64.exe"} {
		writeFile(t, filepath.Join(l.UpdatesDir(), name), "old")
	}

	to, _, err := ensureInstalled(l, src)
	if err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	if !SamePath(to, l.InstallExe()) {
		t.Fatalf("relaunch to %q, want %q", to, l.InstallExe())
	}
	if got := readFile(t, l.InstallExe()); got != "linker-app-bytes" {
		t.Errorf("installed exe holds %q", got)
	}
	if _, err := os.Stat(l.StartMenuShortcut()); err != nil {
		t.Errorf("Start menu shortcut: %v", err)
	}
	if got := readFile(t, l.CLIShim()); got != "linker-cli-bytes" {
		t.Errorf("CLI shim holds %q, want the CLI from beside the app", got)
	}
	// Stale downloaded executables are gone; nothing else in the folder is.
	left, _ := os.ReadDir(l.UpdatesDir())
	if len(left) != 0 {
		t.Errorf("updates folder still holds %d file(s)", len(left))
	}
	// The uninstall entry points at the installed copy and runs
	// --uninstall.
	k, err := registry.OpenKey(registry.CURRENT_USER, l.UninstallKey(), registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("uninstall entry missing: %v", err)
	}
	defer k.Close()
	for name, want := range map[string]string{
		"DisplayName":     AppName,
		"InstallLocation": l.InstallDir(),
		"DisplayIcon":     l.InstallExe() + ",0",
		"UninstallString": `"` + l.InstallExe() + `" --uninstall`,
	} {
		got, _, err := k.GetStringValue(name)
		if err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
	if v, _, err := k.GetStringValue("DisplayVersion"); err != nil || v == "" {
		t.Errorf("DisplayVersion = %q (%v), want a version", v, err)
	}

	// Running from the install location again is a no-op: no relaunch.
	if to, _, err := ensureInstalled(l, l.InstallExe()); err != nil || to != "" {
		t.Errorf("second ensureInstalled = (%q, %v), want no relaunch", to, err)
	}
	// An existing CLI shim is left alone.
	writeFile(t, l.CLIShim(), "existing-cli")
	if err := ensureCLIShim(l, src); err != nil {
		t.Fatalf("ensureCLIShim: %v", err)
	}
	if got := readFile(t, l.CLIShim()); got != "existing-cli" {
		t.Errorf("existing CLI shim replaced with %q", got)
	}
}

// TestEnsureInstalledNeverDowngrades: a shortcut or taskbar pin that
// still starts the first download, after in-app updates, starts the newer
// installed copy as it is instead of copying the old one over it. A copy
// of the same version is left as it is too, and an older one is replaced
// as before.
func TestEnsureInstalledNeverDowngrades(t *testing.T) {
	cases := []struct {
		name, running, installed string
		wantBytes                string
		wantOlder                bool
	}{
		{"installed newer", "v0.7.10", "v0.7.17", "installed-bytes", true},
		{"same version", "v0.7.17", "v0.7.17", "installed-bytes", false},
		{"installed older", "v0.7.18", "v0.7.17", "download-bytes", false},
		{"installed unreadable", "v0.7.18", "", "download-bytes", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := testLayout(t)
			l.runningVersion = c.running
			l.readVersion = func(path string) string {
				if !SamePath(path, l.InstallExe()) {
					t.Errorf("read the version of %s, want the installed copy", path)
				}
				return c.installed
			}
			writeFile(t, l.InstallExe(), "installed-bytes")
			src := filepath.Join(filepath.Dir(l.LocalAppData), "Downloads", "Linker_v0.7.10_windows_amd64.exe")
			writeFile(t, src, "download-bytes")
			writeFile(t, filepath.Join(l.UpdatesDir(), "Linker_v0.7.9_windows_amd64.exe"), "old")

			to, older, err := ensureInstalled(l, src)
			if err != nil {
				t.Fatalf("ensureInstalled: %v", err)
			}
			if !SamePath(to, l.InstallExe()) {
				t.Errorf("start %q, want the installed copy %q", to, l.InstallExe())
			}
			if older != c.wantOlder {
				t.Errorf("older = %v, want %v", older, c.wantOlder)
			}
			if got := readFile(t, l.InstallExe()); got != c.wantBytes {
				t.Errorf("installed exe holds %q, want %q", got, c.wantBytes)
			}
			// The download stays where it is: it is the person's file.
			if got := readFile(t, src); got != "download-bytes" {
				t.Errorf("download holds %q", got)
			}
			// The installed copy is at least as new as the downloaded
			// updates in every case.
			if left, _ := os.ReadDir(l.UpdatesDir()); len(left) != 0 {
				t.Errorf("updates folder still holds %d file(s)", len(left))
			}
			// The uninstall entry carries the running version, so it is
			// written only by the copy that is installed.
			k, err := registry.OpenKey(registry.CURRENT_USER, l.UninstallKey(), registry.QUERY_VALUE)
			if err == nil {
				k.Close()
			}
			if wrote := err == nil; wrote != (c.wantBytes == "download-bytes") {
				t.Errorf("uninstall entry written = %v with the installed copy kept = %v", wrote, c.wantBytes == "installed-bytes")
			}
		})
	}
}

// TestEnsureInstalledKeepsWorkingWithoutCLI: the plain .exe download has no
// CLI beside it; no shim is invented.
func TestEnsureInstalledKeepsWorkingWithoutCLI(t *testing.T) {
	l := testLayout(t)
	src := filepath.Join(filepath.Dir(l.LocalAppData), "Downloads", "Linker_v0.3.38_windows_amd64.exe")
	writeFile(t, src, "bytes")
	if _, _, err := ensureInstalled(l, src); err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	if _, err := os.Stat(l.CLIShim()); !os.IsNotExist(err) {
		t.Errorf("CLI shim created without a CLI beside the app: %v", err)
	}
}

// TestUninstallRemovesInstall: the uninstall entry's command removes the
// shortcut, the uninstall entry, the CLI shim and the installed files,
// keeping the data folder.
func TestUninstallRemovesInstall(t *testing.T) {
	l := testLayout(t)
	src := filepath.Join(filepath.Dir(l.LocalAppData), "Downloads", "Linker_v0.3.38_windows_amd64.exe")
	writeFile(t, src, "bytes")
	writeFile(t, filepath.Join(filepath.Dir(src), "linker-windows-amd64.exe"), "cli")
	if _, _, err := ensureInstalled(l, src); err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	extra := filepath.Join(l.InstallDir(), "uninstall.tmp")
	writeFile(t, extra, "x")
	writeFile(t, filepath.Join(l.Home, "profile.yaml"), "profile")

	if err := uninstall(l, l.InstallExe(), false); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(l.StartMenuShortcut()); !os.IsNotExist(err) {
		t.Errorf("shortcut left: %v", err)
	}
	// The shim in this test is not Linker's CLI (no version resource
	// saying so): it is kept, not deleted as a user-provided file.
	if _, err := os.Stat(l.CLIShim()); err != nil {
		t.Errorf("non-Linker CLI shim removed: %v", err)
	}
	if _, err := os.Stat(extra); !os.IsNotExist(err) {
		t.Errorf("stray install file left: %v", err)
	}
	if _, err := registry.OpenKey(registry.CURRENT_USER, l.UninstallKey(), registry.QUERY_VALUE); err == nil {
		t.Error("uninstall entry left")
	}
	if _, err := os.Stat(filepath.Join(l.Home, "profile.yaml")); err != nil {
		t.Errorf("data folder touched: %v", err)
	}
}

// TestUninstallMovesSelfAside: the running Linker.exe cannot be deleted,
// so it goes to the temporary folder with no helper program started, the
// install folder goes, and the next install deletes the moved file.
func TestUninstallMovesSelfAside(t *testing.T) {
	l := testLayout(t)
	l.tempDir = t.TempDir()
	src := filepath.Join(filepath.Dir(l.LocalAppData), "Downloads", "Linker_v0.3.38_windows_amd64.exe")
	writeFile(t, src, "bytes")
	if _, _, err := ensureInstalled(l, src); err != nil {
		t.Fatalf("ensureInstalled: %v", err)
	}
	if err := uninstall(l, l.InstallExe(), true); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if _, err := os.Stat(l.InstallDir()); !os.IsNotExist(err) {
		t.Errorf("install folder left: %v", err)
	}
	moved, _ := filepath.Glob(filepath.Join(l.tempDir, removedPrefix+"*.exe"))
	if len(moved) != 1 || readFile(t, moved[0]) != "bytes" {
		t.Fatalf("moved aside: %v", moved)
	}
	if _, _, err := ensureInstalled(l, src); err != nil {
		t.Fatalf("ensureInstalled again: %v", err)
	}
	if _, err := os.Stat(moved[0]); !os.IsNotExist(err) {
		t.Errorf("uninstalled exe not removed on the next install: %v", err)
	}
}

// longPath is path with every short (8.3) name expanded.
func longPath(t *testing.T, path string) string {
	t.Helper()
	p, err := windows.UTF16FromString(path)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_PATH*4)
	n, err := windows.GetLongPathName(&p[0], &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		t.Fatalf("GetLongPathName(%s): %v", path, err)
	}
	return windows.UTF16ToString(buf[:n])
}

// TestWriteShortcut: the shortcut is a real .lnk that starts the target
// in the install folder with its icon, written without a script host.
func TestWriteShortcut(t *testing.T) {
	l := testLayout(t)
	writeFile(t, l.InstallExe(), "bytes")
	if err := writeShortcut(l.StartMenuShortcut(), l.InstallExe(), l.InstallDir()); err != nil {
		t.Fatalf("writeShortcut: %v", err)
	}
	got, err := readShortcut(l.StartMenuShortcut())
	if err != nil {
		t.Fatalf("readShortcut: %v", err)
	}
	want := shortcutInfo{Target: l.InstallExe(), WorkDir: l.InstallDir(), Description: AppName, Icon: l.InstallExe(), IconIndex: 0}
	// The shell may store the long form of a short (8.3) path such as
	// C:\Users\RUNNER~1, so compare long forms.
	same := func(a, b string) bool { return SamePath(longPath(t, a), longPath(t, b)) }
	if !same(got.Target, want.Target) || !same(got.WorkDir, want.WorkDir) ||
		got.Description != want.Description || !same(got.Icon, want.Icon) || got.IconIndex != 0 {
		t.Fatalf("shortcut = %+v, want %+v", got, want)
	}
	// Writing it again (every start reconciles it) replaces it in place.
	if err := writeShortcut(l.StartMenuShortcut(), l.InstallExe(), l.InstallDir()); err != nil {
		t.Fatalf("writeShortcut again: %v", err)
	}
}

// TestDisableProxyIfLinkers: the uninstaller turns the system proxy off
// only when it still points at Linker; another program's proxy is left
// alone (#287, #294).
func TestDisableProxyIfLinkers(t *testing.T) {
	cases := []struct {
		name     string
		st       sysproxy.Status
		listen   string
		disabled bool
	}{
		{"points at Linker", sysproxy.Status{Enabled: true, Server: "127.0.0.1:7890"}, "127.0.0.1:7890", true},
		{"localhost alias", sysproxy.Status{Enabled: true, Server: "localhost:7890"}, "127.0.0.1:7890", true},
		{"other program's", sysproxy.Status{Enabled: true, Server: "127.0.0.1:8080"}, "127.0.0.1:7890", false},
		{"already off", sysproxy.Status{Enabled: false, Server: "127.0.0.1:7890"}, "127.0.0.1:7890", false},
		{"no listen", sysproxy.Status{Enabled: true, Server: "127.0.0.1:7890"}, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			disabled := false
			off, err := disableProxyIfLinkers(
				func() (sysproxy.Status, error) { return c.st, nil },
				func() error { disabled = true; return nil },
				c.listen)
			if err != nil {
				t.Fatalf("disableProxyIfLinkers: %v", err)
			}
			if off != c.disabled || disabled != c.disabled {
				t.Errorf("off=%v disabled=%v, want %v", off, disabled, c.disabled)
			}
		})
	}
}

// TestRemoveLoginItemIfOurs: the login item Linker set up is removed on
// uninstall; one pointing at another program is left alone.
func TestRemoveLoginItemIfOurs(t *testing.T) {
	old := autostart.Label
	autostart.Label = "dev.linker.app.test-" + strconv.Itoa(os.Getpid())
	t.Cleanup(func() {
		_ = autostart.Set(false, "", false)
		autostart.Label = old
	})
	l := testLayout(t)
	writeFile(t, l.InstallExe(), "bytes")
	// Ours: starts the installed Linker (hidden), removed.
	if err := autostart.Set(true, l.InstallExe(), true); err != nil {
		t.Fatalf("set login item: %v", err)
	}
	removed, err := RemoveLoginItemIfOurs(l, filepath.Join(t.TempDir(), "elsewhere.exe"))
	if err != nil || !removed {
		t.Fatalf("RemoveLoginItemIfOurs = (%v, %v), want removed", removed, err)
	}
	if on, _ := autostart.Enabled(); on {
		t.Error("login item still enabled after removal")
	}
	// Another program's: kept.
	other := filepath.Join(t.TempDir(), "other.exe")
	if err := autostart.Set(true, other, false); err != nil {
		t.Fatalf("set other login item: %v", err)
	}
	removed, err = RemoveLoginItemIfOurs(l, l.InstallExe())
	if err != nil || removed {
		t.Fatalf("RemoveLoginItemIfOurs(other) = (%v, %v), want kept", removed, err)
	}
	if on, _ := autostart.Enabled(); !on {
		t.Error("another program's login item removed")
	}
}

// TestRemoveCLIShimIfOurs: a CLI shim that is not Linker's CLI is kept.
func TestRemoveCLIShimIfOurs(t *testing.T) {
	l := testLayout(t)
	if removed, err := RemoveCLIShimIfOurs(l); err != nil || removed {
		t.Fatalf("missing shim: (%v, %v), want (false, nil)", removed, err)
	}
	writeFile(t, l.CLIShim(), "the person's own linker.exe")
	if CLIShimIsLinkers(l.CLIShim()) {
		t.Fatal("a text file taken for Linker's CLI")
	}
	removed, err := RemoveCLIShimIfOurs(l)
	if err != nil || removed {
		t.Fatalf("RemoveCLIShimIfOurs = (%v, %v), want the user's file kept", removed, err)
	}
	if _, err := os.Stat(l.CLIShim()); err != nil {
		t.Errorf("user's CLI shim deleted: %v", err)
	}
}

// TestFileVersionStringReadsSystemBinary checks the version-resource
// reader on a binary Windows ships: its description is not empty, and it
// is not mistaken for Linker's CLI.
func TestFileVersionStringReadsSystemBinary(t *testing.T) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	p := filepath.Join(root, "System32", "notepad.exe")
	if _, err := os.Stat(p); err != nil {
		t.Skip("no notepad.exe")
	}
	desc, err := fileVersionString(p, "FileDescription")
	if err != nil || desc == "" {
		t.Fatalf("fileVersionString(notepad) = %q, %v", desc, err)
	}
	if CLIShimIsLinkers(p) {
		t.Error("notepad.exe taken for Linker's CLI")
	}
}

// Package wininstall gives the Windows desktop app a fixed installation:
// Linker.exe under %LOCALAPPDATA%\Programs\Linker, a Start menu shortcut,
// an uninstall entry and in-place updates that clean up downloaded
// executables in %APPDATA%\linker\updates (#294). The paths and the pure
// parts live here so they can be tested on every system; the writing lives
// in install_windows.go.
package wininstall

import (
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/chenhg5/linker/internal/update"
)

// AppName is the installed program's name: the install folder, the Start
// menu shortcut and the uninstall entry use it.
const AppName = "Linker"

// ExeName is the installed executable's name. It never carries a version,
// so shortcuts, the login item and other programs can point at it and keep
// working across updates.
const ExeName = "Linker.exe"

// Layout is where the Windows app lives. The folders are inputs (the
// Windows known folders and the user's home) so tests can supply their
// own.
type Layout struct {
	LocalAppData string // %LOCALAPPDATA%
	AppData      string // %APPDATA%
	UserHome     string // the user's home (%USERPROFILE%)
	Home         string // Linker's data folder (%APPDATA%\linker, or --home)

	// UninstallKeyPath is the HKCU key of the uninstall entry; empty means
	// the usual one for AppName.
	UninstallKeyPath string

	// noLogin keeps tests from touching the user's login item.
	noLogin bool
	// tempDir, when set, stands in for the system's temporary folder.
	tempDir string
	// runningVersion, when set, stands in for this build's version.
	runningVersion string
	// readVersion, when set, stands in for reading the installed
	// Linker.exe's version from its version resource.
	readVersion func(path string) string
}

// DefaultLayout is the layout of the user running the app, whose data
// folder is home.
func DefaultLayout(home string) Layout {
	return NewLayout(getenv("LOCALAPPDATA"), getenv("APPDATA"), userHomeDir(), home)
}

// NewLayout builds a layout from its folders.
func NewLayout(localAppData, appData, userHome, home string) Layout {
	return Layout{LocalAppData: localAppData, AppData: appData, UserHome: userHome, Home: home}
}

func getenv(key string) string { return os.Getenv(key) }

func userHomeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// Valid reports whether the layout has the folders the install needs.
func (l Layout) Valid() bool {
	return l.LocalAppData != "" && l.AppData != "" && l.UserHome != "" && l.Home != ""
}

// InstallDir is the fixed installation folder:
// %LOCALAPPDATA%\Programs\Linker.
func (l Layout) InstallDir() string {
	return filepath.Join(l.LocalAppData, "Programs", AppName)
}

// InstallExe is the installed executable: %LOCALAPPDATA%\Programs\Linker\Linker.exe.
func (l Layout) InstallExe() string {
	return filepath.Join(l.InstallDir(), ExeName)
}

// UpdatesDir is where the daemon downloads release executables before
// installing them: <home>\updates.
func (l Layout) UpdatesDir() string {
	return filepath.Join(l.Home, "updates")
}

// StartMenuShortcut is the Start menu entry:
// %APPDATA%\Microsoft\Windows\Start Menu\Programs\Linker.lnk.
func (l Layout) StartMenuShortcut() string {
	return filepath.Join(l.AppData, "Microsoft", "Windows", "Start Menu", "Programs", AppName+".lnk")
}

// UninstallKey is the HKCU key Windows' "Apps & features" reads Linker's
// uninstall entry from.
func (l Layout) UninstallKey() string {
	if l.UninstallKeyPath != "" {
		return l.UninstallKeyPath
	}
	return `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + AppName
}

// CLIShim is where tools and agents look for the `linker` CLI on Windows
// (internal/daemon.linkerCLI looks there too): ~/.local/bin/linker.exe.
// The path stays the same whatever version or install folder the app is
// at.
func (l Layout) CLIShim() string {
	return filepath.Join(l.UserHome, ".local", "bin", "linker.exe")
}

// installStep is what a Linker started from outside the install folder
// (a download, a pinned old copy) does with the installed Linker.exe.
type installStep int

const (
	// stepCopy copies this executable over the installed one: there is
	// none yet, it is older, or its version cannot be read.
	stepCopy installStep = iota
	// stepSame starts the installed copy as it is: it is this version.
	stepSame
	// stepNewer starts the installed copy as it is: it is newer than this
	// executable, which must never downgrade it (an old download that a
	// shortcut or taskbar pin still starts, after in-app updates).
	stepNewer
)

// chooseInstallStep decides from this build's version (running) and the
// installed copy's ("" when there is none or it has no readable version
// resource) whether to copy this executable over it. Every installed
// Linker since the fixed install (#294) carries its version resource, so
// an unreadable one is not Linker's install and is replaced, as before.
// The files' times say nothing: the copy is written at install time, so
// it always looks newer than the download it came from. Builds without a
// release version (development builds) copy as before, unless the
// version strings are equal.
func chooseInstallStep(running, installed string) installStep {
	switch {
	case installed == "":
		return stepCopy
	case running == installed:
		return stepSame
	case update.Newer(running, installed):
		return stepNewer
	}
	return stepCopy
}

// SamePath reports whether a and b name the same file: on Windows paths
// compare without case, since the file system does.
func SamePath(a, b string) bool {
	return samePath(a, b, runtime.GOOS == "windows")
}

// samePath is SamePath with case sensitivity chosen by the caller.
func samePath(a, b string, fold bool) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if fold {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// OnWindows reports whether this build runs on Windows. The writing side of
// the install only exists there.
func OnWindows() bool { return runtime.GOOS == "windows" }

// containsArg reports whether the argument list contains arg.
func containsArg(args []string, arg string) bool {
	for _, a := range args {
		if a == arg {
			return true
		}
	}
	return false
}

// IsUninstallArgs reports whether the command line asks the app to remove
// its installation (`Linker.exe --uninstall`, what the uninstall entry
// runs).
func IsUninstallArgs(args []string) bool { return containsArg(args, "--uninstall") }

// ProxyPointsAtListen reports whether an OS proxy server ("host:port")
// points at Linker's listen address. Only a proxy pointing at Linker is
// Linker's to turn off when uninstalling: another program's proxy is left
// alone (#287, #294). 127.0.0.1, localhost and ::1 are the same loopback
// host, and an unspecified listen host (0.0.0.0, ::) means loopback.
func ProxyPointsAtListen(server, listen string) bool {
	sh, sp, err := net.SplitHostPort(strings.TrimSpace(server))
	if err != nil {
		return false
	}
	lh, lp, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil || sp == "" || sp != lp {
		return false
	}
	loop := func(h string) bool { return h == "127.0.0.1" || h == "localhost" || h == "::1" }
	if loop(sh) {
		return loop(lh) || lh == "" || lh == "0.0.0.0" || lh == "::"
	}
	return sh == lh
}

// parseRunCommand reads a Windows Run registry value (the login item):
// the executable it starts and whether it passes autostart.HiddenArg.
// The executable is quoted when its path has spaces; unquoted, the first
// token is the executable.
func parseRunCommand(cmd string) (exe string, hidden bool, ok bool) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return "", false, false
	}
	var rest string
	if strings.HasPrefix(cmd, `"`) {
		i := strings.Index(cmd[1:], `"`)
		if i < 0 {
			return "", false, false
		}
		exe, rest = cmd[1:1+i], cmd[2+i:]
	} else if i := strings.IndexAny(cmd, " \t"); i >= 0 {
		exe, rest = cmd[:i], cmd[i:]
	} else {
		exe = cmd
	}
	if exe == "" {
		return "", false, false
	}
	for _, a := range strings.Fields(rest) {
		if a == hiddenArg {
			hidden = true
		}
	}
	return exe, hidden, true
}

// hiddenArg is autostart.HiddenArg, kept here so parsing a Run value can
// be tested without the autostart package.
const hiddenArg = "--hidden"

// cliVersionNameIsLinkers decides from the three version-resource strings
// whether a file is Linker's `linker` CLI: ProductName "Linker",
// FileDescription "Linker CLI", OriginalFilename "linker.exe". The app
// has the same ProductName but FileDescription "Linker", and another
// program's file has its own.
func cliVersionNameIsLinkers(product, desc, original string) bool {
	return product == "Linker" && desc == "Linker CLI" && strings.EqualFold(original, "linker.exe")
}

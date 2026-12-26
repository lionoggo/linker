package wininstall

import (
	"path/filepath"
	"testing"
)

func TestLayoutPaths(t *testing.T) {
	l := NewLayout("/local", "/roaming", "/home/u", "/roaming/linker")
	checks := []struct{ name, got, want string }{
		{"install dir", l.InstallDir(), filepath.Join("/local", "Programs", "Linker")},
		{"install exe", l.InstallExe(), filepath.Join("/local", "Programs", "Linker", "Linker.exe")},
		{"updates dir", l.UpdatesDir(), filepath.Join("/roaming/linker", "updates")},
		{"shortcut", l.StartMenuShortcut(), filepath.Join("/roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Linker.lnk")},
		{"uninstall key", l.UninstallKey(), `Software\Microsoft\Windows\CurrentVersion\Uninstall\Linker`},
		{"cli shim", l.CLIShim(), filepath.Join("/home/u", ".local", "bin", "linker.exe")},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if !l.Valid() {
		t.Error("Valid = false for a full layout")
	}
	if (Layout{LocalAppData: "/local"}).Valid() {
		t.Error("Valid = true with missing folders")
	}
}

func TestLayoutUninstallKeyOverride(t *testing.T) {
	l := NewLayout("/l", "/r", "/h", "/d")
	l.UninstallKeyPath = `Software\Test\LinkerTest`
	if got := l.UninstallKey(); got != l.UninstallKeyPath {
		t.Errorf("UninstallKey = %q, want the override", got)
	}
}

func TestSamePath(t *testing.T) {
	if !samePath(`C:\Users\Me\AppData\Local\Programs\Linker\Linker.exe`, `c:\users\me\appdata\local\programs\linker\LINKER.EXE`, true) {
		t.Error("windows paths differing only in case should match")
	}
	if samePath(`C:\a\Linker.exe`, `C:\b\Linker.exe`, true) {
		t.Error("different folders matched")
	}
	if samePath(`/opt/a/Linker`, `/opt/a/linker`, false) {
		t.Error("case-sensitive paths matched")
	}
	if !samePath(`/opt/a/./Linker`, `/opt/a/Linker`, false) {
		t.Error("uncleaned path did not match")
	}
}

func TestIsUninstallArgs(t *testing.T) {
	if !IsUninstallArgs([]string{"--uninstall"}) {
		t.Error("--uninstall not recognised")
	}
	if IsUninstallArgs(nil) || IsUninstallArgs([]string{"--uninstall-helper"}) || IsUninstallArgs([]string{"--home"}) {
		t.Error("unrelated arguments taken for --uninstall")
	}
	if !IsUninstallArgs([]string{"--home", "x", "--uninstall"}) {
		t.Error("--uninstall beside other arguments not recognised")
	}
}

func TestProxyPointsAtListen(t *testing.T) {
	yes := [][2]string{
		{"127.0.0.1:7890", "127.0.0.1:7890"},
		{"localhost:7890", "127.0.0.1:7890"},
		{"127.0.0.1:7890", "localhost:7890"},
		{"[::1]:7890", "127.0.0.1:7890"},
		{"127.0.0.1:7890", "0.0.0.0:7890"},
		{"127.0.0.1:7890", ":7890"},
		{"10.0.0.5:7890", "10.0.0.5:7890"},
	}
	for _, c := range yes {
		if !ProxyPointsAtListen(c[0], c[1]) {
			t.Errorf("ProxyPointsAtListen(%q, %q) = false, want true", c[0], c[1])
		}
	}
	no := [][2]string{
		{"127.0.0.1:7891", "127.0.0.1:7890"}, // another port
		{"127.0.0.1:8080", "127.0.0.1:7890"}, // another program's proxy
		{"10.0.0.9:7890", "127.0.0.1:7890"},  // another host
		{"", "127.0.0.1:7890"},
		{"proxy.example:7890", "127.0.0.1:7890"},
		{"127.0.0.1", "127.0.0.1:7890"},
		{"127.0.0.1:7890", ""},
	}
	for _, c := range no {
		if ProxyPointsAtListen(c[0], c[1]) {
			t.Errorf("ProxyPointsAtListen(%q, %q) = true, want false", c[0], c[1])
		}
	}
}

func TestParseRunCommand(t *testing.T) {
	cases := []struct {
		cmd    string
		exe    string
		hidden bool
		ok     bool
	}{
		{`"C:\Users\Me\AppData\Local\Programs\Linker\Linker.exe"`, `C:\Users\Me\AppData\Local\Programs\Linker\Linker.exe`, false, true},
		{`"C:\Users\Me\AppData\Local\Programs\Linker\Linker.exe" --hidden`, `C:\Users\Me\AppData\Local\Programs\Linker\Linker.exe`, true, true},
		{`C:\Tools\Linker.exe --hidden`, `C:\Tools\Linker.exe`, true, true},
		{`C:\Tools\Linker.exe`, `C:\Tools\Linker.exe`, false, true},
		{`"C:\Program Files\Linker\Linker.exe" --hidden `, `C:\Program Files\Linker\Linker.exe`, true, true},
		{``, "", false, false},
		{`"unterminated`, "", false, false},
	}
	for _, c := range cases {
		exe, hidden, ok := parseRunCommand(c.cmd)
		if exe != c.exe || hidden != c.hidden || ok != c.ok {
			t.Errorf("parseRunCommand(%q) = (%q, %v, %v), want (%q, %v, %v)", c.cmd, exe, hidden, ok, c.exe, c.hidden, c.ok)
		}
	}
}

func TestCLIVersionIsLinkers(t *testing.T) {
	if !cliVersionNameIsLinkers("Linker", "Linker CLI", "linker.exe") {
		t.Error("the CLI's own version strings not recognised")
	}
	for _, c := range [][3]string{
		{"Linker", "Linker", "Linker.exe"},    // the app, not the CLI
		{"Other", "Linker CLI", "linker.exe"}, // another product
		{"Linker", "Linker CLI", "other.exe"}, // not Linker's CLI name
		{"", "", ""},
	} {
		if cliVersionNameIsLinkers(c[0], c[1], c[2]) {
			t.Errorf("cliVersionNameIsLinkers(%q, %q, %q) = true, want false", c[0], c[1], c[2])
		}
	}
}

// TestChooseInstallStep: an executable started from outside the install
// folder never replaces a newer installed copy (an old download that a
// taskbar pin still starts), and replaces an older one as before.
func TestChooseInstallStep(t *testing.T) {
	cases := []struct {
		running, installed string
		want               installStep
	}{
		{"v0.7.18", "", stepCopy},               // not installed yet, or no version resource
		{"v0.7.18", "v0.7.17", stepCopy},        // installed copy is older
		{"v0.7.18", "v0.6.40", stepCopy},        // much older
		{"v0.7.18", "v0.7.18", stepSame},        // same version: start it as it is
		{"v0.7.17", "v0.7.18", stepNewer},       // installed copy is newer: never downgrade
		{"v0.6.9", "v0.7.0", stepNewer},         // newer by minor
		{"v0.7.18-rc.1", "v0.7.18", stepNewer},  // a test build before the installed release
		{"v0.7.18", "v0.7.18-rc.1", stepCopy},   // the release replaces its test build
		{"v0.7.18-2-gabc", "v0.7.18", stepCopy}, // a build after the release replaces it
		{"dev", "v0.7.18", stepCopy},            // development build: as before
		{"v0.7.18", "dev", stepCopy},            // installed development build
		{"v0.7.18-2-gabc", "v0.7.18-2-gabc", stepSame},
	}
	for _, c := range cases {
		if got := chooseInstallStep(c.running, c.installed); got != c.want {
			t.Errorf("chooseInstallStep(%q, %q) = %d, want %d", c.running, c.installed, got, c.want)
		}
	}
}

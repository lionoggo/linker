//go:build windows

package wininstall

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/chenhg5/linker/internal/autostart"
	"github.com/chenhg5/linker/internal/sysproxy"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// EnsureInstalled gives the running Linker a fixed installation (#294):
// the executable is copied to %LOCALAPPDATA%\Programs\Linker\Linker.exe
// when it runs from anywhere else (a downloaded file, an old update in
// %APPDATA%\linker\updates), the Start menu shortcut and the uninstall
// entry point at the installed copy, the `linker` CLI shim stays at its
// stable path, and old downloaded update executables are removed.
//
// It returns the path of the installed executable to start when this
// process runs from somewhere else: the caller starts it (with the same
// arguments) and quits, so the installed copy takes over. When it already
// runs from the install location the returned path is empty.
//
// An installed copy that is newer than this executable is never replaced
// with it: a shortcut or taskbar pin may still start the download Linker
// was first installed from, long after in-app updates. Then (and when it
// is the same version) the installed copy is started as it is, and older
// reports that this executable is older than it, so the caller can tell
// the person once that the shortcut they opened starts an old copy.
//
// Only a failure to copy is returned as an error. The shortcut, the
// uninstall entry and the cleanup are best effort: none of them may keep
// Linker from starting.
func EnsureInstalled(exe, home string) (to string, older bool, err error) {
	return ensureInstalled(DefaultLayout(home), exe)
}

func ensureInstalled(l Layout, exe string) (string, bool, error) {
	if !l.Valid() || exe == "" {
		return "", false, nil
	}
	if err := os.MkdirAll(l.InstallDir(), 0o755); err != nil {
		return "", false, fmt.Errorf("create install folder: %w", err)
	}
	removeUninstalled(l)
	installed := l.InstallExe()
	migrating := !SamePath(exe, installed)
	step := stepCopy
	if migrating {
		running, have := l.versions(installed)
		step = chooseInstallStep(running, have)
		if step == stepCopy {
			if err := copyFile(exe, installed); err != nil {
				return "", false, fmt.Errorf("copy Linker to %s: %w", installed, err)
			}
		} else {
			log.Printf("install: %s is %s and the installed copy is %s: starting the installed copy as it is", exe, running, have)
		}
		// The login item names the executable: point it at the fixed
		// path, keeping whether it starts hidden.
		if on, _ := autostart.Enabled(); on && !l.noLogin {
			if err := autostart.Set(true, installed, loginHidden()); err != nil {
				log.Printf("install: login item: %v", err)
			}
		}
	}
	// The uninstall entry carries this build's version: when the installed
	// copy was kept, it writes its own entries once it starts.
	if step == stepCopy {
		if err := writeShortcut(l.StartMenuShortcut(), installed, l.InstallDir()); err != nil {
			log.Printf("install: Start menu shortcut: %v", err)
		}
		if err := writeUninstallEntry(l); err != nil {
			log.Printf("install: uninstall entry: %v", err)
		}
	}
	if err := ensureCLIShim(l, exe); err != nil {
		log.Printf("install: linker CLI shim: %v", err)
	}
	if migrating {
		// The installed executable is at least as new as the downloaded
		// ones; only now are they certainly stale.
		if removed := update.PruneUpdates(l.UpdatesDir(), ""); len(removed) > 0 {
			log.Printf("install: removed %d old update file(s) from %s", len(removed), l.UpdatesDir())
		}
		return installed, step == stepNewer, nil
	}
	return "", false, nil
}

// versions returns this build's version and the installed Linker.exe's,
// read from its version resource without running it ("" when there is no
// file or no readable version).
func (l Layout) versions(installed string) (running, have string) {
	running = version.Version
	if l.runningVersion != "" {
		running = l.runningVersion
	}
	if _, err := os.Stat(installed); err != nil {
		return running, ""
	}
	if l.readVersion != nil {
		return running, l.readVersion(installed)
	}
	have, err := fileVersionString(installed, "ProductVersion")
	if err != nil {
		return running, ""
	}
	return running, strings.TrimSpace(have)
}

// Uninstall removes the installation (#294): the Start menu shortcut, the
// uninstall entry, the CLI shim and the installed files, and finally the
// running executable itself once this process has exited. Linker's data
// folder (profile, subscriptions, logs) is left alone.
func Uninstall(exe, home string) error {
	return uninstall(DefaultLayout(home), exe, true)
}

func uninstall(l Layout, exe string, removeSelf bool) error {
	var errs []error
	if l.Valid() {
		// The login item this Linker set up goes with it.
		if _, err := RemoveLoginItemIfOurs(l, exe); err != nil {
			errs = append(errs, fmt.Errorf("login item: %w", err))
		}
		if err := os.Remove(l.StartMenuShortcut()); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("shortcut: %w", err))
		}
		if err := removeUninstallEntry(l); err != nil {
			errs = append(errs, fmt.Errorf("uninstall entry: %w", err))
		}
		// Only Linker's own CLI shim is removed; a file the person put
		// there themselves is kept.
		if _, err := RemoveCLIShimIfOurs(l); err != nil {
			errs = append(errs, fmt.Errorf("CLI shim: %w", err))
		}
		// Everything in the install folder except the running executable.
		if entries, err := os.ReadDir(l.InstallDir()); err == nil {
			for _, e := range entries {
				p := filepath.Join(l.InstallDir(), e.Name())
				if SamePath(p, exe) {
					continue
				}
				if err := os.RemoveAll(p); err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", p, err))
				}
			}
			if removeSelf && SamePath(exe, l.InstallExe()) {
				if err := moveSelfAside(l, exe); err != nil {
					log.Printf("uninstall: move %s aside: %v", exe, err)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// DisableProxyIfLinkers turns the Windows system proxy off when it still
// points at Linker (listen, host:port): the uninstaller only cleans up
// what Linker set up, and another program's proxy is left alone (#287,
// #294). It returns whether it turned the proxy off.
func DisableProxyIfLinkers(listen string) (bool, error) {
	return disableProxyIfLinkers(sysproxy.Get, sysproxy.Disable, listen)
}

// disableProxyIfLinkers is DisableProxyIfLinkers with the system proxy
// reading and writing supplied, so it can be tested without touching the
// user's settings.
func disableProxyIfLinkers(get func() (sysproxy.Status, error), disable func() error, listen string) (bool, error) {
	if listen == "" {
		return false, nil
	}
	st, err := get()
	if err != nil {
		return false, err
	}
	if !st.Enabled || !ProxyPointsAtListen(st.Server, listen) {
		return false, nil
	}
	if err := disable(); err != nil {
		return false, err
	}
	return true, nil
}

// loginEntryTarget reads Linker's login item (the Run value) and returns
// the executable it starts and whether it starts hidden. ok is false
// when there is no entry.
func loginEntryTarget() (exe string, hidden, ok bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		return "", false, false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(autostart.Label)
	if err != nil {
		return "", false, false
	}
	return parseRunCommand(v)
}

// RemoveLoginItemIfOurs removes Linker's login item when it starts this
// Linker (exe) or the installed Linker.exe. Someone else's program in
// Linker's value, or a login item of another app, is left alone.
func RemoveLoginItemIfOurs(l Layout, exe string) (bool, error) {
	target, _, ok := loginEntryTarget()
	if !ok {
		return false, nil
	}
	if !SamePath(target, exe) && !(l.Valid() && SamePath(target, l.InstallExe())) {
		return false, nil
	}
	if err := autostart.Set(false, exe, false); err != nil {
		return true, err
	}
	return true, nil
}

// CLIShimIsLinkers reports whether the file at path is Linker's `linker`
// CLI, by its embedded version resource (not by its name). A file without
// version information, or one that is not Linker's CLI, is not ours to
// delete.
func CLIShimIsLinkers(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	product, err := fileVersionString(path, "ProductName")
	if err != nil {
		return false
	}
	desc, err := fileVersionString(path, "FileDescription")
	if err != nil {
		return false
	}
	original, err := fileVersionString(path, "OriginalFilename")
	if err != nil {
		return false
	}
	return cliVersionNameIsLinkers(product, desc, original)
}

// RemoveCLIShimIfOurs removes ~/.local/bin/linker.exe only when it is
// Linker's CLI (CLIShimIsLinkers); a shim the person made or another
// program's file stays.
func RemoveCLIShimIfOurs(l Layout) (bool, error) {
	shim := l.CLIShim()
	if !l.Valid() {
		return false, nil
	}
	if _, err := os.Stat(shim); err != nil {
		return false, nil
	}
	if !CLIShimIsLinkers(shim) {
		return false, nil
	}
	if err := os.Remove(shim); err != nil {
		return true, err
	}
	return true, nil
}

var (
	versionDLL                  = windows.NewLazySystemDLL("version.dll")
	procGetFileVersionInfoSizeW = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfoW     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValueW          = versionDLL.NewProc("VerQueryValueW")
)

// fileVersionString reads one string from a PE file's version resource
// (for example FileDescription).
func fileVersionString(path, key string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	var ignored uint32
	size, _, callErr := procGetFileVersionInfoSizeW.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&ignored)))
	if size == 0 {
		if callErr != syscall.Errno(0) {
			return "", callErr
		}
		return "", errors.New("no version information")
	}
	buf := make([]byte, size)
	ok, _, callErr := procGetFileVersionInfoW.Call(uintptr(unsafe.Pointer(p)), 0, size, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return "", callErr
	}
	// The version resource holds one string table per language and code
	// page; the translation table lists them.
	trans, _, err := queryVersion(buf, `\VarFileInfo\Translation`)
	if err != nil || len(trans) < 4 {
		return "", errors.New("no version translation table")
	}
	for i := 0; i+4 <= len(trans); i += 4 {
		lang := uint16(trans[i]) | uint16(trans[i+1])<<8
		cp := uint16(trans[i+2]) | uint16(trans[i+3])<<8
		sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, lang, cp, key)
		b, _, err := queryVersion(buf, sub)
		if err != nil || len(b) < 2 {
			continue
		}
		u := make([]uint16, 0, len(b)/2)
		for j := 0; j+1 < len(b); j += 2 {
			c := uint16(b[j]) | uint16(b[j+1])<<8
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		return windows.UTF16ToString(u), nil
	}
	return "", fmt.Errorf("version resource has no %s", key)
}

// queryVersion returns the bytes VerQueryValue points at inside a loaded
// version resource.
func queryVersion(buf []byte, sub string) ([]byte, uint32, error) {
	sp, err := windows.UTF16PtrFromString(sub)
	if err != nil {
		return nil, 0, err
	}
	var ptr unsafe.Pointer
	var n uint32
	ok, _, callErr := procVerQueryValueW.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(sp)), uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&n)))
	if ok == 0 || ptr == nil {
		return nil, 0, callErr
	}
	return unsafe.Slice((*byte)(ptr), n), n, nil
}

// removedPrefix starts the name an uninstalled Linker.exe is moved to.
const removedPrefix = "Linker-uninstalled-"

// temp is the folder an uninstalled Linker.exe is moved to.
func (l Layout) temp() string {
	if l.tempDir != "" {
		return l.tempDir
	}
	return os.TempDir()
}

// moveSelfAside takes the running executable out of the install folder,
// into the temporary folder, and removes the folder then left empty. A
// running image cannot be deleted, but it can be renamed; Windows' cleanup
// of temporary files, or the next install (removeUninstalled), deletes it.
// No helper program (cmd.exe /c del) is started for it: security software
// blocks programs that start hidden shells (V2EX #318).
func moveSelfAside(l Layout, exe string) error {
	dst := filepath.Join(l.temp(), fmt.Sprintf("%s%d.exe", removedPrefix, os.Getpid()))
	_ = os.Remove(dst)
	if err := os.Rename(exe, dst); err != nil {
		return err
	}
	_ = os.Remove(l.InstallDir()) // only when empty
	return nil
}

// removeUninstalled deletes executables moveSelfAside left behind.
func removeUninstalled(l Layout) {
	old, _ := filepath.Glob(filepath.Join(l.temp(), removedPrefix+"*.exe"))
	for _, f := range old {
		_ = os.Remove(f)
	}
}

// copyFile copies src over dst through a temporary file in dst's folder,
// so a half-written Linker.exe can never replace a good one. An existing
// dst that is running cannot be replaced; that is an error for the caller
// to report (the installed copy will be refreshed on a later start).
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// ensureCLIShim keeps the `linker` CLI at ~/.local/bin/linker.exe. That
// path is where tools and agents look for it; the app does not move it.
// When an existing release came with the CLI beside the app (the zip has
// linker-windows-amd64.exe), a copy is put there if the path is still
// empty. An existing file is never replaced.
func ensureCLIShim(l Layout, exe string) error {
	shim := l.CLIShim()
	if _, err := os.Stat(shim); err == nil {
		return nil
	}
	dir := filepath.Dir(exe)
	for _, name := range []string{"linker.exe", "linker-windows-amd64.exe"} {
		cand := filepath.Join(dir, name)
		if SamePath(cand, exe) {
			continue
		}
		if fi, err := os.Stat(cand); err != nil || fi.IsDir() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(shim), 0o755); err != nil {
			return err
		}
		return copyFile(cand, shim)
	}
	return nil
}

// loginHidden reports whether the login item currently starts Linker
// hidden (with autostart.HiddenArg).
func loginHidden() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(autostart.Label)
	if err != nil {
		return false
	}
	return containsArg(strings.Fields(v), autostart.HiddenArg)
}

// writeUninstallEntry writes Linker's entry under
// HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall so Windows'
// "Apps & features" (and Start menu search) list it with an Uninstall
// button that runs `Linker.exe --uninstall`.
func writeUninstallEntry(l Layout) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, l.UninstallKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	exe := l.InstallExe()
	values := []struct{ name, value string }{
		{"DisplayName", AppName},
		{"DisplayVersion", version.Version},
		{"Publisher", AppName},
		{"InstallLocation", l.InstallDir()},
		{"DisplayIcon", exe + ",0"},
		{"UninstallString", `"` + exe + `" --uninstall`},
		{"QuietUninstallString", `"` + exe + `" --uninstall`},
	}
	for _, v := range values {
		if err := k.SetStringValue(v.name, v.value); err != nil {
			return err
		}
	}
	if err := k.SetDWordValue("NoModify", 1); err != nil {
		return err
	}
	if err := k.SetDWordValue("NoRepair", 1); err != nil {
		return err
	}
	if fi, err := os.Stat(exe); err == nil {
		kb := uint32(fi.Size() / 1024)
		if kb == 0 {
			kb = 1
		}
		_ = k.SetDWordValue("EstimatedSize", kb)
	}
	return nil
}

func removeUninstallEntry(l Layout) error {
	err := registry.DeleteKey(registry.CURRENT_USER, l.UninstallKey())
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

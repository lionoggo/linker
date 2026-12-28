//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/chenhg5/linker/internal/appblock"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/elevation"
	"golang.org/x/sys/windows"
)

// Block when Linker is off (docs/app-block.md). Windows keeps the filters
// itself; changing them needs administrator rights. In enhanced mode the
// app runs elevated and changes them directly; otherwise each change asks
// UAC for a short elevated copy of this executable that sets them
// (--app-block-apply) and exits.

const appBlockApplyArg = "--app-block-apply"

// Exit codes of the elevated copy.
const (
	appBlockExitOK      = 0
	appBlockExitFailed  = 1
	appBlockExitBadFile = 3
)

func appBlockFlavor() appblock.Flavor {
	if isPreview() {
		return appblock.FlavorPreview
	}
	return appblock.FlavorOfficial
}

// appBlockFirewall is the app's firewall for the daemon.
func appBlockFirewall() appblock.Firewall {
	if !appblock.Supported() {
		return nil
	}
	return &uacFirewall{inner: appblock.System(appBlockFlavor())}
}

type uacFirewall struct{ inner appblock.Firewall }

type appBlockRequest struct {
	Preview bool     `json:"preview,omitempty"`
	Exes    []string `json:"exes"`
}

func (f *uacFirewall) Apply(exes []string) ([]string, error) {
	if elevation.IsElevated() {
		return f.inner.Apply(exes)
	}
	home, err := appHome()
	if err != nil {
		return nil, err
	}
	req := filepath.Join(home, "appblock-request.json")
	b, _ := json.Marshal(appBlockRequest{Preview: isPreview(), Exes: exes})
	if err := os.WriteFile(req, b, 0o600); err != nil {
		return nil, err
	}
	defer os.Remove(req)
	code, err := runElevatedAndWait([]string{appBlockApplyArg, req}, 3*time.Minute)
	if errors.Is(err, elevation.ErrCancelled) {
		return nil, daemon.ErrElevationCancelled
	}
	if err != nil {
		return nil, err
	}
	if code != appBlockExitOK {
		return nil, fmt.Errorf("the administrator copy of Linker could not set the filters (exit code %d)", code)
	}
	// Apply skips programs that are gone; so does the elevated copy.
	var missing []string
	for _, x := range exes {
		if _, err := os.Stat(x); err != nil {
			missing = append(missing, x)
		}
	}
	return missing, nil
}

func (f *uacFirewall) Applied() ([]string, error) { return f.inner.Applied() }

func (f *uacFirewall) Clear() error { _, err := f.Apply(nil); return err }

func (f *uacFirewall) PermitTUN(exes []string, iface string) (io.Closer, error) {
	return f.inner.PermitTUN(exes, iface)
}

// dispatchAppBlockApply is the elevated copy: it reads the request the app
// wrote, checks it, sets the filters and exits. It writes nothing back
// (a file an administrator process writes in a folder the user owns is a
// risk); the exit code says how it went.
func dispatchAppBlockApply(args []string) (bool, int) {
	if len(args) != 2 || args[0] != appBlockApplyArg {
		return false, 0
	}
	b, err := os.ReadFile(args[1])
	if err != nil || len(b) > 1<<20 {
		log.Printf("app block: request: %v", err)
		return true, appBlockExitBadFile
	}
	var req appBlockRequest
	if err := json.Unmarshal(b, &req); err != nil {
		log.Printf("app block: request: %v", err)
		return true, appBlockExitBadFile
	}
	fl := appblock.FlavorOfficial
	if req.Preview {
		fl = appblock.FlavorPreview
	}
	if len(req.Exes) > 4*appblock.MaxExes {
		log.Printf("app block: %d programs is too many", len(req.Exes))
		return true, appBlockExitBadFile
	}
	for _, x := range req.Exes {
		if !filepath.IsAbs(x) || !strings.EqualFold(filepath.Ext(x), ".exe") || strings.ContainsRune(x, 0) {
			log.Printf("app block: not a program path: %q", x)
			return true, appBlockExitBadFile
		}
	}
	if _, err := appblock.System(fl).Apply(req.Exes); err != nil {
		log.Printf("app block: %v", err)
		return true, appBlockExitFailed
	}
	return true, appBlockExitOK
}

// clearAppBlock removes the app block's filters at uninstall. Not
// elevated, it asks UAC for the elevated copy; if that fails, the person
// is told what to run.
func clearAppBlock(exe string) {
	fw := appblock.System(appBlockFlavor())
	exes, err := fw.Applied()
	if err == nil && len(exes) == 0 {
		return
	}
	if err == nil || errors.Is(err, appblock.ErrAccess) {
		if elevation.IsElevated() {
			err = fw.Clear()
		} else {
			err = (&uacFirewall{inner: fw}).Clear()
		}
	}
	if err != nil {
		log.Printf("uninstall: app block: %v", err)
		nativeAlert(appName(), fmt.Sprintf("Apps blocked when Linker is off are still blocked, because Windows did not allow removing the block (%v).\n\nTo remove it, run this in an administrator terminal:\n\n\"%s\" %s", err, exe, appBlockClearArg))
	}
}

const appBlockClearArg = "--app-block-clear"

// dispatchAppBlockClear is `Linker.exe --app-block-clear`, for an
// administrator terminal after an uninstall that could not remove the
// filters.
func dispatchAppBlockClear(args []string) (bool, error) {
	if len(args) != 1 || args[0] != appBlockClearArg {
		return false, nil
	}
	return true, appblock.System(appBlockFlavor()).Clear()
}

// runElevatedAndWait starts this executable with args through UAC and
// waits for it to exit. UAC cancelled is elevation.ErrCancelled.
func runElevatedAndWait(args []string, timeout time.Duration) (uint32, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return 0, err
	}
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return 0, err
	}
	var owner windows.Handle
	if elevationOwner != nil {
		owner = windows.Handle(elevationOwner())
	}
	type result struct {
		code uint32
		err  error
	}
	done := make(chan result, 1)
	go func() {
		// ShellExecuteEx wants COM on its thread (see relaunchElevatedForTUN).
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		_ = windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
		defer windows.CoUninitialize()
		_, _, _ = procAllowSetForegroundWindow.Call(uintptr(asfwAny))
		sei := shellExecuteInfo{
			fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
			hwnd:         owner,
			lpVerb:       verb,
			lpFile:       file,
			lpParameters: params,
			lpDirectory:  dir,
			nShow:        windows.SW_HIDE,
		}
		sei.cbSize = uint32(unsafe.Sizeof(sei))
		r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
		if r1 == 0 {
			if errors.Is(callErr, windows.ERROR_CANCELLED) {
				done <- result{err: elevation.ErrCancelled}
				return
			}
			done <- result{err: fmt.Errorf("start Linker as administrator: %w", callErr)}
			return
		}
		if sei.hProcess == 0 {
			done <- result{err: errors.New("start Linker as administrator: no process")}
			return
		}
		defer windows.CloseHandle(sei.hProcess)
		if ev, err := windows.WaitForSingleObject(sei.hProcess, uint32(timeout/time.Millisecond)); err != nil || ev != windows.WAIT_OBJECT_0 {
			done <- result{err: errors.New("the administrator copy of Linker did not finish")}
			return
		}
		var code uint32
		if err := windows.GetExitCodeProcess(sei.hProcess, &code); err != nil {
			done <- result{err: err}
			return
		}
		done <- result{code: code}
	}()
	select {
	case r := <-done:
		return r.code, r.err
	case <-time.After(timeout + 5*time.Minute): // the prompt itself can wait
		return 0, errors.New("the administrator prompt did not answer")
	}
}

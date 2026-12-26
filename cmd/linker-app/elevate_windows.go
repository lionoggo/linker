//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

	"github.com/chenhg5/linker/internal/elevation"
	"golang.org/x/sys/windows"
)

// elevationOwner returns our window's HWND after making sure the window
// exists and is visible. The UAC consent UI is tied to an owner window: with
// HWND 0 from a background goroutine it can open behind the desktop or only
// flash in the taskbar.
var elevationOwner func() uintptr

var (
	procAllowSetForegroundWindow = windows.NewLazySystemDLL("user32.dll").NewProc("AllowSetForegroundWindow")
	procShellExecuteExW          = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")
)

const (
	asfwAny               = 0xFFFFFFFF
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
)

// shellExecuteInfo mirrors SHELLEXECUTEINFOW (64-bit layout).
type shellExecuteInfo struct {
	cbSize       uint32
	fMask        uint32
	hwnd         windows.Handle
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     windows.Handle
	lpIDList     unsafe.Pointer
	lpClass      *uint16
	hkeyClass    windows.Handle
	dwHotKey     uint32
	hIcon        windows.Handle
	hProcess     windows.Handle
}

// elevatedTUN is set in the copy launched with --elevated-tun: once the
// daemon is ready it turns enhanced mode on (saving the choice).
var elevatedTUN bool

// elevatedCommandArgs is what the elevated copy is told: who to wait for,
// which profile/API to use (UAC may not carry environment variables), and
// that the person asked for enhanced mode.
func elevatedCommandArgs(pid int, home, api string) []string {
	return elevation.CommandLine(pid, home, api)
}

// relaunchElevatedForTUN starts this executable with UAC. It returns after
// the new process was launched (not when it is ready); the caller quits so
// the new one can take the instance lock. UAC cancelled is ErrCancelled.
func relaunchElevatedForTUN(home, api string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	args, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(elevatedCommandArgs(os.Getpid(), home, api)))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return err
	}
	var owner windows.Handle
	if elevationOwner != nil {
		owner = windows.Handle(elevationOwner())
	}
	// ShellExecuteEx needs COM on its calling thread; a fresh goroutine with
	// a locked OS thread and an STA is reliable where a random runtime
	// thread is not. The owner window keeps the consent UI in front.
	done := make(chan error, 1)
	go func() {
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
			lpParameters: args,
			lpDirectory:  dir,
			nShow:        windows.SW_SHOWNORMAL,
		}
		sei.cbSize = uint32(unsafe.Sizeof(sei))
		log.Printf("elevation: ShellExecuteEx runas (owner window %#x)", uintptr(owner))
		r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
		if sei.hProcess != 0 {
			windows.CloseHandle(sei.hProcess)
		}
		if r1 == 0 {
			if errors.Is(callErr, windows.ERROR_CANCELLED) {
				done <- elevation.ErrCancelled
				return
			}
			if callErr == windows.Errno(0) {
				callErr = errors.New("ShellExecuteEx failed without an error code")
			}
			done <- fmt.Errorf("start Linker as administrator: %w", callErr)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			log.Printf("elevation: %v", err)
		} else {
			log.Printf("elevation: elevated copy launched")
		}
		return err
	case <-time.After(2 * time.Minute):
		log.Printf("elevation: UAC prompt did not answer within 2m")
		return errors.New("the UAC prompt did not answer; enhanced mode is still off")
	}
}

// installHelper is Windows enhanced mode: there is no Helper service, so
// this asks for UAC and restarts the whole app elevated.
func installHelperWindows() error {
	home, err := appHome()
	if err != nil {
		return err
	}
	if err := relaunchElevatedForTUN(home, apiAddr()); err != nil {
		return err
	}
	go quitForUpdate()
	return elevation.ErrRestarting
}

// restartAsAdmin is the Home/tray action; it keeps the profile as it is.
func restartAsAdmin() error {
	home, err := appHome()
	if err != nil {
		return err
	}
	if err := relaunchElevatedForTUN(home, apiAddr()); err != nil {
		return err
	}
	go quitForUpdate()
	return nil
}

// applyElevatedArgs consumes the elevated copy's own arguments and applies
// their environment before appHome/apiAddr/the instance lock read it.
// Everything else is left for the normal startup path.
func applyElevatedArgs(args []string) ([]string, error) {
	rest, opts, err := elevation.ParseArgs(args)
	if err != nil {
		return nil, err
	}
	elevatedTUN = opts.Elevated
	if opts.Restarted != "" {
		os.Setenv(restartedEnv, opts.Restarted)
	}
	if opts.Home != "" {
		os.Setenv("LINKER_HOME", opts.Home)
	}
	if opts.API != "" {
		os.Setenv("LINKER_API_ADDR", opts.API)
	}
	return rest, nil
}

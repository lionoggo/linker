package wininstall

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/chenhg5/linker/internal/wincom"
)

// The shell link object and its interfaces (ShObjIdl_core.h, ObjIdl.h).
var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010B, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

// Vtable slots, after IUnknown's three.
const (
	// IShellLinkW
	slotGetPath             = 3
	slotGetDescription      = 6
	slotSetDescription      = 7
	slotGetWorkingDirectory = 8
	slotSetWorkingDirectory = 9
	slotGetIconLocation     = 16
	slotSetIconLocation     = 17
	slotSetPath             = 20

	// IPersistFile (after IPersist's GetClassID 3, IsDirty 4)
	slotLoad = 5
	slotSave = 6

	// GetPath flag: the path as stored, environment variables unexpanded.
	slgpRawPath = 4
)

// writeShortcut makes the Start menu shortcut lnk: it starts target in
// workDir, with the target's first icon and Linker's name as its
// description. It talks to the shell's link object directly, so no script
// host (PowerShell, WScript) is started (V2EX #318: security software
// blocks a program that runs hidden PowerShell).
func writeShortcut(lnk, target, workDir string) error {
	if err := os.MkdirAll(filepath.Dir(lnk), 0o755); err != nil {
		return err
	}
	return wincom.With(func() error {
		link, err := wincom.Create(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer wincom.Release(link)
		for _, s := range []struct {
			op    string
			slot  int
			value string
		}{
			{"SetPath", slotSetPath, target},
			{"SetWorkingDirectory", slotSetWorkingDirectory, workDir},
			{"SetDescription", slotSetDescription, AppName},
		} {
			if err := wincom.CallStr(link, s.slot, s.op, s.value); err != nil {
				return err
			}
		}
		icon, err := windows.UTF16PtrFromString(target)
		if err != nil {
			return err
		}
		if err := wincom.Check("SetIconLocation")(syscall.SyscallN(wincom.Method(link, slotSetIconLocation),
			uintptr(link), uintptr(unsafe.Pointer(icon)), 0)); err != nil {
			return err
		}
		file, err := wincom.Query(link, &iidIPersistFile)
		if err != nil {
			return err
		}
		defer wincom.Release(file)
		name, err := windows.UTF16PtrFromString(lnk)
		if err != nil {
			return err
		}
		// fRemember TRUE: the file becomes the object's current file.
		return wincom.Check("Save")(syscall.SyscallN(wincom.Method(file, slotSave), uintptr(file), uintptr(unsafe.Pointer(name)), 1))
	})
}

// shortcutInfo is what a shortcut file says; tests read it back.
type shortcutInfo struct {
	Target, WorkDir, Description, Icon string
	IconIndex                          int
}

// readShortcut loads lnk through the shell's link object.
func readShortcut(lnk string) (shortcutInfo, error) {
	var info shortcutInfo
	err := wincom.With(func() error {
		link, err := wincom.Create(&clsidShellLink, &iidIShellLinkW)
		if err != nil {
			return err
		}
		defer wincom.Release(link)
		file, err := wincom.Query(link, &iidIPersistFile)
		if err != nil {
			return err
		}
		defer wincom.Release(file)
		name, err := windows.UTF16PtrFromString(lnk)
		if err != nil {
			return err
		}
		const stgmRead = 0
		if err := wincom.Check("Load")(syscall.SyscallN(wincom.Method(file, slotLoad), uintptr(file), uintptr(unsafe.Pointer(name)), stgmRead)); err != nil {
			return err
		}
		// Every pointer is converted in the SyscallN call itself (see
		// wincom.Check).
		var target, dir, desc, icon [windows.MAX_PATH * 4]uint16
		var idx int32
		n := uintptr(len(target))
		if err := wincom.Check("GetPath")(syscall.SyscallN(wincom.Method(link, slotGetPath), uintptr(link),
			uintptr(unsafe.Pointer(&target[0])), n, 0, slgpRawPath)); err != nil {
			return err
		}
		if err := wincom.Check("GetWorkingDirectory")(syscall.SyscallN(wincom.Method(link, slotGetWorkingDirectory), uintptr(link),
			uintptr(unsafe.Pointer(&dir[0])), n)); err != nil {
			return err
		}
		if err := wincom.Check("GetDescription")(syscall.SyscallN(wincom.Method(link, slotGetDescription), uintptr(link),
			uintptr(unsafe.Pointer(&desc[0])), n)); err != nil {
			return err
		}
		if err := wincom.Check("GetIconLocation")(syscall.SyscallN(wincom.Method(link, slotGetIconLocation), uintptr(link),
			uintptr(unsafe.Pointer(&icon[0])), n, uintptr(unsafe.Pointer(&idx)))); err != nil {
			return err
		}
		info.Target, info.WorkDir = windows.UTF16ToString(target[:]), windows.UTF16ToString(dir[:])
		info.Description, info.Icon = windows.UTF16ToString(desc[:]), windows.UTF16ToString(icon[:])
		info.IconIndex = int(idx)
		return nil
	})
	return info, err
}

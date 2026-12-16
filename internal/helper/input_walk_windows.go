package helper

import (
	"errors"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Object identity, not a normalized pathname. FileIdInfo supports the full
// 128-bit identity (including ReFS); all compared objects remain held open.
type windowsInputID struct {
	volume uint64
	file   [16]byte
}
type windowsInputInfo struct {
	id                windowsInputID
	attributes, links uint32
}
type windowsInputFS interface {
	volume(drive string) (string, error)
	open(parent windows.Handle, name string, directory bool) (windows.Handle, windowsInputInfo, error)
	close(windows.Handle)
}
type windowsInputPin struct {
	fs      windowsInputFS
	handles []windows.Handle
}

func (p *windowsInputPin) close() {
	for i := len(p.handles) - 1; i >= 0; i-- {
		p.fs.close(p.handles[i])
	}
	p.handles = nil
}

const maxWindowsInputComponents = 128

func pinWindowsInput(path, home string, fs windowsInputFS) (*windowsInputPin, error) {
	return pinWindowsWalk(path, home, fs, false)
}
func pinWindowsHome(home string, fs windowsInputFS) (*windowsInputPin, error) {
	return pinWindowsWalk("", home, fs, true)
}
func pinWindowsWalk(path, home string, fs windowsInputFS, homeOnly bool) (pin *windowsInputPin, err error) {
	// Both spellings and bounds precede even querying a DOS device mapping.
	paths := []string{home}
	if !homeOnly {
		paths = append(paths, path)
	}
	for _, p := range paths {
		if err := validateWindowsPathSyntax(p); err != nil {
			return nil, err
		}
		if len(strings.Split(p[3:], `\`)) > maxWindowsInputComponents {
			return nil, errors.New("helper: input path is too deep")
		}
	}
	pin = &windowsInputPin{fs: fs}
	result := pin
	defer func() {
		if err != nil {
			result.close()
		}
	}()
	open := func(parent windows.Handle, name string, dir bool) (windows.Handle, windowsInputInfo, error) {
		h, info, err := fs.open(parent, name, dir)
		if err != nil {
			return 0, windowsInputInfo{}, err
		}
		pin.handles = append(pin.handles, h)
		// Metadata only; no hydration, reparse target or source content is read.
		const recallOnOpen = 0x00040000
		const recallOnDataAccess = 0x00400000
		if info.attributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_OFFLINE|windows.FILE_ATTRIBUTE_DEVICE|recallOnOpen|recallOnDataAccess) != 0 {
			return 0, info, errors.New("helper: reparse, offline and placeholder inputs are unsupported")
		}
		isDir := info.attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
		if isDir != dir || !dir && info.links != 1 {
			return 0, info, errors.New("helper: expected a directory or a regular input without hard links")
		}
		return h, info, nil
	}
	nativeVolume := ""
	root := func(drive string) (windows.Handle, windowsInputInfo, error) {
		target, err := fs.volume(drive)
		if err != nil {
			return 0, windowsInputInfo{}, err
		}
		if !localWindowsVolume(target) {
			return 0, windowsInputInfo{}, errors.New("helper: only local hard-disk volumes support file inputs")
		}
		// Serial numbers/file IDs can be duplicated by a cloned volume.
		// Require the very same native device before comparing file identity.
		if nativeVolume == "" {
			nativeVolume = target
		} else if target != nativeVolume {
			return 0, windowsInputInfo{}, errors.New("helper: input is outside the owner home volume")
		}
		// Pin the native volume, not the changeable drive-letter mapping. Never
		// pass a network/subst/redirector target to NtCreateFile.
		return open(0, target+`\`, true)
	}
	homeHandle, homeInfo, err := root(home[:2])
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(home[3:], `\`) {
		homeHandle, homeInfo, err = open(homeHandle, part, true)
		if err != nil {
			return nil, err
		}
	}
	if homeOnly {
		return pin, nil
	}
	parent, info, err := root(path[:2])
	if err != nil {
		return nil, err
	}
	inside := info.id == homeInfo.id
	parts := strings.Split(path[3:], `\`)
	for _, part := range parts[:len(parts)-1] {
		parent, info, err = open(parent, part, true)
		if err != nil {
			return nil, err
		}
		inside = inside || info.id == homeInfo.id
	}
	if !inside {
		return nil, errors.New("helper: input is outside the held owner home")
	}
	if _, _, err = open(parent, parts[len(parts)-1], false); err != nil {
		return nil, err
	}
	return pin, nil
}

func localWindowsVolume(target string) bool {
	suffix, ok := strings.CutPrefix(target, `\Device\HarddiskVolume`)
	if !ok || suffix == "" {
		return false
	}
	for _, ch := range suffix {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

type nativeWindowsInputs struct{}

func (nativeWindowsInputs) volume(drive string) (string, error) {
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 32768)
	n, err := windows.QueryDosDevice(name, &buf[0], uint32(len(buf)))
	if err != nil {
		return "", err
	}
	if n == 0 || n > uint32(len(buf)) {
		return "", errors.New("helper: invalid drive mapping")
	}
	// QueryDosDevice returns the current mapping first, then stale mappings.
	return windows.UTF16ToString(buf[:n]), nil
}
func (nativeWindowsInputs) open(parent windows.Handle, name string, directory bool) (windows.Handle, windowsInputInfo, error) {
	// The sole absolute name is our allow-listed native volume root. Every
	// subsequent open has exactly one literal component relative to its parent.
	if parent == 0 {
		if !strings.HasSuffix(name, `\`) || !localWindowsVolume(strings.TrimSuffix(name, `\`)) {
			return 0, windowsInputInfo{}, errors.New("helper: invalid input volume")
		}
	} else if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/:`) {
		return 0, windowsInputInfo{}, errors.New("helper: invalid relative input component")
	}
	u, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, windowsInputInfo{}, err
	}
	oa := windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: parent, ObjectName: u, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE}
	access := uint32(windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
	if directory {
		access |= windows.FILE_TRAVERSE
	}
	var h windows.Handle
	var io windows.IO_STATUS_BLOCK
	// Native FILE_OPEN_REPARSE_POINT is FILE_FLAG_OPEN_REPARSE_POINT's
	// equivalent. No write/delete sharing prevents ancestor replacement and
	// write handles used to install reparse data while this pin is held.
	err = windows.NtCreateFile(&h, access, &oa, &io, nil, 0, windows.FILE_SHARE_READ, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_NO_RECALL|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	runtime.KeepAlive(u)
	if err != nil {
		if h != 0 && h != windows.InvalidHandle {
			_ = windows.CloseHandle(h)
		}
		return 0, windowsInputInfo{}, err
	}
	info, err := inspectWindowsInput(h)
	if err != nil {
		windows.CloseHandle(h)
		return 0, windowsInputInfo{}, err
	}
	return h, info, nil
}
func (nativeWindowsInputs) close(h windows.Handle) { _ = windows.CloseHandle(h) }
func inspectWindowsInput(h windows.Handle) (windowsInputInfo, error) {
	typ, err := windows.GetFileType(h)
	if err != nil {
		return windowsInputInfo{}, err
	}
	if typ != windows.FILE_TYPE_DISK {
		return windowsInputInfo{}, errors.New("helper: input must be a disk object")
	}
	var basic windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &basic); err != nil {
		return windowsInputInfo{}, err
	}
	var id struct {
		Volume uint64
		File   [16]byte
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileIdInfo, (*byte)(unsafe.Pointer(&id)), uint32(unsafe.Sizeof(id))); err != nil {
		return windowsInputInfo{}, err
	}
	return windowsInputInfo{id: windowsInputID{id.Volume, id.File}, attributes: basic.FileAttributes, links: basic.NumberOfLinks}, nil
}

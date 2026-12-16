package helper

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// This startup check is intentionally stricter than lexical validation. It
// does not authorize later config file reads: M2 must pin/validate each file
// at use time before removing the beforeConfig gate.
func validateOwnerHomeDirectory(home string) error {
	if err := validateWindowsHome(home); err != nil {
		return err
	}
	// Startup must not resolve a replaced ancestor through an absolute path
	// either. Reuse the same no-follow native-volume/directory-handle walk.
	pin, err := pinWindowsHome(home, nativeWindowsInputs{})
	if err != nil {
		return fmt.Errorf("Windows helper owner home must be a local directory without reparse ancestors: %w", err)
	}
	pin.close()
	return nil
}

const (
	privateSDDL     = "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	binarySDDL      = privateSDDL + "(A;OICI;0x1200a9;;;BU)"
	fileDeleteChild = 0x00000040
)

func securityAttributes(sddl string) (*windows.SecurityAttributes, error) {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}, nil
}

// lockProtected holds an ordinary, non-reparse object open without delete
// sharing. Its name cannot be swapped while the installer uses descendants.
// Existing untrusted objects are rejected, never taken over or repaired.
func lockProtected(path string, private bool) (windows.Handle, error) {
	return lockObject(path, private, false)
}

func lockObject(path string, private, root bool) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(p, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = errors.New("helper installation paths must not contain reparse points")
	}
	if err == nil {
		err = checkFinalPath(h, p)
	}
	if err == nil {
		var sd *windows.SECURITY_DESCRIPTOR
		sd, err = windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
		if err == nil {
			err = checkDescriptor(sd, private, root)
		}
	}
	if err != nil {
		windows.CloseHandle(h)
		return 0, fmt.Errorf("unsafe helper installation object %s: %w", path, err)
	}
	return h, nil
}

func checkFinalPath(h windows.Handle, expected *uint16) error {
	final, long := make([]uint16, 32768), make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	if err != nil {
		return err
	}
	if n == 0 || n >= uint32(len(final)) {
		return errors.New("invalid final helper path")
	}
	m, err := windows.GetLongPathName(expected, &long[0], uint32(len(long)))
	if err != nil {
		return err
	}
	if m == 0 || m >= uint32(len(long)) {
		return errors.New("invalid long helper path")
	}
	actual := strings.TrimPrefix(windows.UTF16ToString(final[:n]), `\\?\`)
	if !strings.EqualFold(actual, windows.UTF16ToString(long[:m])) {
		return errors.New("helper installation path resolves outside its expected location")
	}
	return nil
}

func checkProtectedDescriptor(sd *windows.SECURITY_DESCRIPTOR, private bool) error {
	return checkDescriptor(sd, private, false)
}

func checkDescriptor(sd *windows.SECURITY_DESCRIPTOR, private, root bool) error {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !trustedSID(owner.String()) {
		return errors.New("object owner must be SYSTEM, Administrators or TrustedInstaller")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("a non-null helper DACL is required")
	}
	write := windows.ACCESS_MASK(windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.DELETE |
		windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | fileDeleteChild)
	// ProgramData normally allows users to create their own children. That
	// cannot replace our already protected, locked child; deleting children,
	// changing its ACL/owner or redirecting the known-folder root is forbidden.
	if root {
		write &^= windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported helper access control entry")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if !trustedSID(sid) && (private || ace.Mask&write != 0) {
			return errors.New("helper object permits access outside its protected principals")
		}
	}
	return nil
}

func trustedSID(s string) bool {
	return s == "S-1-5-18" || s == "S-1-5-32-544" ||
		s == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
}

func createProtectedDir(path string, private bool) (windows.Handle, error) {
	sddl := binarySDDL
	if private {
		sddl = privateSDDL
	}
	sa, err := securityAttributes(sddl)
	if err != nil {
		return 0, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	err = windows.CreateDirectory(p, sa)
	runtime.KeepAlive(sa)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return 0, err
	}
	return lockProtected(path, private)
}

func newProtectedFile(path string, private bool) (*os.File, error) {
	sddl := binarySDDL
	if private {
		sddl = privateSDDL
	}
	sa, err := securityAttributes(sddl)
	if err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	runtime.KeepAlive(sa)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

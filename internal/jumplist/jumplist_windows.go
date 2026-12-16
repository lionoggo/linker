package jumplist

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The shell's COM classes and interfaces, as in the Windows SDK
// (shobjidl_core.h, objectarray.h, propkey.h, propsys.h, ShObjIdl.h).
var (
	clsidDestinationList            = windows.GUID{Data1: 0x77F10CF0, Data2: 0x3DB5, Data3: 0x4966, Data4: [8]byte{0xB5, 0x20, 0xB7, 0xC5, 0x4F, 0xD3, 0x5E, 0xD6}}
	clsidEnumerableObjectCollection = windows.GUID{Data1: 0x2D3468C1, Data2: 0x36A7, Data3: 0x43B6, Data4: [8]byte{0xAC, 0x24, 0xD3, 0xF0, 0x2F, 0xD9, 0x60, 0x7A}}
	clsidShellLink                  = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidICustomDestinationList       = windows.GUID{Data1: 0x6332DEBF, Data2: 0x87B5, Data3: 0x4670, Data4: [8]byte{0x90, 0xC0, 0x5E, 0x57, 0xB4, 0x08, 0xA4, 0x9E}}
	iidIObjectArray                 = windows.GUID{Data1: 0x92CA9DCD, Data2: 0x5622, Data3: 0x4BBA, Data4: [8]byte{0xA8, 0x05, 0x5E, 0x9F, 0x54, 0x1B, 0xD8, 0xC9}}
	iidIObjectCollection            = windows.GUID{Data1: 0x5632B1A4, Data2: 0xE38A, Data3: 0x400A, Data4: [8]byte{0x92, 0x8A, 0xD4, 0xCD, 0x63, 0x23, 0x02, 0x95}}
	iidIShellLinkW                  = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPropertyStore               = windows.GUID{Data1: 0x886D8EEB, Data2: 0x8CF2, Data3: 0x4446, Data4: [8]byte{0x8D, 0x02, 0xCD, 0xBA, 0x1D, 0xBD, 0xCF, 0x99}}
	pkeyTitle                       = propertyKey{fmtid: windows.GUID{Data1: 0xF29F85E0, Data2: 0x4FF9, Data3: 0x1068, Data4: [8]byte{0xAB, 0x91, 0x08, 0x00, 0x2B, 0x27, 0xB3, 0xD9}}, pid: 2}
	pkeyIsDestListSeparator         = propertyKey{fmtid: windows.GUID{Data1: 0x9F4C2855, Data2: 0x9F79, Data3: 0x4B39, Data4: [8]byte{0xA8, 0xD0, 0xE1, 0xD4, 0x2D, 0xE1, 0xD5, 0xF3}}, pid: 6}
)

// Vtable slots: every interface starts with IUnknown's three.
const (
	slotQueryInterface = 0
	slotRelease        = 2

	// ICustomDestinationList
	slotSetAppID    = 3
	slotBeginList   = 4
	slotAddUserTask = 7 // AddUserTasks; 5 AppendCategory, 6 AppendKnownCategory
	slotCommitList  = 8
	slotDeleteList  = 10 // 9 GetRemovedDestinations
	slotAbortList   = 11

	// IObjectCollection (after IObjectArray's GetCount 3, GetAt 4)
	slotAddObject = 5

	// IShellLinkW
	slotSetDescription  = 7
	slotSetArguments    = 11
	slotSetIconLocation = 17
	slotSetPath         = 20

	// IPropertyStore
	slotSetValue = 6
	slotCommit   = 7
)

const (
	clsctxInprocServer = 0x1
	coinitApartment    = 0x2
	vtLPWSTR           = 31
	vtBool             = 11
	variantTrue        = 0xFFFF // VARIANT_TRUE, (VARIANT_BOOL)-1

	sFalse            = 0x00000001
	rpcEChangedMode   = 0x80010106
	regdbEClassNotReg = 0x80040154
	coEClassString    = 0x800401F3
)

type propertyKey struct {
	fmtid windows.GUID
	pid   uint32
}

// propVariant is a PROPVARIANT holding a pointer (VT_LPWSTR): 16 bytes on
// 32-bit Windows, 24 on 64-bit.
type propVariant struct {
	vt  uint16
	_   [3]uint16
	ptr unsafe.Pointer
	_   uintptr
}

// propVariantBool is a PROPVARIANT holding a VT_BOOL in its first bytes.
type propVariantBool struct {
	vt  uint16
	_   [3]uint16
	val uintptr
	_   uintptr
}

// eAccessDenied is E_ACCESSDENIED, which a session without an interactive
// shell may answer when asked to write a list.
const eAccessDenied = 0x80070005

type hresultError struct {
	op string
	hr uint32
}

func (e *hresultError) Error() string {
	return fmt.Sprintf("jump list: %s: HRESULT 0x%08X", e.op, e.hr)
}

func (e *hresultError) Is(target error) bool {
	return target == ErrUnavailable && (e.hr == regdbEClassNotReg || e.hr == coEClassString)
}

// check turns a COM call's HRESULT into an error (failure codes have the
// high bit set; S_FALSE and other success codes are fine).
// It is used as check(op)(syscall.SyscallN(...)), so the pointers turned
// into uintptr stay in SyscallN's own argument list, where Go keeps them
// alive and in place for the call.
func check(op string) func(r1, r2 uintptr, errno syscall.Errno) error {
	return func(r1, _ uintptr, _ syscall.Errno) error {
		if hr := uint32(r1); hr&0x80000000 != 0 {
			return &hresultError{op: op, hr: hr}
		}
		return nil
	}
}

// method is the address of an interface method: obj points at its vtable.
func method(obj unsafe.Pointer, slot int) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func release(obj unsafe.Pointer) {
	if obj != nil {
		syscall.SyscallN(method(obj, slotRelease), uintptr(obj))
	}
}

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

func create(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var obj unsafe.Pointer
	err := check("CoCreateInstance")(syscall.SyscallN(procCoCreateInstance.Addr(),
		uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&obj))))
	if err != nil {
		return nil, err
	}
	return obj, nil
}

func query(obj unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	err := check("QueryInterface")(syscall.SyscallN(method(obj, slotQueryInterface),
		uintptr(obj), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// withCOM runs f in a new goroutine locked to whatever OS thread it is
// on (LockOSThread pins the goroutine; it does not create a thread), with
// COM initialised there as a single-threaded apartment, as the shell's
// objects want. The goroutine never unlocks and then ends, so Go retires
// that thread instead of handing it, with COM state on it, to another
// goroutine.
func withCOM(f func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// Deliberately no UnlockOSThread: the thread exits with the goroutine.
		done <- inApartment(f)
	}()
	return <-done
}

// inApartment initialises COM on the current (locked) thread, runs f and
// uninitialises COM again when it initialised it.
func inApartment(f func() error) error {
	var hr uint32
	if err := windows.CoInitializeEx(0, coinitApartment); err != nil {
		errno, ok := err.(syscall.Errno)
		if !ok {
			return fmt.Errorf("jump list: CoInitializeEx: %w", err)
		}
		hr = uint32(errno)
	}
	switch hr {
	case 0, sFalse:
		// S_OK, or S_FALSE (already initialised on this thread): both are
		// balanced by CoUninitialize, which runs after f released all.
		defer windows.CoUninitialize()
	case rpcEChangedMode:
		// The thread is in the multithreaded apartment already: use it as
		// it is (COM marshals to the shell's objects), and do not
		// uninitialise what someone else initialised.
	default:
		return &hresultError{op: "CoInitializeEx", hr: hr}
	}
	return f()
}

// Set writes the jump list's Tasks for appID (the AppUserModelID of the
// app's windows; "" for the one Windows derives from the running exe):
// each task starts exe with its Args, under its Title, with the icon at
// IconIndex in exe. It replaces the list Set wrote before.
func Set(appID, exe string, tasks []Task) error {
	return withCOM(func() error { return set(appID, exe, tasks) })
}

// Clear removes the jump list of appID ("" for the running exe's).
func Clear(appID string) error {
	return withCOM(func() error {
		list, err := create(&clsidDestinationList, &iidICustomDestinationList)
		if err != nil {
			return err
		}
		defer release(list)
		var id *uint16
		if appID != "" {
			if id, err = windows.UTF16PtrFromString(appID); err != nil {
				return err
			}
		}
		return check("DeleteList")(syscall.SyscallN(method(list, slotDeleteList), uintptr(list), uintptr(unsafe.Pointer(id))))
	})
}

func set(appID, exe string, tasks []Task) (err error) {
	list, err := create(&clsidDestinationList, &iidICustomDestinationList)
	if err != nil {
		return err
	}
	defer release(list)
	if appID != "" {
		id, err := windows.UTF16PtrFromString(appID)
		if err != nil {
			return err
		}
		if err := check("SetAppID")(syscall.SyscallN(method(list, slotSetAppID), uintptr(list), uintptr(unsafe.Pointer(id)))); err != nil {
			return err
		}
	}

	// Build the tasks before the list is opened, so a failure leaves the
	// old list as it was.
	var tasksArray unsafe.Pointer
	if len(tasks) > 0 {
		if tasksArray, err = collection(exe, tasks); err != nil {
			return err
		}
		defer release(tasksArray)
	}

	var minSlots uint32
	var removed unsafe.Pointer
	if err := check("BeginList")(syscall.SyscallN(method(list, slotBeginList), uintptr(list),
		uintptr(unsafe.Pointer(&minSlots)), uintptr(unsafe.Pointer(&iidIObjectArray)), uintptr(unsafe.Pointer(&removed)))); err != nil {
		return err
	}
	release(removed) // Linker adds no destinations the person could remove
	defer func() {
		if err != nil {
			syscall.SyscallN(method(list, slotAbortList), uintptr(list))
		}
	}()
	if tasksArray != nil {
		if err := check("AddUserTasks")(syscall.SyscallN(method(list, slotAddUserTask), uintptr(list), uintptr(tasksArray))); err != nil {
			return err
		}
	}
	return check("CommitList")(syscall.SyscallN(method(list, slotCommitList), uintptr(list)))
}

// collection makes an IObjectArray of shell links, one per task.
func collection(exe string, tasks []Task) (unsafe.Pointer, error) {
	coll, err := create(&clsidEnumerableObjectCollection, &iidIObjectCollection)
	if err != nil {
		return nil, err
	}
	defer release(coll)
	for _, t := range tasks {
		link, err := shellLink(exe, t)
		if err != nil {
			return nil, err
		}
		err = check("AddObject")(syscall.SyscallN(method(coll, slotAddObject), uintptr(coll), uintptr(link)))
		release(link) // the collection holds its own reference
		if err != nil {
			return nil, err
		}
	}
	return query(coll, &iidIObjectArray)
}

// shellLink makes the IShellLinkW for one task (or a separator).
func shellLink(exe string, t Task) (obj unsafe.Pointer, err error) {
	link, err := create(&clsidShellLink, &iidIShellLinkW)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			release(link)
		}
	}()
	store, err := query(link, &iidIPropertyStore)
	if err != nil {
		return nil, err
	}
	defer release(store)

	if t.Separator {
		pv := propVariantBool{vt: vtBool, val: variantTrue}
		if err := check("SetValue(IsDestListSeparator)")(syscall.SyscallN(method(store, slotSetValue), uintptr(store),
			uintptr(unsafe.Pointer(&pkeyIsDestListSeparator)), uintptr(unsafe.Pointer(&pv)))); err != nil {
			return nil, err
		}
		return link, check("Commit")(syscall.SyscallN(method(store, slotCommit), uintptr(store)))
	}

	for _, s := range []struct {
		op    string
		slot  int
		value string
	}{
		{"SetPath", slotSetPath, exe},
		{"SetArguments", slotSetArguments, t.Args},
		{"SetDescription", slotSetDescription, t.Description},
	} {
		p, err := windows.UTF16PtrFromString(s.value)
		if err != nil {
			return nil, err
		}
		if err := check(s.op)(syscall.SyscallN(method(link, s.slot), uintptr(link), uintptr(unsafe.Pointer(p)))); err != nil {
			return nil, err
		}
	}
	icon, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	if err := check("SetIconLocation")(syscall.SyscallN(method(link, slotSetIconLocation), uintptr(link),
		uintptr(unsafe.Pointer(icon)), uintptr(t.IconIndex))); err != nil {
		return nil, err
	}

	title, err := windows.UTF16PtrFromString(t.Title)
	if err != nil {
		return nil, err
	}
	// The store copies the value (PropVariantCopy), so a Go string is fine
	// here; pv keeps title alive for the call.
	pv := propVariant{vt: vtLPWSTR, ptr: unsafe.Pointer(title)}
	if err := check("SetValue(Title)")(syscall.SyscallN(method(store, slotSetValue), uintptr(store),
		uintptr(unsafe.Pointer(&pkeyTitle)), uintptr(unsafe.Pointer(&pv)))); err != nil {
		return nil, err
	}
	runtime.KeepAlive(&pv)
	return link, check("Commit")(syscall.SyscallN(method(store, slotCommit), uintptr(store)))
}

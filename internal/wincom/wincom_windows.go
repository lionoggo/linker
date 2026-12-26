package wincom

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Vtable slots of IUnknown, which every interface starts with.
const (
	SlotQueryInterface = 0
	SlotRelease        = 2
)

const (
	clsctxInprocServer = 0x1
	coinitApartment    = 0x2
	sFalse             = 0x00000001
	rpcEChangedMode    = 0x80010106
)

// Error is a failed COM call.
type Error struct {
	Op string
	HR uint32
}

func (e *Error) Error() string { return fmt.Sprintf("%s: HRESULT 0x%08X", e.Op, e.HR) }

// Check turns a COM call's HRESULT into an error (failure codes have the
// high bit set; S_FALSE and other success codes are fine). It is used as
// Check(op)(syscall.SyscallN(...)), so the pointers turned into uintptr
// stay in SyscallN's own argument list, where Go keeps them alive and in
// place for the call.
func Check(op string) func(r1, r2 uintptr, errno syscall.Errno) error {
	return func(r1, _ uintptr, _ syscall.Errno) error {
		if hr := uint32(r1); hr&0x80000000 != 0 {
			return &Error{Op: op, HR: hr}
		}
		return nil
	}
}

// Method is the address of an interface method: obj points at its vtable.
func Method(obj unsafe.Pointer, slot int) uintptr {
	vtbl := *(*unsafe.Pointer)(obj)
	return *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

// Release drops a reference; nil is fine.
func Release(obj unsafe.Pointer) {
	if obj != nil {
		syscall.SyscallN(Method(obj, SlotRelease), uintptr(obj))
	}
}

var (
	ole32                = windows.NewLazySystemDLL("ole32.dll")
	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

// Create makes an in-process object of class clsid and returns its iid
// interface.
func Create(clsid, iid *windows.GUID) (unsafe.Pointer, error) {
	var obj unsafe.Pointer
	err := Check("CoCreateInstance")(syscall.SyscallN(procCoCreateInstance.Addr(),
		uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&obj))))
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// Query asks obj for another of its interfaces.
func Query(obj unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var out unsafe.Pointer
	err := Check("QueryInterface")(syscall.SyscallN(Method(obj, SlotQueryInterface),
		uintptr(obj), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out))))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// CallStr calls a method that takes one string (SetPath, SetDescription
// and the like).
func CallStr(obj unsafe.Pointer, slot int, op, s string) error {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	return Check(op)(syscall.SyscallN(Method(obj, slot), uintptr(obj), uintptr(unsafe.Pointer(p))))
}

// With runs f in a new goroutine locked to its OS thread, with COM
// initialised there as a single-threaded apartment, as the shell's
// objects want. The goroutine never unlocks and then ends, so Go retires
// that thread instead of handing it, with COM state on it, to another
// goroutine.
func With(f func() error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		// Deliberately no UnlockOSThread: the thread exits with the goroutine.
		done <- inApartment(f)
	}()
	return <-done
}

func inApartment(f func() error) error {
	var hr uint32
	if err := windows.CoInitializeEx(0, coinitApartment); err != nil {
		errno, ok := err.(syscall.Errno)
		if !ok {
			return fmt.Errorf("CoInitializeEx: %w", err)
		}
		hr = uint32(errno)
	}
	switch hr {
	case 0, sFalse:
		defer windows.CoUninitialize()
	case rpcEChangedMode:
		// Already in the multithreaded apartment: use it as it is.
	default:
		return &Error{Op: "CoInitializeEx", HR: hr}
	}
	return f()
}

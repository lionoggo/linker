package power

import (
	"fmt"
	"golang.org/x/sys/windows"
	"unsafe"
)

// A power request is an OS handle, not a thread-bound execution state.
// Closing the process releases it even if no Go cleanup can run.
func AcquireIdle() (Lease, error) {
	dll := windows.NewLazySystemDLL("kernel32.dll")
	create, set, clear := dll.NewProc("PowerCreateRequest"), dll.NewProc("PowerSetRequest"), dll.NewProc("PowerClearRequest")
	for _, p := range []*windows.LazyProc{create, set, clear} {
		if p.Find() != nil {
			return nil, ErrUnsupported
		}
	}
	reason, _ := windows.UTF16PtrFromString("Linker is the LAN gateway")
	ctx := struct {
		Version, Flags uint32
		Reason         *uint16
	}{Flags: 1, Reason: reason}
	h, _, err := create.Call(uintptr(unsafe.Pointer(&ctx)))
	if h == ^uintptr(0) || h == 0 {
		return nil, fmt.Errorf("PowerCreateRequest: %w", err)
	}
	// PowerRequestSystemRequired=1; no display or away-mode request.
	if ok, _, err := set.Call(h, 1); ok == 0 {
		_ = windows.CloseHandle(windows.Handle(h))
		return nil, fmt.Errorf("PowerSetRequest: %w", err)
	}
	return &lease{done: make(chan struct{}), release: func() error {
		ok, _, err := clear.Call(h, 1)
		cerr := windows.CloseHandle(windows.Handle(h))
		if ok == 0 {
			return fmt.Errorf("PowerClearRequest: %w", err)
		}
		return cerr
	}}, nil
}

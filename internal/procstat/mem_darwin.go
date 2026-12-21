//go:build darwin && !ios

package procstat

import (
	"encoding/binary"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// osMemory is the process's physical footprint, the figure Activity
// Monitor shows, from proc_pid_rusage (proc_info call 9, RUSAGE_INFO_V4)
// without cgo.
func osMemory() uint64 {
	const (
		callPIDRusage = 9
		rusageInfoV4  = 4
		footprintAt   = 16 + 7*8 // after ri_uuid and seven uint64 fields
	)
	var buf [512]byte // rusage_info_v4 is 296 bytes
	_, _, e := unix.Syscall6(unix.SYS_PROC_INFO, callPIDRusage, uintptr(os.Getpid()), rusageInfoV4, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if e != 0 {
		return 0
	}
	return binary.LittleEndian.Uint64(buf[footprintAt:])
}

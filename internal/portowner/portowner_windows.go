//go:build windows

package portowner

import (
	"encoding/binary"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const (
	tcpTableOwnerPIDListener = 3
	afInet                   = 2
	afInet6                  = 23
)

// listening reads the TCP listener tables (IPv4, then IPv6) with their
// owning processes.
func listening(port int) (Owner, bool) {
	for _, af := range []uint32{afInet, afInet6} {
		if pid, ok := listener(af, port); ok {
			return Owner{PID: int(pid), Exe: exeOf(pid)}, true
		}
	}
	return Owner{}, false
}

func listener(af uint32, port int) (uint32, bool) {
	var size uint32
	_, _, _ = procGetExtendedTcpTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(af), tcpTableOwnerPIDListener, 0)
	if size == 0 {
		return 0, false
	}
	buf := make([]byte, size)
	r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(af), tcpTableOwnerPIDListener, 0)
	if r != 0 || len(buf) < 4 {
		return 0, false
	}
	n := binary.LittleEndian.Uint32(buf[0:4])
	// MIB_TCPROW_OWNER_PID: state, local addr, local port, remote addr,
	// remote port, pid (6 × 4 bytes). MIB_TCP6ROW_OWNER_PID: local addr
	// (16), scope (4), local port (4), remote addr (16), scope (4),
	// remote port (4), state (4), pid (4).
	rowSize, portOff, pidOff := 24, 8, 20
	if af == afInet6 {
		rowSize, portOff, pidOff = 56, 20, 52
	}
	for i := 0; i < int(n); i++ {
		row := buf[4+i*rowSize:]
		if len(row) < rowSize {
			break
		}
		// The port is in network order in the low 16 bits.
		p := int(row[portOff])<<8 | int(row[portOff+1])
		if p == port {
			return binary.LittleEndian.Uint32(row[pidOff:]), true
		}
	}
	return 0, false
}

func exeOf(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

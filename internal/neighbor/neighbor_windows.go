package neighbor

import (
	"golang.org/x/sys/windows"
	"net"
	"net/netip"
	"syscall"
	"unsafe"
)

var ipHelper = windows.NewLazySystemDLL("iphlpapi.dll")
var getTable = ipHelper.NewProc("GetIpNetTable2")
var freeTable = ipHelper.NewProc("FreeMibTable")

// Layout from netioapi.h. Native tests assert offsets on amd64 and arm64.
type nativeRow struct {
	Address      windows.RawSockaddrInet6
	Index        uint32
	LUID         uint64
	Physical     [32]byte
	Length       uint32
	State        uint32
	Flags        uint8
	_            [3]byte
	Reachability uint32
}
type nativeTable struct {
	Count uint32
	_     [4]byte
	Rows  [1]nativeRow
}

func Read() ([]Entry, error) {
	var table *nativeTable
	status, _, _ := getTable.Call(windows.AF_UNSPEC, uintptr(unsafe.Pointer(&table)))
	if status != 0 {
		return nil, syscall.Errno(status)
	}
	if table == nil {
		return nil, windows.ERROR_INVALID_DATA
	}
	defer freeTable.Call(uintptr(unsafe.Pointer(table)))
	if table.Count > 1<<20 {
		return nil, windows.ERROR_INVALID_DATA
	}
	var out []Entry
	for _, row := range unsafe.Slice(&table.Rows[0], int(table.Count)) {
		// Unreachable and Incomplete have no usable identity; never invoke
		// ResolveIpNetEntry2, which would actively probe the network.
		var ip netip.Addr
		switch row.Address.Family {
		case windows.AF_INET:
			ip = netip.AddrFrom4((*windows.RawSockaddrInet4)(unsafe.Pointer(&row.Address)).Addr)
		case windows.AF_INET6:
			ip = netip.AddrFrom16(row.Address.Addr)
		default:
			continue
		}
		mac := ""
		if row.State >= 2 && row.State <= 6 && row.Flags&2 == 0 && row.Length == 6 {
			mac = net.HardwareAddr(row.Physical[:6]).String()
		}
		out = append(out, Entry{IP: ip, MAC: mac, Interface: int(row.Index)})
	}
	return out, nil
}

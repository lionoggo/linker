package lanforward

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// System is this computer's forwarding: on Windows a switch per interface
// and address family; Linker uses IPv4 on the LAN interface and on its
// TUN interface, by LUID (key "luid:<n>"), which stays the same across
// restarts.
type System struct{}

var (
	iphlpapi                        = windows.NewLazySystemDLL("iphlpapi.dll")
	procSetIpInterfaceEntry         = iphlpapi.NewProc("SetIpInterfaceEntry")
	procConvertInterfaceIndexToLuid = iphlpapi.NewProc("ConvertInterfaceIndexToLuid")
)

func luidOf(key string) (uint64, error) {
	s, ok := strings.CutPrefix(key, "luid:")
	if !ok {
		return 0, fmt.Errorf("unknown forwarding switch %q", key)
	}
	return strconv.ParseUint(s, 10, 64)
}

func row(key string) (*windows.MibIpInterfaceRow, error) {
	luid, err := luidOf(key)
	if err != nil {
		return nil, err
	}
	r := &windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceLuid: luid}
	if err := windows.GetIpInterfaceEntry(r); err != nil {
		return nil, err
	}
	return r, nil
}

func (System) Get(key string) (bool, error) {
	r, err := row(key)
	if err != nil {
		return false, err
	}
	return r.ForwardingEnabled != 0, nil
}

func (System) Set(key string, on bool) error {
	r, err := row(key)
	if err != nil {
		return err
	}
	r.ForwardingEnabled = 0
	if on {
		r.ForwardingEnabled = 1
	}
	// SitePrefixLength must be 0 for IPv4 rows passed to SetIpInterfaceEntry.
	r.SitePrefixLength = 0
	if rc, _, _ := procSetIpInterfaceEntry.Call(uintptr(unsafe.Pointer(r))); rc != 0 {
		return windows.Errno(rc)
	}
	return nil
}

// Keys are the switches to turn on for the gateway: IPv4 forwarding on
// the LAN interface (packets in from devices) and on the TUN interface
// (answers back to them), by interface name.
func Keys(lan, tun string) ([]string, error) {
	var keys []string
	for _, name := range []string{lan, tun} {
		ifi, err := net.InterfaceByName(name)
		if err != nil {
			return nil, fmt.Errorf("interface %q: %w", name, err)
		}
		var luid uint64
		if rc, _, _ := procConvertInterfaceIndexToLuid.Call(uintptr(ifi.Index), uintptr(unsafe.Pointer(&luid))); rc != 0 {
			return nil, fmt.Errorf("interface %q: %w", name, windows.Errno(rc))
		}
		keys = append(keys, "luid:"+strconv.FormatUint(luid, 10))
	}
	return keys, nil
}

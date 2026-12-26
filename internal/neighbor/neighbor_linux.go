//go:build linux && !android

package neighbor

import (
	"github.com/sagernet/netlink"
	"golang.org/x/sys/unix"
	"net/netip"
)

func Read() ([]Entry, error) {
	rows, err := netlink.NeighList(0, unix.AF_UNSPEC)
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, row := range rows {
		ip, ok := netip.AddrFromSlice(row.IP)
		if ok {
			mac := row.HardwareAddr.String()
			if row.State&(unix.NUD_INCOMPLETE|unix.NUD_FAILED) != 0 || row.State == unix.NUD_NONE {
				mac = ""
			}
			out = append(out, Entry{IP: ip, MAC: mac, Interface: row.LinkIndex})
		}
	}
	return out, nil
}

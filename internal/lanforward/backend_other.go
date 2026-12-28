//go:build !darwin && !linux && !windows

package lanforward

import "errors"

// System has no forwarding switch on this system.
type System struct{}

var errUnsupported = errors.New("the desktop gateway is not supported on this system")

func (System) Get(string) (bool, error)      { return false, errUnsupported }
func (System) Set(string, bool) error        { return errUnsupported }
func Keys(lan, tun string) ([]string, error) { return nil, errUnsupported }

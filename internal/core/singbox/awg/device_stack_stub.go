// Adapted from sing-box v1.14.6 transport/wireguard (GPL-3.0-or-later,
// Copyright (C) SagerNet). Changes are Linker's, under the same licence.

//go:build !with_gvisor

package awg

import "github.com/sagernet/sing-tun"

func newStackDevice(options DeviceOptions) (Device, error) {
	return nil, tun.ErrGVisorNotIncluded
}

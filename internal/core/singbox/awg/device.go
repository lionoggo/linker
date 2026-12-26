// Adapted from sing-box v1.14.6 transport/wireguard (GPL-3.0-or-later,
// Copyright (C) SagerNet), to drive amneziawg-go (MIT) instead of
// wireguard-go. Changes are Linker's, under the same licence.

package awg

import (
	"context"
	"net/netip"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	wgTun "github.com/amnezia-vpn/amneziawg-go/v3/tun"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	"github.com/sagernet/sing/common/logger"
	N "github.com/sagernet/sing/common/network"
)

// Device is the tunnel's inside: the core's own userspace network stack
// (gVisor, as sing-box's WireGuard uses), so no second stack is linked.
type Device interface {
	wgTun.Device
	N.Dialer
	Start() error
	SetDevice(device *device.Device)
	Inet4Address() netip.Addr
	Inet6Address() netip.Addr
}

type DeviceOptions struct {
	Context         context.Context
	Logger          logger.ContextLogger
	Handler         tun.Handler
	UDPTimeout      time.Duration
	UDPMapping      tun.NATMapping
	UDPFiltering    tun.NATFiltering
	UDPNATMax       uint32
	InterfaceFinder control.InterfaceFinder
	MTU             uint32
	Address         []netip.Prefix
}

// NewDevice makes the stack device. Unlike sing-box's WireGuard there is
// no system (kernel TUN) mode: a line is used through the core only.
func NewDevice(options DeviceOptions) (Device, error) {
	return newStackDevice(options)
}

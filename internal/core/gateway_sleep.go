package core

import (
	"context"
	"github.com/chenhg5/linker/internal/power"
)

// GatewayLidKeeper is optional: older Helpers and non-macOS cores keep
// working without this capability. A lease is tied to its live connection.
type GatewayLidKeeper interface {
	KeepGatewayLid(context.Context) (GatewayLidLease, error)
}
type GatewayLidLease interface {
	power.Lease
	State() power.LidState
}

// GatewayPowerHealthSource bounds background health checks without holding
// the daemon mutex. Identity changes on a Helper restart or revision update.
type GatewayPowerHealthSource interface {
	GatewayPowerHealth(context.Context) (GatewayPowerHealth, error)
}
type GatewayPowerHealth struct {
	Running  bool
	Identity string
	Sleep    power.LidState
}

// GatewaySleepReporter returns only a cached snapshot; it must never do I/O.
type GatewaySleepReporter interface{ GatewaySleepState() power.LidState }

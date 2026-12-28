package dual

import (
	"context"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/power"
)

func (d *Core) KeepGatewayLid(ctx context.Context) (core.GatewayLidLease, error) {
	if k, ok := d.cur().(core.GatewayLidKeeper); ok {
		return k.KeepGatewayLid(ctx)
	}
	return nil, core.ErrHelperTooOld
}

var _ core.GatewayLidKeeper = (*Core)(nil)

func (d *Core) GatewayPowerHealth(ctx context.Context) (core.GatewayPowerHealth, error) {
	c := d.cur()
	if h, ok := c.(core.GatewayPowerHealthSource); ok {
		return h.GatewayPowerHealth(ctx)
	}
	return core.GatewayPowerHealth{Running: c.Running()}, nil
}

func (d *Core) GatewaySleepState() power.LidState {
	if r, ok := d.Remote.(core.GatewaySleepReporter); ok {
		return r.GatewaySleepState()
	}
	return power.LidState{}
}

package daemon

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/power"
)

const powerPoll = 5 * time.Second

// Only preferences, published status and cancellation live under s.mu.
// OS handles, HTTP streams and retries belong exclusively to the worker.
// A lifecycle callback only cancels an epoch and sends a nonblocking wake.
type gatewayPowerRun struct {
	seq                 uint64
	suppressed          bool
	wake                chan struct{}
	cancel              context.CancelFunc
	watching            bool
	idleState, lidState api.GatewayPowerHold
	acquireIdle         func() (power.Lease, error)
}

func (s *Service) gatewayPowerStatusLocked() (api.GatewayPowerHold, api.GatewayPowerHold) {
	a, b := s.gatewayPower.idleState, s.gatewayPower.lidState
	a.Supported = !s.mobile() && lanGatewaySupported()
	b.Supported = !s.mobile() && runtime.GOOS == "darwin"
	a.Enabled, b.Enabled = s.st.GatewayKeepAwake, s.st.GatewayKeepLidAwake
	if r, ok := s.core.(core.GatewaySleepReporter); ok {
		st := r.GatewaySleepState()
		if st.Reason == "restore_failed" || st.Reason == "recovery_unknown" {
			b.Held, b.Reason, b.Detail = st.Held, st.Reason, st.Detail
		}
	}
	for _, st := range []*api.GatewayPowerHold{&a, &b} {
		if !st.Enabled && st.Reason != "restore_failed" && st.Reason != "recovery_unknown" {
			st.Held = false
			st.Reason = "off"
		} else if !st.Supported {
			st.Held = false
			st.Reason = "unsupported"
		} else if st.Reason == "" && !st.Held {
			st.Reason = "gateway_inactive"
			if !s.gatewayPower.suppressed && s.lanGatewayPlanFor(s.prof).active && s.lanGW.started && s.lanGW.forwarding == core.ForwardingOn {
				st.Reason = "pending"
			}
		}
	}
	return a, b
}
func (s *Service) powerChangedLocked() {
	p := &s.gatewayPower
	p.seq++
	if p.cancel != nil {
		p.cancel()
	}
	if p.wake == nil {
		p.wake = make(chan struct{}, 1)
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
func (s *Service) syncGatewayPowerLocked() { s.gatewayPower.suppressed = false; s.powerChangedLocked() }
func (s *Service) releaseGatewayPowerLocked() {
	s.gatewayPower.suppressed = true
	s.powerChangedLocked()
}

type powerInput struct {
	seq              uint64
	ready, idle, lid bool
	c                core.Core
	acquire          func() (power.Lease, error)
}

func (s *Service) powerInput() powerInput {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &s.gatewayPower
	pl := s.lanGatewayPlanFor(s.prof) // cached network/profile only; no Helper calls
	return powerInput{seq: p.seq, ready: !p.suppressed && pl.active && s.lanGW.started && s.lanGW.forwarding == core.ForwardingOn, idle: s.st.GatewayKeepAwake, lid: s.st.GatewayKeepLidAwake && runtime.GOOS == "darwin", c: s.core, acquire: p.acquireIdle}
}
func (s *Service) publishPower(seq uint64, a, b api.GatewayPowerHold) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gatewayPower.seq == seq {
		s.gatewayPower.idleState, s.gatewayPower.lidState = a, b
	}
}
func (s *Service) powerCurrent(seq uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gatewayPower.seq == seq
}

type powerRetry struct {
	failures uint
	next     time.Time
}

func (r *powerRetry) fail(now time.Time) {
	r.failures++
	delay := 5 * time.Second
	for n := uint(1); n < r.failures && delay < 5*time.Minute; n++ {
		delay *= 2
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	r.next = now.Add(delay)
}
func (r *powerRetry) due(now time.Time) bool { return !now.Before(r.next) }

type retiredPower struct {
	lease  power.Lease
	lid    bool
	detail string
	retry  powerRetry
}
type powerWorker struct {
	seq                              uint64
	haveInput                        bool
	ready                            bool
	ctx                              context.Context
	cancel                           context.CancelFunc
	idle                             power.Lease
	lid                              core.GatewayLidLease
	idleState, lidState              api.GatewayPowerHold
	idleRetry, lidRetry, healthRetry powerRetry
	nextHealth                       time.Time
	healthy                          bool
	helperID, outdatedID             string
	retired                          []retiredPower
	now                              func() time.Time
}

func (w *powerWorker) clock() time.Time {
	if w.now != nil {
		return w.now()
	}
	return time.Now()
}
func leaseEnded(l power.Lease) bool {
	if l == nil {
		return false
	}
	select {
	case <-l.Done():
		return true
	default:
		return false
	}
}
func (w *powerWorker) retireAll() {
	if w.cancel != nil {
		w.cancel()
	}
	if w.idle != nil {
		w.retired = append(w.retired, retiredPower{lease: w.idle})
		w.idle = nil
	}
	if w.lid != nil {
		w.retired = append(w.retired, retiredPower{lease: w.lid, lid: true})
		w.lid = nil
	}
	w.idleState, w.lidState = api.GatewayPowerHold{}, api.GatewayPowerHold{}
}
func (w *powerWorker) releaseRetired(final bool) {
	keep := w.retired[:0]
	for _, r := range w.retired {
		if !final && !r.retry.due(w.clock()) {
			keep = append(keep, r)
			if r.lid {
				w.lidState = api.GatewayPowerHold{Held: true, Reason: "restore_failed", Detail: r.detail}
			}
			continue
		}
		if err := r.lease.Close(); err != nil {
			r.retry.fail(w.clock())
			r.detail = shortError(err)
			keep = append(keep, r)
			if r.lid {
				w.lidState = api.GatewayPowerHold{Held: true, Reason: "restore_failed", Detail: shortError(err)}
			}
		}
	}
	w.retired = keep
	if !w.pendingLid() && w.lid == nil && w.lidState.Reason == "restore_failed" {
		w.lidState = api.GatewayPowerHold{}
	}
}
func (w *powerWorker) pendingLid() bool {
	for _, r := range w.retired {
		if r.lid {
			return true
		}
	}
	return false
}
func (w *powerWorker) epoch(ctx context.Context, s *Service, in powerInput) {
	w.retireAll()
	for i := range w.retired {
		w.retired[i].retry = powerRetry{}
	}
	w.seq, w.haveInput, w.ready = in.seq, true, in.ready
	w.idleRetry, w.lidRetry, w.healthRetry = powerRetry{}, powerRetry{}, powerRetry{}
	w.nextHealth = time.Time{}
	w.healthy = false
	w.ctx, w.cancel = context.WithCancel(ctx)
	s.mu.Lock()
	if s.gatewayPower.seq == in.seq {
		s.gatewayPower.cancel = w.cancel
	} else {
		w.cancel()
	}
	s.mu.Unlock()
}

// step never holds Service.mu across an OS operation, health probe, acquire
// or release. The published generation check discards stale completions.
func (w *powerWorker) step(ctx context.Context, s *Service) {
	in := s.powerInput()
	if !w.haveInput || w.seq != in.seq || w.ready != in.ready {
		w.epoch(ctx, s, in)
	}
	w.releaseRetired(false)
	defer func() { s.publishPower(in.seq, w.idleState, w.lidState) }()
	if !in.ready || (!in.idle && !in.lid) || w.ctx.Err() != nil {
		return
	}
	now := w.clock()
	if !now.Before(w.nextHealth) && w.healthRetry.due(now) {
		hctx, cancel := context.WithTimeout(w.ctx, 2*time.Second)
		var h core.GatewayPowerHealth
		var err error
		if p, ok := in.c.(core.GatewayPowerHealthSource); ok {
			h, err = p.GatewayPowerHealth(hctx)
		} else {
			h.Running = in.c.Running()
		}
		cancel()
		if !s.powerCurrent(in.seq) || w.ctx.Err() != nil {
			return
		}
		if err != nil {
			w.healthRetry.fail(w.clock())
			w.healthy = false
		} else {
			w.healthRetry = powerRetry{}
			if w.healthy != h.Running {
				w.idleRetry, w.lidRetry = powerRetry{}, powerRetry{}
			}
			w.nextHealth = w.clock().Add(powerPoll)
			w.healthy = h.Running
			if h.Identity != w.helperID {
				w.helperID = h.Identity
				w.outdatedID = ""
				for i := range w.retired {
					w.retired[i].retry = powerRetry{}
				}
				w.releaseRetired(false)
				w.lidRetry, w.idleRetry = powerRetry{}, powerRetry{}
			}
			if h.Sleep.Reason != "" {
				w.lidState = api.GatewayPowerHold{Held: h.Sleep.Held, Reason: h.Sleep.Reason, Detail: h.Sleep.Detail}
			}
		}
	}
	if !w.healthy {
		if in.idle && w.idleState.Reason == "" {
			w.idleState.Reason = "gateway_inactive"
		}
		if in.lid && w.lidState.Reason == "" {
			w.lidState.Reason = "gateway_inactive"
		}
		// Cancel the old connection immediately; the Helper restores on EOF.
		// A new epoch is used for subsequent health checks, not a canceled ctx.
		if w.idle != nil || w.lid != nil {
			w.retireAll()
			w.ctx, w.cancel = context.WithCancel(ctx)
			s.mu.Lock()
			if s.gatewayPower.seq == in.seq {
				s.gatewayPower.cancel = w.cancel
			} else {
				w.cancel()
			}
			s.mu.Unlock()
			w.releaseRetired(false)
		}
		return
	}
	if leaseEnded(w.idle) {
		w.retired = append(w.retired, retiredPower{lease: w.idle})
		w.idle = nil
		w.idleRetry.fail(w.clock())
		w.idleState = api.GatewayPowerHold{Reason: "failed", Detail: "idle sleep inhibitor exited"}
	}
	if leaseEnded(w.lid) {
		w.retired = append(w.retired, retiredPower{lease: w.lid, lid: true})
		w.lid = nil
		w.lidRetry.fail(w.clock())
		w.lidState = api.GatewayPowerHold{Reason: "failed", Detail: "Helper sleep connection ended"}
	}
	if in.idle && w.idle == nil && w.idleRetry.due(w.clock()) {
		acquire := in.acquire
		if acquire == nil {
			acquire = power.AcquireIdle
		}
		l, err := acquire()
		if w.ctx.Err() != nil || !s.powerCurrent(in.seq) {
			if l != nil {
				_ = l.Close()
			}
			return
		}
		if err != nil {
			w.idleRetry.fail(w.clock())
			w.idleState = api.GatewayPowerHold{Reason: "failed", Detail: shortError(err)}
			if errors.Is(err, power.ErrUnsupported) {
				w.idleState.Reason = "unsupported"
			}
		} else {
			w.idle = l
			w.idleRetry = powerRetry{}
			w.idleState = api.GatewayPowerHold{Held: true}
			// Even a stalled worker cannot delay the native handle's release on stop.
			go func(ctx context.Context, l power.Lease) {
				select {
				case <-ctx.Done():
					_ = l.Close()
				case <-l.Done():
				}
			}(w.ctx, l)
		}
	}
	if in.lid && w.lid == nil && !w.pendingLid() && w.lidRetry.due(w.clock()) {
		id := w.helperID
		if id == "" {
			id = "unversioned"
		}
		if w.outdatedID == id {
			w.lidState = api.GatewayPowerHold{Reason: "helper_outdated"}
			return
		}
		var l core.GatewayLidLease
		var err error
		if k, ok := in.c.(core.GatewayLidKeeper); ok {
			l, err = k.KeepGatewayLid(w.ctx)
		} else {
			err = core.ErrHelperTooOld
		}
		if w.ctx.Err() != nil || !s.powerCurrent(in.seq) {
			if l != nil {
				w.retired = append(w.retired, retiredPower{lease: l, lid: true})
			}
			return
		}
		if err != nil {
			w.lidRetry.fail(w.clock())
			w.lidState = api.GatewayPowerHold{Reason: "failed", Detail: shortError(err)}
			if errors.Is(err, core.ErrHelperTooOld) {
				w.outdatedID = id
				w.lidState.Reason = "helper_outdated"
			}
		} else {
			w.lid = l
			w.lidRetry = powerRetry{}
			v := l.State()
			w.lidState = api.GatewayPowerHold{Held: v.Held, Reason: v.Reason, Detail: v.Detail}
		}
	}
}
func (s *Service) WatchGatewayPower(ctx context.Context) {
	if s.mobile() {
		return
	}
	s.mu.Lock()
	p := &s.gatewayPower
	if p.watching {
		s.mu.Unlock()
		return
	}
	p.watching = true
	if p.wake == nil {
		p.wake = make(chan struct{}, 1)
	}
	wake := p.wake
	s.mu.Unlock()
	w := &powerWorker{}
	defer func() {
		w.retireAll()
		w.releaseRetired(true)
		s.mu.Lock()
		s.gatewayPower.cancel = nil
		s.gatewayPower.watching = false
		s.gatewayPower.idleState, s.gatewayPower.lidState = w.idleState, w.lidState
		s.mu.Unlock()
	}()
	t := time.NewTicker(powerPoll)
	defer t.Stop()
	for {
		w.step(ctx, s)
		var idle, lid <-chan struct{}
		if w.idle != nil {
			idle = w.idle.Done()
		}
		if w.lid != nil {
			lid = w.lid.Done()
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-t.C:
		case <-idle:
		case <-lid:
		}
	}
}

func (s *Service) SetGatewayPower(q api.GatewayPowerSet) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mobile() || !lanGatewaySupported() {
		return api.Change{}, errorf(api.CodeUnsupported, "", "gateway sleep settings are only available on computers")
	}
	if q.KeepAwake == nil && q.KeepLidAwake == nil {
		return api.Change{}, errorf(api.CodeBadRequest, "", "set keep_awake or keep_lid_awake")
	}
	if q.KeepLidAwake != nil && *q.KeepLidAwake && runtime.GOOS != "darwin" {
		return api.Change{}, errorf(api.CodeUnsupported, "", "closed-lid sleep control is macOS only")
	}
	a, b := s.st.GatewayKeepAwake, s.st.GatewayKeepLidAwake
	if q.KeepAwake != nil {
		a = *q.KeepAwake
	}
	if q.KeepLidAwake != nil {
		b = *q.KeepLidAwake
	}
	ch := api.Change{DryRun: q.DryRun, Revision: s.rev, Changed: a != s.st.GatewayKeepAwake || b != s.st.GatewayKeepLidAwake, Summary: "gateway sleep preferences updated", SummaryCode: api.SumGatewayPower}
	if b {
		ch.Warnings = append(ch.Warnings, "Closed-lid operation is system-wide, increases heat and battery use. Never put a running Mac in a bag.")
	}
	if q.DryRun || !ch.Changed {
		return ch, nil
	}
	s.st.GatewayKeepAwake, s.st.GatewayKeepLidAwake = a, b
	s.saveState()
	s.syncGatewayPowerLocked()
	ch.Applied = true
	return ch, nil
}

package daemon

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// trafficState keeps one-second samples of the core's byte counters.
type trafficState struct {
	mu        sync.Mutex
	lastAt    time.Time
	lastUp    int64
	lastDown  int64
	upBPS     int64
	downBPS   int64
	upTotal   int64
	downTotal int64
	history   []api.TrafficPoint // newest last, at most historyLen
}

const historyLen = 60

func (t *trafficState) add(now time.Time, up, down int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.lastAt.IsZero() && up >= t.lastUp && down >= t.lastDown {
		dt := now.Sub(t.lastAt).Seconds()
		if dt > 0 {
			t.upBPS = int64(float64(up-t.lastUp) / dt)
			t.downBPS = int64(float64(down-t.lastDown) / dt)
		}
	} else {
		t.upBPS, t.downBPS = 0, 0
	}
	t.lastAt, t.lastUp, t.lastDown = now, up, down
	t.upTotal, t.downTotal = up, down
	t.history = append(t.history, api.TrafficPoint{Up: t.upBPS, Down: t.downBPS})
	if len(t.history) > historyLen {
		t.history = t.history[len(t.history)-historyLen:]
	}
}

func (t *trafficState) reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	// Reset fields one by one: overwriting the struct would also replace
	// the (locked) mutex.
	t.lastAt, t.lastUp, t.lastDown = time.Time{}, 0, 0
	t.upBPS, t.downBPS, t.upTotal, t.downTotal = 0, 0, 0, 0
	t.history = nil
}

// SampleTraffic records the core's counters every second until ctx ends.
func (s *Service) SampleTraffic(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			st, ok := s.core.(core.Stats)
			if !ok || !s.core.Running() {
				s.traffic.reset()
				continue
			}
			up, down, err := st.Totals()
			if err != nil {
				continue
			}
			s.traffic.add(now, up, down)
		}
	}
}

// Traffic reports current speeds and totals.
func (s *Service) Traffic() api.Traffic {
	t := &s.traffic
	// Asked before t.mu: in enhanced mode it is a call to the Linker Helper,
	// which can stall, and the sampler needs t.mu meanwhile.
	running := s.core.Running()
	t.mu.Lock()
	out := api.Traffic{Running: running, UpBPS: t.upBPS, DownBPS: t.downBPS,
		UpTotal: t.upTotal, DownTotal: t.downTotal, History: append([]api.TrafficPoint{}, t.history...)}
	t.mu.Unlock()
	if st, ok := s.core.(core.Stats); ok && out.Running {
		if up, down, err := st.Totals(); err == nil {
			out.UpTotal, out.DownTotal = up, down
		}
		if n, err := connectionCount(st); err == nil {
			out.Connections = n
		}
	}
	return out
}

// connectionCount counts open connections, without listing them when the
// core can (Traffic is read every second).
func connectionCount(st core.Stats) (int, error) {
	if cc, ok := st.(core.ConnCounter); ok {
		return cc.ConnectionCount()
	}
	list, err := st.Connections()
	return len(list), err
}

// Connections lists open connections, newest first.
func (s *Service) Connections() (api.ConnectionList, error) {
	st, ok := s.core.(core.Stats)
	if !ok {
		return api.ConnectionList{}, errorf(api.CodeUnsupported, "", "this core does not report connections")
	}
	if !s.core.Running() {
		return api.ConnectionList{}, actFirst(errorf(api.CodeUnavailable, "run `linker core start` first", "core is not running"))
	}
	conns, err := st.Connections()
	if err != nil {
		return api.ConnectionList{}, errorf(api.CodeUnavailable, "", "%v", err)
	}
	sort.Slice(conns, func(i, j int) bool { return conns[i].Start.After(conns[j].Start) })
	return api.ConnectionList{Connections: conns}, nil
}

// CloseConnections closes one connection, or all.
func (s *Service) CloseConnections(req api.CloseRequest) (api.Change, error) {
	st, ok := s.core.(core.Stats)
	if !ok || !s.core.Running() {
		return api.Change{}, reason(actFirst(errorf(api.CodeUnavailable, "run `linker core start` first", "core is not running")), api.ReasonCoreNotRunning)
	}
	if req.ID == "" && !req.All {
		return api.Change{}, errorf(api.CodeBadRequest, "pass id or all", "nothing to close")
	}
	if req.DryRun {
		conns, err := st.Connections()
		if err != nil {
			return api.Change{}, errorf(api.CodeInternal, "", "%v", err)
		}
		if req.All {
			return sum(api.SumConnClosedAll, "closed all connections").change(api.Change{DryRun: true}), nil
		}
		if !slices.ContainsFunc(conns, func(c core.Connection) bool { return c.ID == req.ID }) {
			return api.Change{}, errorf(api.CodeNotFound, "`linker conn list` shows open connections", "no connection %q", req.ID)
		}
		return sum(api.SumConnClosed, "closed connection %s", "id", req.ID).change(api.Change{DryRun: true}), nil
	}
	if err := st.CloseConnection(req.ID); err != nil {
		return api.Change{}, errorf(api.CodeNotFound, "", "%v", err)
	}
	sm := sum(api.SumConnClosed, "closed connection %s", "id", req.ID)
	if req.All {
		sm = sum(api.SumConnClosedAll, "closed all connections")
	}
	return sm.change(api.Change{Applied: true}), nil
}

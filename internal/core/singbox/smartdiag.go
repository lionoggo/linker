package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/core"
)

// smartDiagParallel members are probed at once by linker group probe.
const smartDiagParallel = 8

// ProbeGroup implements core.GroupProber.
func (c *Core) ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (core.GroupProbe, error) {
	b, err := c.running()
	if err != nil {
		return core.GroupProbe{}, err
	}
	ob, ok := b.Outbound().Outbound(group)
	if !ok {
		return core.GroupProbe{}, fmt.Errorf("no group %q", group)
	}
	sm, ok := ob.(*smart)
	if !ok {
		return core.GroupProbe{}, core.ErrNotSmart
	}
	addr := M.ParseSocksaddr(dest)
	if !addr.IsValid() || addr.Port == 0 {
		return core.GroupProbe{}, fmt.Errorf("dest %q: want host:port", dest)
	}
	return sm.diagnose(ctx, addr, dryRun), nil
}

// diagnose times reaching dest through every member that carries TCP,
// smartDiagParallel at a time, and says which member the group uses for
// it now and why. It changes nothing: the results are not recorded.
func (s *smart) diagnose(ctx context.Context, dest M.Socksaddr, dryRun bool) core.GroupProbe {
	host := dest.Fqdn
	key := smartDestKey(nil, dest)
	out := core.GroupProbe{Group: s.Tag(), Dest: dest.String(), Key: key, Kind: "tls", DryRun: dryRun}
	if dest.Port == 80 {
		out.Kind = "http"
	}
	s.mu.Lock()
	now := s.now()
	scores := s.destScoresLocked(key, now)
	out.Pick, out.PickReason = s.pickForLocked(key, scores, now)
	var members []int
	for i := range s.members {
		if s.carries(i, N.NetworkTCP) {
			members = append(members, i)
			out.Members = append(out.Members, core.GroupProbeMember{Member: s.tags[i], Score: int(scores[i].Score + 0.5), Down: scores[i].Down})
		}
	}
	s.mu.Unlock()
	if !dryRun {
		sem := make(chan struct{}, smartDiagParallel)
		var wg sync.WaitGroup
		for k, i := range members {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				took, err := s.measure(ctx, i, dest, host)
				if err != nil {
					out.Members[k].Error = probeError(err)
				} else {
					out.Members[k].MS = max(int(took.Milliseconds()), 1)
				}
			}()
		}
		wg.Wait()
		sort.SliceStable(out.Members, func(a, b int) bool {
			x, y := out.Members[a], out.Members[b]
			if (x.Error == "") != (y.Error == "") {
				return x.Error == ""
			}
			return x.Error == "" && x.MS < y.MS
		})
		if len(out.Members) > 0 && out.Members[0].Error == "" {
			out.Fastest = out.Members[0].Member
		}
	}
	return out
}

// destScoresLocked is how every member scores for destination key now.
func (s *smart) destScoresLocked(key string, now time.Time) []smartScore {
	group := s.scoresLocked(now)
	d := s.dests.peek(key)
	out := make([]smartScore, len(group))
	for i := range group {
		if d != nil {
			out[i] = smartDestScore(group[i], d.hist[i], now)
		} else {
			out[i] = group[i]
		}
	}
	return out
}

// pickForLocked is the member the next TCP connection to key would start
// on, and why (plan, without changing anything).
func (s *smart) pickForLocked(key string, scores []smartScore, now time.Time) (string, string) {
	d := s.dests.peek(key)
	if d == nil || d.cur < 0 || d.cur >= len(s.members) {
		if s.cur < 0 {
			return "", "no connection to it yet, and the group has no member yet: the first connection races up to four members"
		}
		return s.tags[s.cur], "no connection to it yet: it starts on the group's member"
	}
	ago := now.Sub(d.switched).Round(time.Second)
	if next, move := smartDecide(d.cur, scores, now, d.switched); next >= 0 && next != d.cur && (move != smartBetter || !d.probed()) {
		return s.tags[next], fmt.Sprintf("on %s for %s; the next connection moves it to %s: %s", s.tags[d.cur], ago, s.tags[next], smartMoveWhy(move))
	}
	why := fmt.Sprintf("on %s for %s", s.tags[d.cur], ago)
	if sc := scores[d.cur]; sc.Down {
		why += "; down for it (" + sc.Why + "), so connections race the others"
	}
	if h := d.probe[d.cur]; h != nil && len(h.results) > 0 {
		if r := h.results[len(h.results)-1]; r.ok {
			why += fmt.Sprintf("; its last probe there took %d ms", r.ms)
		} else {
			why += "; its last probe there failed"
		}
	}
	return s.tags[d.cur], why
}

// probeError says briefly why a probe failed, without addresses.
func probeError(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "closed with no answer (the line did not reach it)"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	}
	msg := err.Error()
	for _, k := range []string{"certificate", "x509", "tls:"} {
		if i := strings.Index(msg, k); i >= 0 {
			return msg[i:]
		}
	}
	for _, k := range []string{"EOF", "reset", "refused", "timeout", "i/o timeout"} {
		if strings.Contains(msg, k) {
			return k
		}
	}
	return "failed"
}

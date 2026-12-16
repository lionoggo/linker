package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// Speed-picked groups (Group.Pick "speed") stay on the member that
// downloads fastest. Latency alone misleads: a line can answer a tiny test
// quickly and still be slow for real pages. Each check tests latency of
// every member, switches to the quickest at once, then downloads
// SpeedBytes through the quickest few and keeps the fastest.
var (
	SpeedURLs  = []string{"https://speed.cloudflare.com/__down?bytes=1048576", "http://cachefly.cachefly.net/1mb.test"}
	SpeedBytes = int64(1 << 20)
	SpeedTop   = 4
	SpeedEvery = time.Hour
)

type speedState struct {
	mu     sync.Mutex
	path   string
	speeds map[string]api.Speed
	groups map[string]string
	last   time.Time
	dirty  bool
	kick   chan struct{}
}

func (st *speedState) load(path string) {
	st.path = path
	st.speeds = map[string]api.Speed{}
	st.kick = make(chan struct{}, 1)
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st.speeds)
	}
}

func (st *speedState) saveLocked() {
	if st.path == "" {
		return
	}
	b, _ := json.MarshalIndent(st.speeds, "", "  ")
	_ = os.MkdirAll(filepath.Dir(st.path), 0o700)
	_ = os.WriteFile(st.path, b, 0o600)
}

// markDirty asks for a pick as soon as possible (core started or reloaded).
func (st *speedState) markDirty() {
	st.mu.Lock()
	st.dirty = true
	st.mu.Unlock()
	select {
	case st.kick <- struct{}{}:
	default:
	}
}

// bestKnown is the member to start a speed-picked group on before this
// run has measured anything: the fastest measured earlier (results are
// kept on disk), else the first member that ever answered. Never simply the
// first member, which may be a slow or dead line.
func (s *Service) bestKnown(members []string) string {
	s.speed.mu.Lock()
	defer s.speed.mu.Unlock()
	best, bestBPS := "", int64(0)
	for _, m := range members {
		if sp, ok := s.speed.speeds[m]; ok && sp.Error == "" && sp.BPS > bestBPS {
			best, bestBPS = m, sp.BPS
		}
	}
	if best != "" {
		return best
	}
	regions := s.regions.get()
	for _, m := range members {
		if r, ok := regions[m]; ok && r.Country != "" && r.Error == "" {
			return m
		}
	}
	return ""
}

// startSelections is s.st.Selected, with speed-picked groups whose saved
// member is missing (never picked, or renamed by a subscription update)
// started on the best known member. Callers hold s.mu.
func (s *Service) startSelections(r *profile.Resolved) map[string]string {
	sel := map[string]string{}
	for k, v := range s.st.Selected {
		sel[k] = v
	}
	for _, g := range r.Groups {
		if g.Pick != profile.PickSpeed || slices.Contains(g.Members, sel[g.Name]) {
			continue
		}
		if m := s.bestKnown(g.Members); m != "" {
			sel[g.Name] = m
			s.event("select", "%s starts on %s (best known; its saved line %q is gone)", g.Name, m, s.st.Selected[g.Name])
		}
	}
	return sel
}

// Speeds returns the last measurements.
func (s *Service) Speeds() api.SpeedPick {
	s.speed.mu.Lock()
	defer s.speed.mu.Unlock()
	out := api.SpeedPick{Groups: map[string]string{}, Speeds: map[string]api.Speed{}}
	for k, v := range s.speed.groups {
		out.Groups[k] = v
	}
	for k, v := range s.speed.speeds {
		out.Speeds[k] = v
	}
	return out
}

// moveGroup selects member in a speed-picked group, remembers it, and
// moves open connections off the previous member.
func (s *Service) moveGroup(group, member, why string) {
	if err := s.core.Select(group, member); err != nil {
		s.event("select", "%s → %s failed: %v", group, member, err)
		return
	}
	s.mu.Lock()
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	prev := s.st.Selected[group]
	s.st.Selected[group] = member
	s.saveState()
	s.mu.Unlock()
	if prev == member {
		return
	}
	n := s.closeConns(func(c core.Connection) bool {
		return through(group)(c) && !slices.Contains(c.Chain, member)
	})
	s.event("select", "%s → %s (%s); moved %d open connections", group, member, why, n)
}

// PickBySpeed measures and moves every speed-picked group to its fastest
// member.
func (s *Service) PickBySpeed(ctx context.Context) (api.SpeedPick, error) {
	return s.pickBySpeed(ctx, false)
}

// PreviewSpeedPicks measures like PickBySpeed and says which line each
// speed-picked group would take, moving none (POST /v1/speed dry_run).
func (s *Service) PreviewSpeedPicks(ctx context.Context) (api.SpeedPick, error) {
	return s.pickBySpeed(ctx, true)
}

func (s *Service) pickBySpeed(ctx context.Context, dry bool) (api.SpeedPick, error) {
	dl, ok := s.core.(core.Downloader)
	if !ok {
		return api.SpeedPick{}, errorf(api.CodeUnsupported, "", "this core cannot measure download speed")
	}
	if !s.core.Running() {
		return api.SpeedPick{}, actFirst(errorf(api.CodeUnavailable, "turn Linker on first", "Linker is off"))
	}
	s.mu.Lock()
	r, err := s.resolve(s.prof)
	testURL := s.prof.TestURL
	s.mu.Unlock()
	if err != nil {
		return api.SpeedPick{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	measured := map[string]api.Speed{}
	picks := map[string]string{}
	for _, g := range r.Groups {
		if g.Pick != profile.PickSpeed {
			continue
		}
		var cands []string
		for _, m := range g.Members {
			if m != profile.PolicyDirect && m != profile.PolicyReject {
				cands = append(cands, m)
			}
		}
		if len(cands) == 0 {
			continue
		}
		delays, err := s.core.Test(ctx, cands, testURL, 4*time.Second)
		if err != nil {
			s.event("speed", "%s: latency test failed: %v", g.Name, err)
			continue
		}
		var up []core.Delay
		for _, d := range delays {
			if d.Error == "" && d.MS > 0 {
				up = append(up, d)
			}
		}
		if len(up) == 0 {
			s.event("speed", "%s: none of %d lines answered; staying put", g.Name, len(cands))
			continue
		}
		sort.Slice(up, func(i, j int) bool { return up[i].MS < up[j].MS })
		// Leave a line that no longer answers right away, before the
		// slower download checks.
		s.mu.Lock()
		cur := s.st.Selected[g.Name]
		s.mu.Unlock()
		if !dry && !slices.ContainsFunc(up, func(d core.Delay) bool { return d.Name == cur }) {
			s.moveGroup(g.Name, up[0].Name, fmt.Sprintf("current line did not answer; quickest answer %d ms", up[0].MS))
		}
		if len(up) > SpeedTop {
			up = up[:SpeedTop]
		}
		best, bestBPS := up[0].Name, int64(-1)
		var report []string
		for _, d := range up {
			sp, ok := measured[d.Name]
			if !ok {
				sp = measureSpeed(ctx, dl, d.Name)
				sp.MS = d.MS
				measured[d.Name] = sp
			}
			if sp.Error != "" {
				report = append(report, fmt.Sprintf("%s failed (%s)", d.Name, sp.Error))
			} else {
				report = append(report, fmt.Sprintf("%s %d KB/s", d.Name, sp.BPS/1024))
			}
			if sp.BPS > bestBPS {
				best, bestBPS = d.Name, sp.BPS
			}
		}
		if !s.core.Running() {
			// The core stopped or moved (enhanced mode switching) while we
			// measured: these failures say nothing about the lines. A new
			// check follows the next start.
			s.event("speed", "%s: the core stopped or switched during the check; results discarded", g.Name)
			return s.Speeds(), nil
		}
		s.event("speed", "%s: %d of %d lines answered; downloads: %s", g.Name, len(delays)-countErr(delays), len(cands), strings.Join(report, ", "))
		picks[g.Name] = best
		if !dry {
			s.moveGroup(g.Name, best, fmt.Sprintf("fastest download, %d KB/s", bestBPS/1024))
		}
	}
	s.speed.mu.Lock()
	for k, v := range measured {
		if strings.Contains(v.Error, core.ErrNotRunning.Error()) {
			continue // not the line's fault
		}
		s.speed.speeds[k] = v
	}
	s.speed.saveLocked()
	if dry {
		s.speed.mu.Unlock()
		return api.SpeedPick{Groups: picks, Speeds: measured, DryRun: true}, nil
	}
	s.speed.groups = picks
	s.speed.last = time.Now()
	s.speed.mu.Unlock()
	return s.Speeds(), nil
}

func countErr(ds []core.Delay) int {
	n := 0
	for _, d := range ds {
		if d.Error != "" || d.MS == 0 {
			n++
		}
	}
	return n
}

func measureSpeed(ctx context.Context, dl core.Downloader, node string) api.Speed {
	sp := api.Speed{CheckedAt: time.Now().UTC()}
	var lastErr error
	for _, u := range SpeedURLs {
		dctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		n, took, err := dl.Download(dctx, node, u, SpeedBytes)
		cancel()
		if err == nil && n > 0 && took > 0 {
			sp.BPS = int64(float64(n) / took.Seconds())
			return sp
		}
		lastErr = err
	}
	if lastErr != nil {
		sp.Error = shortError(lastErr)
	}
	return sp
}

// PickBySpeedLoop picks right after the core starts or reloads (a couple of
// seconds later, once it is up), and hourly, while any speed-picked group
// exists. It costs about SpeedTop MB a run.
func (s *Service) PickBySpeedLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.speed.kick:
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
		if !s.core.Running() {
			continue
		}
		s.speed.mu.Lock()
		due := s.speed.dirty || time.Since(s.speed.last) > SpeedEvery
		s.speed.dirty = false
		s.speed.mu.Unlock()
		if !due {
			continue
		}
		s.mu.Lock()
		has := slices.ContainsFunc(s.prof.Groups, func(g profile.Group) bool { return g.Pick == profile.PickSpeed })
		s.mu.Unlock()
		if !has {
			s.speed.mu.Lock()
			s.speed.last = time.Now()
			s.speed.mu.Unlock()
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		_, _ = s.PickBySpeed(pctx)
		cancel()
	}
}

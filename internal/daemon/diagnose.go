package daemon

import (
	"context"
	"net"
	"slices"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
)

// LocalTargets are dialed directly (never through a node) to measure this
// computer's own connection: public DNS servers that answer on 443 in and
// outside mainland China. The first that answers is used (localTargets
// orders them).
var LocalTargets = []string{"223.5.5.5:443", "119.29.29.29:443", "1.1.1.1:443", "8.8.8.8:443"}

// chinaTargets are the ones far away for everyone else; russiaTargets is
// Yandex DNS.
var chinaTargets, russiaTargets = LocalTargets[:2:2], []string{"77.88.8.8:443"}

// localTargets puts the servers near the person first, by the countries
// whose sites the profile sends directly: a server across the world would
// make a good network look slow.
func localTargets(direct []string) []string {
	if len(direct) == 0 || slices.Contains(direct, region.China) {
		return LocalTargets
	}
	var near, far []string
	if slices.Contains(direct, region.Russia) {
		near = append(near, russiaTargets...)
	}
	for _, t := range LocalTargets {
		if slices.Contains(chinaTargets, t) {
			far = append(far, t)
		} else {
			near = append(near, t)
		}
	}
	return append(near, far...)
}

// Thresholds for "unstable".
const (
	localLossPct  = 20
	localAvgMS    = 250
	localJitterMS = 60
	lineLossPct   = 34
	lineJitterMS  = 300
	lineAvgMS     = 1500
)

// Diagnose checks the local network and, when Linker is on, the node in
// use, and says which one is the problem.
func (s *Service) Diagnose(ctx context.Context) (api.Diagnosis, error) {
	d, err := s.diagnose(ctx)
	if err == nil {
		s.mu.Lock()
		s.lastDiagnosis = &d
		s.mu.Unlock()
	}
	return d, err
}

func (s *Service) diagnose(ctx context.Context) (api.Diagnosis, error) {
	d := api.Diagnosis{CheckedAt: time.Now().UTC()}
	d.Local = s.probeLocal(ctx)
	if d.Local.Samples > 0 && d.Local.Lost == d.Local.Samples {
		d.Verdict = "offline"
		return d, nil
	}
	if !s.core.Running() {
		d.Verdict = "off"
		if d.Local.Bad {
			d.Verdict = "local"
		}
		return d, nil
	}
	s.mu.Lock()
	node, testURL := s.currentNodeLocked(), s.prof.TestURL
	s.mu.Unlock()
	if node != "" && node != profile.PolicyDirect && node != profile.PolicyReject {
		p := s.probeLine(ctx, node, testURL)
		d.Node, d.Line = node, &p
	}
	switch {
	case d.Local.Bad:
		d.Verdict = "local"
	case d.Line != nil && d.Line.Bad:
		d.Verdict = "line"
	default:
		d.Verdict = "ok"
	}
	return d, nil
}

// currentNodeLocked follows the main (first select) group to the node in use.
func (s *Service) currentNodeLocked() string {
	groups, err := s.groupsLocked()
	if err != nil {
		return ""
	}
	for _, g := range groups {
		if g.Type == profile.GroupSelect {
			if g.Now != "" {
				return g.Now
			}
			return g.Selected
		}
	}
	return ""
}

func (s *Service) probeLocal(ctx context.Context) api.Probe {
	dial := func(target string, timeout time.Duration) (time.Duration, error) {
		start := time.Now()
		c, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "tcp", target)
		if err != nil {
			return 0, err
		}
		c.Close()
		return time.Since(start), nil
	}
	s.mu.Lock()
	targets := localTargets(localDirect(s.prof))
	s.mu.Unlock()
	target := ""
	for _, t := range targets {
		if _, err := dial(t, 2*time.Second); err == nil {
			target = t
			break
		}
	}
	p := api.Probe{Target: target}
	if target == "" {
		p.Samples, p.Lost, p.Bad = len(targets), len(targets), true
		return p
	}
	var ms []int
	for i := 0; i < 10 && ctx.Err() == nil; i++ {
		p.Samples++
		if d, err := dial(target, 1500*time.Millisecond); err == nil {
			ms = append(ms, int(d.Milliseconds()))
		} else {
			p.Lost++
		}
		time.Sleep(120 * time.Millisecond)
	}
	summarize(&p, ms)
	p.Bad = p.Lost*100 >= localLossPct*p.Samples || p.AvgMS > localAvgMS || p.JitterMS > localJitterMS
	return p
}

func (s *Service) probeLine(ctx context.Context, node, url string) api.Probe {
	p := api.Probe{Target: node}
	var ms []int
	for i := 0; i < 6 && ctx.Err() == nil; i++ {
		p.Samples++
		res, err := s.core.Test(ctx, []string{node}, url, 4*time.Second)
		if err != nil || len(res) == 0 || res[0].Error != "" || res[0].MS == 0 {
			p.Lost++
			continue
		}
		ms = append(ms, res[0].MS)
	}
	summarize(&p, ms)
	p.Bad = p.Lost*100 >= lineLossPct*p.Samples || p.JitterMS > lineJitterMS || p.AvgMS > lineAvgMS
	return p
}

// summarize fills the average and jitter (mean absolute change between
// consecutive successful samples).
func summarize(p *api.Probe, ms []int) {
	if len(ms) == 0 {
		return
	}
	sum, jit := 0, 0
	for i, v := range ms {
		sum += v
		if i > 0 {
			d := v - ms[i-1]
			if d < 0 {
				d = -d
			}
			jit += d
		}
	}
	p.AvgMS = sum / len(ms)
	if len(ms) > 1 {
		p.JitterMS = jit / (len(ms) - 1)
	}
}

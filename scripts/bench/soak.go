//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// cmdSoak runs one core for a long time under steady traffic, taking the
// link down and up now and then, and reports crashes, failed requests and
// how fast memory grows.
func cmdSoak(args []string) error {
	o, err := parseOptions("soak", args)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("needs root (make bench runs it with sudo)")
	}
	if len(o.clients) != 1 {
		o.clients = []string{"linker"}
	}
	o.tun = false
	e, cleanup, err := setup(o)
	if err != nil {
		return err
	}
	defer cleanup()
	name := o.clients[0]
	if strings.HasPrefix(name, "sing-box") {
		lc := newCore(e, "linker").(*linkerCore)
		lc.dir = filepath.Join(e.dir, "compile")
		if err := lc.prepare(profileSpec{large: true, proto: "ss"}); err != nil {
			return err
		}
	}
	c := newCore(e, name)
	p := profileSpec{large: true, proto: "ss"}
	if err := c.prepare(p); err != nil {
		return err
	}
	var rep struct {
		Client      string       `json:"client"`
		Version     string       `json:"version"`
		Duration    string       `json:"duration"`
		Crashes     []string     `json:"crashes"`
		Requests    int64        `json:"requests"`
		Failed      int64        `json:"failed"`
		Flaps       int          `json:"link_flaps"`
		SlopeMBph   float64      `json:"memory_slope_mb_per_hour"`
		FDSlope     float64      `json:"fd_slope_per_hour"`
		ThreadSlope float64      `json:"thread_slope_per_hour"`
		GoSlope     *float64     `json:"goroutine_slope_per_hour,omitempty"`
		Samples     []soakSample `json:"rss"`
		IperfFails  int          `json:"iperf_failures"`
	}
	rep.Client, rep.Version, rep.Duration = name, c.version(), o.duration.String()
	start := func() error {
		t0 := time.Now()
		if err := c.start(p); err != nil {
			return err
		}
		_, err := waitFirst(byName, t0, time.Minute, c.alive)
		return err
	}
	if err := start(); err != nil {
		return err
	}
	defer c.stop()
	t0 := time.Now()
	end := t0.Add(o.duration)
	var down atomic.Int64 // unix nanos until which failures are the flap's
	var reqs, fails atomic.Int64
	stop := make(chan struct{})
	// Steady requests: 20 a second, each on a new connection.
	go func() {
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			go func() {
				_, _, err := httpGet(true, originHost, "/1k", 10*time.Second)
				if time.Now().UnixNano() < down.Load() {
					return
				}
				reqs.Add(1)
				if err != nil {
					fails.Add(1)
				}
			}()
		}
	}()
	// Steady bulk traffic: 20 Mbit/s download in 10-minute iperf3 runs.
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			e.fwd.reset()
			argv := []string{"iperf3", "-c", "127.0.0.1", "-p", fmt.Sprint(fwdPort), "-R", "-b", "20M", "-t", "600"}
			if err := exec.Command(argv[0], argv[1:]...).Run(); err != nil && time.Now().UnixNano() >= down.Load() {
				rep.IperfFails++
				time.Sleep(5 * time.Second)
			}
		}
	}()
	flapEvery, sampleEvery := 15*time.Minute, time.Minute
	nextFlap := t0.Add(flapEvery)
	for time.Now().Before(end) {
		time.Sleep(sampleEvery)
		if err := c.alive(); err != nil {
			rep.Crashes = append(rep.Crashes, fmt.Sprintf("%s: %v", time.Since(t0).Round(time.Second), err))
			logf("soak: %v; starting it again", err)
			c.stop()
			if err := start(); err != nil {
				return fmt.Errorf("restart after a crash: %v", err)
			}
		}
		pids := c.pids()
		s := soakSample{At: time.Since(t0).Minutes(), RSSMB: round3(rssMB(pids)), FDs: openFDs(pids), Threads: threads(pids), Goroutines: -1}
		if g, ok := c.(goroutineCounter); ok {
			if n, err := g.goroutines(); err == nil {
				s.Goroutines = n
			}
		}
		rep.Samples = append(rep.Samples, s)
		if time.Now().After(nextFlap) {
			// The link goes down for 10 s; requests failing then, and for
			// 20 s after, are the flap's, not the core's.
			down.Store(time.Now().Add(30 * time.Second).UnixNano())
			_ = sh("ip", "link", "set", "bc0", "down")
			time.Sleep(10 * time.Second)
			_ = sh("ip", "link", "set", "bc0", "up")
			_ = exec.Command("ip", "route", "replace", "default", "via", gatewayIP, "dev", "bc0").Run()
			rep.Flaps++
			nextFlap = time.Now().Add(flapEvery)
		}
	}
	close(stop)
	rep.Requests, rep.Failed = reqs.Load(), fails.Load()
	// Memory slope: least squares over the samples after the first hour
	// (or the second half of a shorter soak), in MB per hour.
	// Open files, threads and goroutines the same way: a count that keeps
	// climbing under steady traffic is a leak even when memory hides it.
	skip := 60.0
	if o.duration < 2*time.Hour {
		skip = o.duration.Minutes() / 2
	}
	trend := func(v func(soakSample) float64) float64 {
		var xs, ys []float64
		for _, s := range rep.Samples {
			if y := v(s); s.At >= skip && y >= 0 {
				xs, ys = append(xs, s.At/60), append(ys, y)
			}
		}
		return round3(slope(xs, ys))
	}
	rep.SlopeMBph = trend(func(s soakSample) float64 { return s.RSSMB })
	rep.FDSlope = trend(func(s soakSample) float64 { return float64(s.FDs) })
	rep.ThreadSlope = trend(func(s soakSample) float64 { return float64(s.Threads) })
	if _, ok := c.(goroutineCounter); ok {
		g := trend(func(s soakSample) float64 { return float64(s.Goroutines) })
		rep.GoSlope = &g
	}
	b, _ := json.MarshalIndent(rep, "", " ")
	if err := os.WriteFile(filepath.Join(o.out, "soak.json"), b, 0o644); err != nil {
		return err
	}
	md := fmt.Sprintf("| Soak (%s, %s) | |\n|---|---|\n| Crashes | %d |\n| Requests | %d |\n| Failed requests (outside link flaps) | %d |\n| Link flaps | %d |\n| iperf3 runs that failed | %d |\n| Memory slope | %s MB/hour |\n| Memory at the end | %s MB |\n| Open files: slope, at the end | %s/hour, %d |\n| Threads: slope, at the end | %s/hour, %d |\n",
		name, o.duration, len(rep.Crashes), rep.Requests, rep.Failed, rep.Flaps, rep.IperfFails, fmtNum(rep.SlopeMBph), fmtNum(lastRSS(rep.Samples)),
		fmtNum(rep.FDSlope), last(rep.Samples).FDs, fmtNum(rep.ThreadSlope), last(rep.Samples).Threads)
	if rep.GoSlope != nil {
		md += fmt.Sprintf("| Goroutines: slope, at the end | %s/hour, %d |\n", fmtNum(*rep.GoSlope), last(rep.Samples).Goroutines)
	}
	if len(rep.Crashes) > 0 {
		md += "\nCrashes:\n- " + strings.Join(rep.Crashes, "\n- ") + "\n"
	}
	logf("soak done: %d crashes, %d of %d requests failed, memory %s MB/hour", len(rep.Crashes), rep.Failed, rep.Requests, fmtNum(rep.SlopeMBph))
	return os.WriteFile(filepath.Join(o.out, "soak.md"), []byte(md), 0o644)
}

type soakSample struct {
	At      float64 `json:"minutes"`
	RSSMB   float64 `json:"rss_mb"`
	FDs     int     `json:"fds"`
	Threads int     `json:"threads"`
	// Goroutines is -1 for a core that does not say (only Linker does).
	Goroutines int `json:"goroutines"`
}

func lastRSS(s []soakSample) float64 { return last(s).RSSMB }

func last(s []soakSample) soakSample {
	if len(s) == 0 {
		return soakSample{Goroutines: -1}
	}
	return s[len(s)-1]
}

// goroutineCounter is a core that reports its goroutines.
type goroutineCounter interface {
	goroutines() (int, error)
}

// openFDs counts the processes' open files (sockets included).
func openFDs(pids []int) int {
	n := 0
	for _, pid := range pids {
		if es, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", pid)); err == nil {
			n += len(es)
		}
	}
	return n
}

// threads counts the processes' OS threads.
func threads(pids []int) int {
	n := 0
	for _, pid := range pids {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if f := strings.Fields(line); len(f) == 2 && f[0] == "Threads:" {
				v, _ := strconv.Atoi(f[1])
				n += v
			}
		}
	}
	return n
}

func slope(xs, ys []float64) float64 {
	n := float64(len(xs))
	if n < 2 {
		return 0
	}
	var sx, sy, sxx, sxy float64
	for i := range xs {
		sx, sy = sx+xs[i], sy+ys[i]
		sxx, sxy = sxx+xs[i]*xs[i], sxy+xs[i]*ys[i]
	}
	d := n*sxx - sx*sx
	if d == 0 {
		return 0
	}
	return (n*sxy - sx*sy) / d
}

// goroutines asks the daemon (diag export --output -, memory.goroutines).
// With the Linker Helper running the core, the Helper's goroutines are
// not counted; the soak runs the core in the daemon.
func (c *linkerCore) goroutines() (int, error) {
	out, err := c.cli("diag", "export", "--output", "-")
	if err != nil {
		return 0, err
	}
	var d struct {
		Memory *struct {
			Goroutines int `json:"goroutines"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(out, &d); err != nil {
		return 0, err
	}
	if d.Memory == nil {
		return 0, fmt.Errorf("no memory section in the report")
	}
	return d.Memory.Goroutines, nil
}

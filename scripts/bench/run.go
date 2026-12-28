//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "%s bench: %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
}

func cmdRun(args []string) error {
	o, err := parseOptions("run", args)
	if err != nil {
		return err
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("needs root (make bench runs it with sudo)")
	}
	for _, t := range []string{"ip", "iperf3", "nsenter", "unshare", "taskset"} {
		if _, err := exec.LookPath(t); err != nil {
			return fmt.Errorf("%s not found", t)
		}
	}
	e, cleanup, err := setup(o)
	if err != nil {
		return err
	}
	defer cleanup()

	res := newResults(o, e)
	if o.resume {
		if b, err := os.ReadFile(filepath.Join(o.out, "results.json")); err == nil {
			var old results
			if err := json.Unmarshal(b, &old); err != nil {
				return fmt.Errorf("--resume: %v", err)
			}
			// Only whole rounds count: drop what a cut-off round added.
			for _, cr := range old.Clients {
				for k, xs := range cr.Samples {
					if len(xs) > old.Meta.Done {
						cr.Samples[k] = xs[:old.Meta.Done]
					}
				}
				for k, xs := range cr.Raw {
					if len(xs) > old.Meta.Done {
						cr.Raw[k] = xs[:old.Meta.Done]
					}
				}
			}
			res.Clients, res.Meta.Started, res.Meta.Done = old.Clients, old.Meta.Started, old.Meta.Done
			logf("resuming after %d of %d rounds", res.Meta.Done, o.runs)
		}
	}
	// Linker's compiled configs, which the official sing-box runs.
	if usesCompiled(o.clients) {
		logf("compiling the profiles with Linker for sing-box")
		lc := newCore(e, "linker").(*linkerCore)
		lc.dir = filepath.Join(e.dir, "compile")
		for _, p := range runSpecs(o) {
			if err := lc.prepare(p); err != nil {
				return fmt.Errorf("compile %s with Linker: %v", p, err)
			}
		}
		cleanNet()
	}
	for r := res.Meta.Done; r < o.runs; r++ {
		logf("round %d/%d: direct reference", r+1, o.runs)
		measureDirect(e, res.client("direct"))
		for i := range o.clients {
			name := o.clients[(i+r)%len(o.clients)]
			logf("round %d/%d: %s", r+1, o.runs, name)
			c := newCore(e, name)
			cr := res.client(name)
			cr.Version = c.version()
			measureCore(e, c, cr, r)
			res.derive(name, r)
		}
		res.Meta.Done = r + 1
		if err := res.write(o.out); err != nil {
			return err
		}
	}
	res.Meta.Finished = time.Now().UTC().Format(time.RFC3339)
	if err := res.write(o.out); err != nil {
		return err
	}
	logf("results in %s (results.json, results.md)", o.out)
	return nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// setup brings up the namespaces, the upstream and the forwarder.
func setup(o *options) (*env, func(), error) {
	raiseNoFile()
	if err := pinSelf(o.cpus.load); err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "linker-bench-")
	if err != nil {
		return nil, nil, err
	}
	logf("work folder %s (logs; removed at the end unless BENCH_KEEP=1)", dir)
	ps, err := pins()
	if err != nil {
		return nil, nil, err
	}
	paths := map[string]string{}
	for name, p := range ps {
		path := corePath(o.cache, name, p)
		if _, err := os.Stat(path); err != nil {
			if name == "sing-box" || contains(o.clients, name) {
				return nil, nil, fmt.Errorf("%s not downloaded (run bench fetch): %v", name, err)
			}
			continue
		}
		paths[name] = path
	}
	if _, err := os.Stat(o.linker); err != nil {
		return nil, nil, fmt.Errorf("linker binary: %v (run make build)", err)
	}
	sec, err := newSecrets()
	if err != nil {
		return nil, nil, err
	}
	n, err := setupNet()
	if err != nil {
		return nil, nil, err
	}
	up, err := startUpstream(n, dir, paths["sing-box"], sec, o.cpus.server)
	if err != nil {
		n.close()
		return nil, nil, err
	}
	fwd, err := startForwarder()
	if err != nil {
		up.stop()
		n.close()
		return nil, nil, err
	}
	e := &env{o: o, dir: dir, sec: sec, paths: paths, pins: ps, singbox: map[string][]byte{}, up: up, fwd: fwd, ns: n}
	cleanup := func() {
		fwd.close()
		up.stop()
		n.close()
		if os.Getenv("BENCH_KEEP") != "1" {
			_ = os.RemoveAll(dir)
		}
	}
	return e, cleanup, nil
}

func runSpecs(o *options) []profileSpec {
	s := []profileSpec{{proto: "ss"}, {proto: "vless"}, {large: true, proto: "ss"}}
	if o.tun {
		s = append(s, profileSpec{proto: "ss", tun: true})
	}
	return s
}

var (
	byName = target{proxied: true, host: originHost} // name rules are checked
	byIP   = target{proxied: true, host: originIP}
	direct = target{host: originIP}
)

const (
	latencyRequests = 500
	iperfSeconds    = 10
	idleSettle      = 15 * time.Second
)

func measureDirect(e *env, cr *clientResult) {
	cr.Version = "no proxy"
	step(cr, "direct latency", func() error {
		ls, err := latencies(direct, latencyRequests)
		if err == nil {
			cr.add("http_p50_ms", percentile(ls, 50))
			cr.add("http_p99_ms", percentile(ls, 99))
			cr.raw("http_ms", ls)
		}
		return err
	})
	iperfSet(e, cr, direct, "", nil, false)
	step(cr, "direct connections", func() error {
		rate, _ := connRate(direct, 10*time.Second, 16)
		cr.add("conn_rate", rate)
		return nil
	})
	serverFirstStep(cr, direct, "")
}

// iperfSet measures throughput (and, for a core, CPU at 200 Mbit/s).
func iperfSet(e *env, cr *clientResult, t target, prefix string, pids []int, cpu bool) {
	run := func(key string, s iperfSpec) {
		step(cr, prefix+key, func() error {
			e.fwd.reset()
			s.duration = iperfSeconds + 2
			r, err := runIperf(e, t, s, pids)
			if err != nil {
				return err
			}
			cr.add(prefix+key+"_mbps", r.Mbps)
			if s.udp {
				cr.add(prefix+key+"_loss_pct", r.LostPct)
			}
			if key == "tcp8_down" && pids != nil {
				cr.add(prefix+"rss_peak_tcp8_mb", r.PeakRSS)
			}
			return nil
		})
	}
	run("tcp1_down", iperfSpec{reverse: true, streams: 1})
	if prefix == "" {
		run("tcp1_up", iperfSpec{streams: 1})
	}
	run("tcp8_down", iperfSpec{reverse: true, streams: 8})
	if prefix != "vless_" {
		run("udp_down", iperfSpec{reverse: true, udp: true, bitrate: "1G"})
	}
	if cpu {
		step(cr, prefix+"cpu_200m", func() error {
			e.fwd.reset()
			r, err := runIperf(e, t, iperfSpec{reverse: true, streams: 1, bitrate: "200M", duration: 15}, pids)
			if err != nil {
				return err
			}
			if r.Mbps < 180 {
				return fmt.Errorf("CPU at 200 Mbit/s: only %.0f Mbit/s got through", r.Mbps)
			}
			cr.add(prefix+"cpu_200m_pct", r.CPUShare*100)
			return nil
		})
	}
}

// step runs one measurement; a failure is recorded and the rest go on.
func step(cr *clientResult, what string, f func() error) {
	if err := f(); err != nil {
		msg := fmt.Sprintf("%s: %v", what, err)
		logf("  %s", msg)
		cr.Errors = append(cr.Errors, msg)
	}
}

// session starts a core with a profile, waits for the first request and
// hands it to f; the core is stopped afterwards.
func session(e *env, c core, cr *clientResult, p profileSpec, t target, coldKey string, f func(pids []int)) {
	if err := c.prepare(p); err != nil {
		step(cr, p.String()+" prepare", func() error { return err })
		cleanNet()
		return
	}
	defer func() {
		c.stop()
		if p.tun {
			if left := cleanNet(); left != "" {
				cr.Errors = append(cr.Errors, p.String()+": left behind after stop: "+left)
			}
		}
	}()
	t0 := time.Now()
	if err := c.start(p); err != nil {
		step(cr, p.String()+" start", func() error { return err })
		return
	}
	d, err := waitFirst(t, t0, 60*time.Second, c.alive)
	if err != nil {
		step(cr, p.String()+" start", func() error { return err })
		return
	}
	if coldKey != "" {
		cr.add(coldKey, float64(d.Microseconds())/1000)
	}
	f(c.pids())
	if err := c.alive(); err != nil {
		cr.Errors = append(cr.Errors, p.String()+": "+err.Error())
	}
}

func serverFirstStep(cr *clientResult, t target, prefix string) {
	step(cr, prefix+"server first", func() error {
		ls, err := serverFirst(t, 50)
		if err == nil {
			cr.add(prefix+"server_first_p50_ms", percentile(ls, 50))
		}
		return err
	})
}

func measureCore(e *env, c core, cr *clientResult, round int) {
	o := e.o
	small, vless, large := profileSpec{proto: "ss"}, profileSpec{proto: "vless"}, profileSpec{large: true, proto: "ss"}

	session(e, c, cr, small, byName, "cold_start_ms", func(pids []int) {
		time.Sleep(idleSettle)
		cr.add("rss_idle_small_mb", rssMB(pids))
		step(cr, "latency", func() error {
			ls, err := latencies(byName, latencyRequests)
			if err == nil {
				cr.add("http_p50_ms", percentile(ls, 50))
				cr.add("http_p99_ms", percentile(ls, 99))
				cr.raw("http_ms", ls)
			}
			return err
		})
		iperfSet(e, cr, byIP, "", pids, true)
		step(cr, "connections", func() error {
			rate, bad := connRate(byIP, 10*time.Second, 16)
			cr.add("conn_rate", rate)
			if bad > 0 {
				cr.add("conn_failed", float64(bad))
			}
			return nil
		})
		serverFirstStep(cr, byIP, "")
		step(cr, "reload", func() error {
			d, err := reloadTime(c, byIP)
			if err == nil {
				cr.add("reload_small_ms", float64(d.Microseconds())/1000)
			}
			return err
		})
	})

	session(e, c, cr, vless, byName, "", func(pids []int) {
		step(cr, "vless latency", func() error {
			ls, err := latencies(byName, latencyRequests)
			if err == nil {
				cr.add("vless_http_p50_ms", percentile(ls, 50))
				cr.add("vless_http_p99_ms", percentile(ls, 99))
			}
			return err
		})
		iperfSet(e, cr, byIP, "vless_", pids, true)
	})

	session(e, c, cr, large, byName, "cold_start_large_ms", func(pids []int) {
		time.Sleep(idleSettle)
		cr.add("rss_idle_large_mb", rssMB(pids))
		step(cr, "large latency", func() error {
			ls, err := latencies(byName, latencyRequests)
			if err == nil {
				cr.add("large_http_p50_ms", percentile(ls, 50))
				cr.add("large_http_p99_ms", percentile(ls, 99))
				cr.raw("large_http_ms", ls)
			}
			return err
		})
		step(cr, "large reload", func() error {
			d, err := reloadTime(c, byIP)
			if err == nil {
				cr.add("reload_large_ms", float64(d.Microseconds())/1000)
			}
			return err
		})
	})

	if !o.quick {
		session(e, c, cr, small, byIP, "", func(pids []int) {
			time.Sleep(idleSettle)
			logf("  memory under load: %d connections for %s, then %s idle", o.conns, o.memLoad, o.memAfter)
			goMem(c, cr, "idle")
			m := memLoad(byIP, pids, o.conns, o.memLoad, o.memAfter)
			goMem(c, cr, "after")
			cr.add("mem_load_peak_mb", m.Peak)
			cr.add("mem_load_end_mb", m.End)
			cr.add("mem_after_mb", m.After)
			cr.add("mem_load_failed", float64(m.Failed+int64(o.conns-m.Open)))
			cr.raw("mem_series_mb", m.Series)
		})
	}

	if o.tun {
		tun := profileSpec{proto: "ss", tun: true}
		session(e, c, cr, tun, target{host: originIP, tun: true}, "", func(pids []int) {
			time.Sleep(idleSettle)
			cr.add("tun_rss_idle_mb", rssMB(pids))
			step(cr, "tun latency", func() error {
				ls, err := latencies(direct, latencyRequests)
				if err == nil {
					cr.add("tun_http_p50_ms", percentile(ls, 50))
					cr.add("tun_http_p99_ms", percentile(ls, 99))
				}
				return err
			})
			iperfSet(e, cr, direct, "tun_", pids, true)
			serverFirstStep(cr, direct, "tun_")
		})
	}
}

// cleanNet removes what a TUN-mode core may leave in the client namespace
// (interfaces, policy rules, nftables tables) and says what it found.
func cleanNet() string {
	var left []string
	if out, err := exec.Command("ip", "-o", "link", "show").Output(); err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			f := strings.Fields(l)
			if len(f) < 2 {
				continue
			}
			name := strings.TrimSuffix(strings.Split(f[1], "@")[0], ":")
			if name != "lo" && name != "bc0" && name != "" {
				left = append(left, "interface "+name)
				_ = exec.Command("ip", "link", "del", name).Run()
			}
		}
	}
	if out, err := exec.Command("ip", "rule", "show").Output(); err == nil {
		extra := 0
		for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if !strings.HasPrefix(l, "0:") && !strings.HasPrefix(l, "32766:") && !strings.HasPrefix(l, "32767:") {
				extra++
			}
		}
		if extra > 0 {
			left = append(left, fmt.Sprintf("%d policy rules", extra))
			_ = exec.Command("ip", "rule", "flush").Run()
			_ = exec.Command("ip", "rule", "add", "priority", "32766", "lookup", "main").Run()
			_ = exec.Command("ip", "rule", "add", "priority", "32767", "lookup", "default").Run()
		}
	}
	if out, err := exec.Command("nft", "list", "tables").Output(); err == nil && len(strings.TrimSpace(string(out))) > 0 {
		left = append(left, "nftables "+strings.Join(strings.Fields(string(out)), " "))
		_ = exec.Command("nft", "flush", "ruleset").Run()
	}
	return strings.Join(left, ", ")
}

func machine() string {
	model := ""
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(l, "model name") {
				_, model, _ = strings.Cut(l, ":")
				break
			}
		}
	}
	mem := ""
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		f := strings.Fields(strings.SplitN(string(data), "\n", 2)[0])
		if len(f) >= 2 {
			var kb float64
			fmt.Sscan(f[1], &kb)
			mem = fmt.Sprintf("%.0f GiB", kb/1024/1024)
		}
	}
	kernel, _ := exec.Command("uname", "-r").Output()
	return fmt.Sprintf("%s, %d CPUs, %s, Linux %s", strings.TrimSpace(model), runtime.NumCPU(), mem, strings.TrimSpace(string(kernel)))
}

// usesCompiled says whether a client runs Linker's compiled config.
func usesCompiled(clients []string) bool {
	for _, c := range clients {
		if strings.HasPrefix(c, "sing-box") {
			return true
		}
	}
	return false
}

// goMem records the Go heap of a core that reports it (Linker), as
// go_<key>_<when>: what is live, and what Go keeps but does not use.
func goMem(c core, cr *clientResult, when string) {
	g, ok := c.(goMemer)
	if !ok {
		return
	}
	m, err := g.goMemory()
	if err != nil {
		logf("  go memory %s: %v", when, err)
		return
	}
	for k, v := range m {
		cr.add("go_"+k+"_"+when, v)
	}
}

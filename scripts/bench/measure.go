//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// rssMB is the resident memory of the processes, summed.
func rssMB(pids []int) float64 {
	var kb float64
	for _, pid := range pids {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmRSS:" {
				v, _ := strconv.ParseFloat(f[1], 64)
				kb += v
			}
		}
	}
	return kb / 1024
}

// cpuSeconds is the CPU time (user + system) the processes used so far.
func cpuSeconds(pids []int) float64 {
	const hz = 100 // USER_HZ, 100 on Linux
	var ticks float64
	for _, pid := range pids {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		s := string(data)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+2:])
		if len(f) < 13 {
			continue
		}
		u, _ := strconv.ParseFloat(f[11], 64)
		k, _ := strconv.ParseFloat(f[12], 64)
		ticks += u + k
	}
	return ticks / hz
}

// httpGet fetches http://host:8080/path on a new connection and returns
// how long it took and the body.
func httpGet(proxied bool, host, path string, timeout time.Duration) (time.Duration, string, error) {
	t0 := time.Now()
	c, err := dialVia(proxied, host, httpPort, timeout)
	if err != nil {
		return 0, "", err
	}
	defer c.Close()
	_ = c.SetDeadline(t0.Add(timeout))
	if _, err := fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", path, host); err != nil {
		return 0, "", err
	}
	data, err := io.ReadAll(c)
	if err != nil {
		return 0, "", err
	}
	if !bytes.HasPrefix(data, []byte("HTTP/1.1 200")) {
		return 0, "", fmt.Errorf("unexpected answer %q", firstLine(data))
	}
	_, body, _ := bytes.Cut(data, []byte("\r\n\r\n"))
	return time.Since(t0), string(body), nil
}

func firstLine(b []byte) string {
	l, _, _ := bytes.Cut(b, []byte("\r\n"))
	if len(l) > 60 {
		l = l[:60]
	}
	return string(l)
}

// target is how a measurement reaches the origin: through the SOCKS5 port
// by name (so name rules are checked) or by address, or straight (direct
// reference, and TUN mode, where the route takes it into the core).
type target struct {
	proxied bool
	host    string
	tun     bool // the origin must see the proxy server, not this machine
}

// waitFirst polls until a request gets through and returns the time from
// t0. Polling every 5 ms bounds the error.
func waitFirst(t target, t0 time.Time, limit time.Duration, alive func() error) (time.Duration, error) {
	path := "/1k"
	if t.tun {
		path = "/ip"
	}
	for time.Since(t0) < limit {
		if _, body, err := httpGet(t.proxied, t.host, path, time.Second); err == nil && (!t.tun || body != clientIP) {
			return time.Since(t0), nil
		}
		if err := alive(); err != nil {
			return 0, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	return 0, fmt.Errorf("no request got through within %s", limit)
}

// latencies makes n requests one after another, each on a new connection,
// and returns their times in milliseconds.
func latencies(t target, n int) ([]float64, error) {
	for i := 0; i < 20; i++ { // warm up
		_, _, _ = httpGet(t.proxied, t.host, "/1k", 5*time.Second)
	}
	out := make([]float64, 0, n)
	fails := 0
	for len(out) < n {
		d, _, err := httpGet(t.proxied, t.host, "/1k", 5*time.Second)
		if err != nil {
			if fails++; fails > n/20+3 {
				return out, fmt.Errorf("latency: %d failed requests, last: %v", fails, err)
			}
			continue
		}
		out = append(out, float64(d.Microseconds())/1000)
	}
	return out, nil
}

func percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(p/100*float64(len(s)-1) + 0.5)
	return s[i]
}

// connRate makes requests from `workers` goroutines for d, each on a new
// connection (connect, one HTTP request with a 1 KB answer, close), and
// returns connections per second and the number that failed.
func connRate(t target, d time.Duration, workers int) (float64, int64) {
	var ok, bad atomic.Int64
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	var wg sync.WaitGroup
	t0 := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if _, _, err := httpGet(t.proxied, t.host, "/1k", 5*time.Second); err != nil {
					bad.Add(1)
					time.Sleep(10 * time.Millisecond)
				} else {
					ok.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	return float64(ok.Load()) / time.Since(t0).Seconds(), bad.Load()
}

// serverFirst measures n connections, one after another, to a server that
// speaks first (as SSH, SMTP, IMAP and FTP servers do, so the client sends
// nothing until it has read the greeting): the time from dialling until the
// greeting arrives, in milliseconds.
func serverFirst(t target, n int) ([]float64, error) {
	out := make([]float64, 0, n)
	buf := make([]byte, 64)
	for i := 0; i < n; i++ {
		t0 := time.Now()
		c, err := dialVia(t.proxied, t.host, bannerPort, 10*time.Second)
		if err != nil {
			return out, err
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		_, err = c.Read(buf)
		d := time.Since(t0)
		c.Close()
		if err != nil {
			return out, err
		}
		out = append(out, float64(d.Microseconds())/1000)
	}
	return out, nil
}

// iperfResult holds what one iperf3 run measured.
type iperfResult struct {
	Mbps     float64 // received
	LostPct  float64 // UDP
	PeakRSS  float64 // core's RSS, sampled during the run
	CPUShare float64 // core's CPU over the steady part, 1 = one CPU
}

type iperfSpec struct {
	reverse  bool // download (server sends), as most proxied traffic goes
	streams  int
	udp      bool
	bitrate  string // "" = as fast as it goes
	duration int
}

// runIperf runs the iperf3 client, through the forwarder when proxied,
// sampling the core's memory and CPU meanwhile.
func runIperf(e *env, t target, s iperfSpec, pids []int) (iperfResult, error) {
	host, port := originIP, iperfPort
	if t.proxied {
		host, port = "127.0.0.1", fwdPort
	}
	args := []string{"-c", host, "-p", strconv.Itoa(port), "-J", "-t", strconv.Itoa(s.duration), "-O", "2"}
	if s.reverse {
		args = append(args, "-R")
	}
	if s.streams > 1 {
		args = append(args, "-P", strconv.Itoa(s.streams))
	}
	if s.udp {
		args = append(args, "-u", "-l", "1200")
		if s.bitrate == "" {
			s.bitrate = "1G"
		}
	}
	if s.bitrate != "" {
		args = append(args, "-b", s.bitrate)
	}
	var res iperfResult
	for attempt := 0; ; attempt++ {
		argv := append([]string{"iperf3"}, args...)
		if e.o.cpus.load != "" {
			argv = append([]string{"taskset", "-c", e.o.cpus.load}, argv...)
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Start(); err != nil {
			return res, err
		}
		stopSample := make(chan struct{})
		var peak, cpu0, cpu1 float64
		var t0, t1 time.Time
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			start := time.Now()
			for {
				select {
				case <-stopSample:
					return
				case now := <-tick.C:
					if r := rssMB(pids); r > peak {
						peak = r
					}
					el := now.Sub(start)
					// CPU over the steady middle: from 3 s in to 1 s before the end.
					if t0.IsZero() && el >= 3*time.Second {
						t0, cpu0 = now, cpuSeconds(pids)
					}
					if t1.IsZero() && el >= time.Duration(s.duration-1)*time.Second && el > 4*time.Second {
						t1, cpu1 = now, cpuSeconds(pids)
					}
				}
			}
		}()
		err := cmd.Wait()
		close(stopSample)
		wg.Wait()
		var j struct {
			Error string `json:"error"`
			End   struct {
				SumReceived struct {
					BPS float64 `json:"bits_per_second"`
				} `json:"sum_received"`
				Sum struct {
					BPS  float64 `json:"bits_per_second"`
					Lost float64 `json:"lost_percent"`
				} `json:"sum"`
			} `json:"end"`
		}
		_ = json.Unmarshal(out.Bytes(), &j)
		if strings.Contains(j.Error, "busy") && attempt < 5 {
			time.Sleep(2 * time.Second)
			continue
		}
		if err != nil || j.Error != "" {
			return res, fmt.Errorf("iperf3 %s: %v %s", strings.Join(args, " "), err, j.Error)
		}
		res.Mbps = j.End.SumReceived.BPS / 1e6
		if s.udp {
			res.LostPct = j.End.Sum.Lost
			if res.Mbps == 0 {
				res.Mbps = j.End.Sum.BPS / 1e6 * (1 - res.LostPct/100)
			}
		}
		res.PeakRSS = peak
		if !t1.IsZero() && t1.After(t0) {
			res.CPUShare = (cpu1 - cpu0) / t1.Sub(t0).Seconds()
		}
		return res, nil
	}
}

// memLoad keeps n connections open through the core to the echo server for
// `during`, each sending 64 bytes a second and reading them back, then
// closes them and waits `after`. It returns the peak and last RSS under
// load, the RSS after, and the number of failed exchanges.
type memResult struct {
	Peak, End, After float64
	Failed           int64
	Open             int
	Series           []float64 // RSS every 5 s, load then after
}

func memLoad(t target, pids []int, n int, during, after time.Duration) memResult {
	var res memResult
	var failed atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var mu sync.Mutex
	var conns []net.Conn
	for i := 0; i < n; i++ {
		c, err := dialVia(t.proxied, t.host, echoPort, 10*time.Second)
		if err != nil {
			failed.Add(1)
			continue
		}
		mu.Lock()
		conns = append(conns, c)
		mu.Unlock()
		wg.Add(1)
		go func(c net.Conn, i int) {
			defer wg.Done()
			buf := make([]byte, 64)
			// Spread the exchanges over the second.
			time.Sleep(time.Duration(i%1000) * time.Millisecond)
			tick := time.NewTicker(time.Second)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
				}
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				if _, err := c.Write(buf); err != nil {
					if ctx.Err() == nil {
						failed.Add(1)
					}
					return
				}
				if _, err := io.ReadFull(c, buf); err != nil {
					if ctx.Err() == nil {
						failed.Add(1)
					}
					return
				}
			}
		}(c, i)
		if i%100 == 99 {
			time.Sleep(50 * time.Millisecond) // open them over a second or so
		}
	}
	res.Open = len(conns)
	end := time.Now().Add(during)
	for time.Now().Before(end) {
		time.Sleep(5 * time.Second)
		r := rssMB(pids)
		res.Series = append(res.Series, r)
		if r > res.Peak {
			res.Peak = r
		}
		res.End = r
	}
	cancel()
	for _, c := range conns {
		c.Close()
	}
	wg.Wait()
	end = time.Now().Add(after)
	for time.Now().Before(end) {
		time.Sleep(5 * time.Second)
		res.Series = append(res.Series, rssMB(pids))
	}
	res.After = rssMB(pids)
	res.Failed = failed.Load()
	return res
}

// reloadTime makes the rule change and returns how long until it shows:
// the origin's /ip page answers with the client's own address (DIRECT)
// instead of the proxy server's.
func reloadTime(c core, t target) (time.Duration, error) {
	_, body, err := httpGet(t.proxied, t.host, "/ip", 5*time.Second)
	if err != nil {
		return 0, fmt.Errorf("before the change: %v", err)
	}
	if body == clientIP {
		return 0, fmt.Errorf("before the change the origin already sees the client's address")
	}
	t0 := time.Now()
	errc := make(chan error, 1)
	go func() { errc <- c.reload() }()
	for time.Since(t0) < 2*time.Minute {
		select {
		case err := <-errc:
			if err != nil {
				return 0, err
			}
		default:
		}
		if _, body, err := httpGet(t.proxied, t.host, "/ip", time.Second); err == nil && body == clientIP {
			return time.Since(t0), nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return 0, fmt.Errorf("the change did not show within 2 minutes")
}

// lines of a log file, for error messages.
func tail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var ls []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ls = append(ls, sc.Text())
		if len(ls) > n {
			ls = ls[1:]
		}
	}
	return strings.Join(ls, "\n")
}

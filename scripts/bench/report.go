//go:build linux

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// metric describes one number in the table. floor is the least change
// (in the metric's unit) the baseline check counts, so a few hundredths of
// a millisecond on a shared runner do not fail it.
type metric struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Unit   string  `json:"unit"`
	Better string  `json:"better"` // "lower" or "higher"
	Gate   bool    `json:"gate"`   // checked against the baseline in CI
	Floor  float64 `json:"floor,omitempty"`
}

var metrics = []metric{
	{"cold_start_ms", "Cold start to first request, small profile", "ms", "lower", true, 100},
	{"cold_start_large_ms", "Cold start to first request, large profile", "ms", "lower", true, 200},
	{"rss_idle_small_mb", "Idle memory (RSS), small profile", "MB", "lower", true, 3},
	{"rss_idle_large_mb", "Idle memory (RSS), large profile", "MB", "lower", true, 5},
	{"tcp1_down_mbps", "TCP download, 1 stream (SS2022)", "Mbit/s", "higher", false, 0},
	{"tcp1_down_ratio", "TCP download, 1 stream, share of direct", "%", "higher", true, 3},
	{"tcp1_up_mbps", "TCP upload, 1 stream (SS2022)", "Mbit/s", "higher", false, 0},
	{"tcp8_down_mbps", "TCP download, 8 streams (SS2022)", "Mbit/s", "higher", false, 0},
	{"tcp8_down_ratio", "TCP download, 8 streams, share of direct", "%", "higher", true, 3},
	{"rss_peak_tcp8_mb", "Peak memory during 8-stream download", "MB", "lower", true, 5},
	{"udp_down_mbps", "UDP download, offered 1 Gbit/s (SS2022)", "Mbit/s", "higher", false, 0},
	{"udp_down_ratio", "UDP download, share of direct", "%", "higher", true, 3},
	{"udp_down_loss_pct", "UDP download loss", "%", "lower", false, 0},
	{"cpu_200m_pct", "CPU at 200 Mbit/s download (100 = one CPU)", "%", "lower", true, 3},
	{"http_p50_ms", "HTTP request on a new connection, p50 (small)", "ms", "lower", false, 0},
	{"http_p99_ms", "HTTP request on a new connection, p99 (small)", "ms", "lower", false, 0},
	{"http_added_p50_ms", "Added latency vs direct, p50", "ms", "lower", true, 0.15},
	{"http_added_p99_ms", "Added latency vs direct, p99", "ms", "lower", false, 0},
	{"large_http_p50_ms", "HTTP request, p50 (large profile)", "ms", "lower", false, 0},
	{"large_http_p99_ms", "HTTP request, p99 (large profile)", "ms", "lower", false, 0},
	{"large_minus_small_p50_ms", "Large minus small profile, p50", "ms", "lower", false, 0},
	{"large_minus_small_p99_ms", "Large minus small profile, p99", "ms", "lower", false, 0},
	{"conn_rate", "New connections per second, an HTTP request each (16 at a time)", "conn/s", "higher", false, 0},
	{"conn_rate_ratio", "New connections per second, share of direct", "%", "higher", true, 3},
	{"conn_failed", "Failed new connections", "", "lower", false, 0},
	{"server_first_p50_ms", "Server speaks first (SSH-like): connect to greeting, p50", "ms", "lower", true, 20},
	{"reload_small_ms", "Rule change until it applies, small profile", "ms", "lower", true, 100},
	{"reload_large_ms", "Rule change until it applies, large profile", "ms", "lower", true, 300},
	{"vless_tcp1_down_mbps", "VLESS+REALITY TCP download, 1 stream", "Mbit/s", "higher", false, 0},
	{"vless_tcp8_down_mbps", "VLESS+REALITY TCP download, 8 streams", "Mbit/s", "higher", false, 0},
	{"vless_cpu_200m_pct", "VLESS+REALITY CPU at 200 Mbit/s", "%", "lower", false, 0},
	{"vless_http_p50_ms", "VLESS+REALITY HTTP request, p50", "ms", "lower", false, 0},
	{"vless_http_p99_ms", "VLESS+REALITY HTTP request, p99", "ms", "lower", false, 0},
	{"mem_load_peak_mb", "Memory, peak with 1000 open connections", "MB", "lower", false, 0},
	{"mem_load_end_mb", "Memory, end of the 5-minute load", "MB", "lower", false, 0},
	{"mem_after_mb", "Memory, 10 minutes after the load", "MB", "lower", false, 0},
	{"mem_load_failed", "Failed exchanges under load", "", "lower", false, 0},
	{"go_heap_in_use_mb_idle", "Go heap in use, idle before the load (Linker)", "MB", "lower", false, 0},
	{"go_heap_in_use_mb_after", "Go heap in use, 10 minutes after the load (Linker)", "MB", "lower", false, 0},
	{"go_heap_kept_mb_idle", "Go heap free but kept from the system, idle (Linker)", "MB", "lower", false, 0},
	{"go_heap_kept_mb_after", "Go heap free but kept from the system, 10 minutes after the load (Linker)", "MB", "lower", false, 0},
	{"go_sys_mb_after", "Go runtime total from the system, 10 minutes after the load (Linker)", "MB", "lower", false, 0},
	{"go_goroutines_idle", "Goroutines, idle before the load (Linker)", "", "lower", false, 0},
	{"go_goroutines_after", "Goroutines, 10 minutes after the load (Linker)", "", "lower", false, 0},
	{"tun_rss_idle_mb", "TUN: idle memory", "MB", "lower", false, 0},
	{"tun_tcp1_down_mbps", "TUN: TCP download, 1 stream", "Mbit/s", "higher", false, 0},
	{"tun_tcp8_down_mbps", "TUN: TCP download, 8 streams", "Mbit/s", "higher", false, 0},
	{"tun_rss_peak_tcp8_mb", "TUN: peak memory during 8-stream download", "MB", "lower", false, 0},
	{"tun_udp_down_mbps", "TUN: UDP download, offered 1 Gbit/s", "Mbit/s", "higher", false, 0},
	{"tun_udp_down_loss_pct", "TUN: UDP download loss", "%", "lower", false, 0},
	{"tun_cpu_200m_pct", "TUN: CPU at 200 Mbit/s", "%", "lower", false, 0},
	{"tun_http_p50_ms", "TUN: HTTP request, p50", "ms", "lower", false, 0},
	{"tun_http_p99_ms", "TUN: HTTP request, p99", "ms", "lower", false, 0},
	{"tun_server_first_p50_ms", "TUN: server speaks first, connect to greeting, p50", "ms", "lower", false, 0},
}

type clientResult struct {
	Version string                 `json:"version"`
	Samples map[string][]float64   `json:"samples"` // one value per round
	Raw     map[string][][]float64 `json:"raw,omitempty"`
	Errors  []string               `json:"errors,omitempty"`
}

func (c *clientResult) add(key string, v float64) {
	c.Samples[key] = append(c.Samples[key], round3(v))
}

func (c *clientResult) raw(key string, xs []float64) {
	r := make([]float64, len(xs))
	for i, x := range xs {
		r[i] = round3(x)
	}
	c.Raw[key] = append(c.Raw[key], r)
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

type meta struct {
	Started  string            `json:"started"`
	Finished string            `json:"finished,omitempty"`
	Done     int               `json:"rounds_done"`
	Machine  string            `json:"machine"`
	CPUs     string            `json:"cpu_layout"`
	Runs     int               `json:"runs"`
	Quick    bool              `json:"quick"`
	Clients  []string          `json:"clients"`
	Versions map[string]string `json:"versions"`
	Settings map[string]string `json:"settings"`
}

type results struct {
	Meta    meta                     `json:"meta"`
	Metrics []metric                 `json:"metrics"`
	Clients map[string]*clientResult `json:"clients"`
}

func newResults(o *options, e *env) *results {
	r := &results{
		Meta: meta{
			Started: time.Now().UTC().Format(time.RFC3339), Machine: machine(), CPUs: o.cpus.String(),
			Runs: o.runs, Quick: o.quick, Clients: o.clients, Versions: map[string]string{},
			Settings: map[string]string{
				"iperf3":            fmt.Sprintf("%d s after 2 s warm-up; UDP 1200-byte datagrams", iperfSeconds),
				"latency":           fmt.Sprintf("%d requests, one at a time, each on a new connection", latencyRequests),
				"memory under load": fmt.Sprintf("%d connections, 64 bytes each way per second, %s; reading %s after", o.conns, o.memLoad, o.memAfter),
				"profiles":          fmt.Sprintf("small: 1 node, %d rules; large: %d nodes, %d rules", len(smallRules), largeNodes, largeRuleCount+1),
			},
		},
		Metrics: metrics,
		Clients: map[string]*clientResult{},
	}
	r.Meta.Versions["linker"] = linkerVersion(o.linker)
	for _, c := range o.clients {
		if p, ok := e.pins[c]; ok {
			r.Meta.Versions[c] = p.Version
		}
	}
	r.Meta.Versions["server"] = "sing-box " + e.pins["sing-box"].Version
	return r
}

func (r *results) client(name string) *clientResult {
	c := r.Clients[name]
	if c == nil {
		c = &clientResult{Samples: map[string][]float64{}, Raw: map[string][][]float64{}}
		r.Clients[name] = c
	}
	return c
}

// derive adds the numbers taken relative to another: to the direct
// reference of the same round, and large against small profile.
func (r *results) derive(name string, round int) {
	c, d := r.Clients[name], r.Clients["direct"]
	at := func(cr *clientResult, k string) (float64, bool) {
		if cr == nil || len(cr.Samples[k]) <= round {
			return 0, false
		}
		return cr.Samples[k][round], true
	}
	ratio := func(key, base string) {
		if v, ok := at(c, base); ok {
			if dv, ok := at(d, base); ok && dv > 0 {
				c.add(key, v/dv*100)
			}
		}
	}
	ratio("tcp1_down_ratio", "tcp1_down_mbps")
	ratio("tcp8_down_ratio", "tcp8_down_mbps")
	ratio("udp_down_ratio", "udp_down_mbps")
	ratio("conn_rate_ratio", "conn_rate")
	diff := func(key, a string, cb *clientResult, b string) {
		if v, ok := at(c, a); ok {
			if w, ok := at(cb, b); ok {
				c.add(key, v-w)
			}
		}
	}
	diff("http_added_p50_ms", "http_p50_ms", d, "http_p50_ms")
	diff("http_added_p99_ms", "http_p99_ms", d, "http_p99_ms")
	diff("large_minus_small_p50_ms", "large_http_p50_ms", c, "http_p50_ms")
	diff("large_minus_small_p99_ms", "large_http_p99_ms", c, "http_p99_ms")
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

func minMax(xs []float64) (float64, float64) {
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, x := range xs {
		lo, hi = math.Min(lo, x), math.Max(hi, x)
	}
	return lo, hi
}

func fmtNum(v float64) string {
	switch a := math.Abs(v); {
	case a >= 100:
		return fmt.Sprintf("%.0f", v)
	case a >= 10:
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func (r *results) write(dir string) error {
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "results.json"), b, 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "results.md"), []byte(r.markdown()), 0o644)
}

func (r *results) columns() []string {
	cols := append([]string(nil), r.Meta.Clients...)
	if _, ok := r.Clients["direct"]; ok {
		cols = append(cols, "direct")
	}
	return cols
}

func (r *results) markdown() string {
	var b strings.Builder
	cols := r.columns()
	fmt.Fprintf(&b, "Machine: %s. CPUs: %s. %d rounds; each cell is the median, with the lowest and highest round in brackets.\n\n", r.Meta.Machine, r.Meta.CPUs, r.Meta.Runs)
	b.WriteString("| Metric |")
	for _, c := range cols {
		name := c
		if v := r.Meta.Versions[c]; v != "" {
			name += " " + strings.TrimPrefix(strings.Fields(v + " ")[0], "linker")
		}
		fmt.Fprintf(&b, " %s |", strings.TrimSpace(name))
	}
	b.WriteString("\n|---|")
	for range cols {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, m := range r.Metrics {
		row := false
		for _, c := range cols {
			if cr := r.Clients[c]; cr != nil && len(cr.Samples[m.Key]) > 0 {
				row = true
			}
		}
		if !row {
			continue
		}
		label := m.Label
		if m.Unit != "" {
			label += ", " + m.Unit
		}
		arrow := map[string]string{"lower": " ↓", "higher": " ↑"}[m.Better]
		fmt.Fprintf(&b, "| %s%s |", label, arrow)
		for _, c := range cols {
			cr := r.Clients[c]
			if cr == nil || len(cr.Samples[m.Key]) == 0 {
				b.WriteString(" |")
				continue
			}
			xs := cr.Samples[m.Key]
			lo, hi := minMax(xs)
			if len(xs) == 1 {
				fmt.Fprintf(&b, " %s |", fmtNum(xs[0]))
			} else {
				fmt.Fprintf(&b, " %s (%s–%s) |", fmtNum(median(xs)), fmtNum(lo), fmtNum(hi))
			}
		}
		b.WriteString("\n")
	}
	b.WriteString("\n↓ lower is better, ↑ higher is better.\n")
	for _, c := range cols {
		if cr := r.Clients[c]; cr != nil && len(cr.Errors) > 0 {
			fmt.Fprintf(&b, "\n%s errors:\n", c)
			for _, e := range cr.Errors {
				fmt.Fprintf(&b, "- %s\n", e)
			}
		}
	}
	return b.String()
}

// cmdCompare checks a result against the stored baseline: it fails when a
// gated metric's median is more than the tolerance worse (and worse by
// more than the metric's floor).
// baselineFile holds one baseline per kind of machine: hosted CI runners
// come with different CPUs, and the numbers differ more between those
// than between two runs of the same Linker.
type baselineFile struct {
	Note     string              `json:"note,omitempty"`
	Machines map[string]*results `json:"machines"`
}

// machineKind is the part of meta.machine that picks the baseline: the
// CPU model and the number of CPUs.
func machineKind(machine string) string {
	f := strings.SplitN(machine, ", ", 3)
	if len(f) < 2 {
		return machine
	}
	return f[0] + ", " + f[1]
}

func cmdCompare(args []string) error {
	fs := flag.NewFlagSet("compare", flag.ContinueOnError)
	base := fs.String("baseline", "scripts/bench/baseline.json", "baselines, one per kind of machine")
	cur := fs.String("result", "", "this run's results.json")
	client := fs.String("client", "linker", "the column to check")
	tol := fs.Float64("tolerance", 0.15, "allowed relative worsening")
	update := fs.Bool("update", false, "store the result as the baseline for its kind of machine instead of comparing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var bf baselineFile
	if b, err := os.ReadFile(*base); err == nil {
		if err := json.Unmarshal(b, &bf); err != nil {
			return fmt.Errorf("baseline: %v", err)
		}
	} else if !*update || !os.IsNotExist(err) {
		return fmt.Errorf("baseline: %v", err)
	}
	b, err := os.ReadFile(*cur)
	if err != nil {
		return fmt.Errorf("result: %v", err)
	}
	var cr results
	if err := json.Unmarshal(b, &cr); err != nil {
		return fmt.Errorf("result: %v", err)
	}
	kind := machineKind(cr.Meta.Machine)
	if *update {
		if cr.Clients[*client] == nil {
			return fmt.Errorf("no %s column in the result", *client)
		}
		for name, c := range cr.Clients {
			c.Raw = nil // the request times: large, and not compared
			if name != *client && name != "direct" {
				delete(cr.Clients, name)
			}
		}
		if bf.Machines == nil {
			bf.Machines = map[string]*results{}
		}
		bf.Machines[kind] = &cr
		out, err := json.MarshalIndent(bf, "", " ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*base, append(out, '\n'), 0o644); err != nil {
			return err
		}
		fmt.Printf("Stored as the baseline for %s in %s.\n", kind, *base)
		return nil
	}
	br := bf.Machines[kind]
	if br == nil {
		known := make([]string, 0, len(bf.Machines))
		for k := range bf.Machines {
			known = append(known, k)
		}
		sort.Strings(known)
		fmt.Printf("No baseline for this kind of machine (%s); nothing compared. Baselines: %s.\n"+
			"To add one: bench compare --update --result results.json, then commit %s.\n", kind, strings.Join(known, "; "), *base)
		return nil
	}
	fmt.Printf("Machine: %s.\n\n", kind)
	bc, cc := br.Clients[*client], cr.Clients[*client]
	if bc == nil || cc == nil {
		return fmt.Errorf("no %s column in the baseline or the result", *client)
	}
	var worse []string
	fmt.Printf("| Metric | baseline | now | change |\n|---|---|---|---|\n")
	for _, m := range metrics {
		if !m.Gate || len(bc.Samples[m.Key]) == 0 {
			continue
		}
		if len(cc.Samples[m.Key]) == 0 {
			worse = append(worse, m.Key+": not measured")
			continue
		}
		b, c := median(bc.Samples[m.Key]), median(cc.Samples[m.Key])
		change := (c - b) / math.Max(math.Abs(b), 1e-9)
		bad := false
		if m.Better == "lower" {
			bad = change > *tol && c-b > m.Floor
		} else {
			bad = -change > *tol && b-c > m.Floor
		}
		mark := ""
		if bad {
			mark = " **worse**"
			worse = append(worse, fmt.Sprintf("%s: %s -> %s %s", m.Key, fmtNum(b), fmtNum(c), m.Unit))
		}
		fmt.Printf("| %s, %s | %s | %s | %+.1f%%%s |\n", m.Label, m.Unit, fmtNum(b), fmtNum(c), change*100, mark)
	}
	if len(cc.Errors) > 0 {
		worse = append(worse, "errors: "+strings.Join(cc.Errors, "; "))
	}
	if len(worse) > 0 {
		return fmt.Errorf("%d checks failed against %s:\n  %s", len(worse), *base, strings.Join(worse, "\n  "))
	}
	fmt.Println("\nWithin the baseline's tolerance.")
	return nil
}

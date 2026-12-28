package daemon

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/version"
)

// diagLogLines is how many of the latest log lines a diagnostics report
// carries; diagEvents how many events.
const (
	diagLogLines = 500
	diagEvents   = 100
)

// Diagnostics gathers what support needs, with no secret in it: the
// version and system, a summary of the settings and the profile (names
// and counts), the state, the latest logs, events and notifications, and
// the last network diagnosis. Every free text passes through the same
// masking as the log.
func (s *Service) Diagnostics() api.Diagnostics {
	st := s.Status()
	s.logState.mu.Lock()
	rep := s.logState.secret
	s.logState.mu.Unlock()
	s.mu.Lock()
	servers := s.serverMaskLocked()
	s.mu.Unlock()
	// The report is made to be shared: besides the log's masking, node
	// addresses become server#N.
	clean := func(text string) string { return servers.Replace(redactLog(text, rep)) }

	d := api.Diagnostics{
		GeneratedAt: time.Now().UTC(), Version: version.Version, Core: st.Core, CoreVersion: st.CoreVersion,
		OS: runtime.GOOS, Arch: runtime.GOARCH, GoVersion: runtime.Version(), Platform: st.Features.Platform,
		Running: st.Running, Mode: st.Mode, TUN: st.TUN, SystemProxy: st.SystemProxy != nil && st.SystemProxy.Enabled,
		Helper: st.Helper, LastError: clean(st.LastError), LastErrorCode: st.LastErrorCode, StartIssue: st.StartIssue,
	}
	for _, w := range st.Warnings {
		d.Warnings = append(d.Warnings, clean(w))
	}

	s.mu.Lock()
	p := s.prof
	dnsURL := func(list []string) []string {
		out := []string{}
		for _, v := range list {
			out = append(out, clean(maskDNSServer(v)))
		}
		return out
	}
	d.Settings = api.DiagSettings{
		Listen: p.Listen, BrowserListen: p.BrowserListen, SOCKSListen: p.SOCKSListen, HTTPListen: p.HTTPListen,
		IPv6: p.IPv6, IPv6AllowULA: p.IPv6AllowULA, TUNStack: p.TUNStack, TUNMTU: p.TUNMTU, TUNStrict: p.TUNStrictRoute, AllowLAN: p.AllowLAN, LANPassword: p.LANAuth != nil, WebPassword: len(readWebPassword(s.home)) > 0,
		TestURL: clean(maskLogURL(p.TestURL)), FakeIP: p.FakeIP,
		DNSRemote: dnsURL(p.DNS.Remote), DNSDirect: dnsURL(p.DNS.Direct), DNSHosts: len(p.DNS.Hosts), DNSPolicy: len(p.DNS.Policy),
		LogLevel: s.logLevel(),
	}
	resolved, _ := s.resolve(p)
	for _, resolver := range p.DNS.Servers {
		via := resolver.Via
		if resolved != nil {
			via = resolved.DNSServerVia(resolver) // REJECT while its line is gone
		}
		d.Settings.DNSServers = append(d.Settings.DNSServers, api.DiagDNSServer{Name: clean(resolver.Name), Via: clean(via)})
	}
	prof := api.DiagProfile{
		LinesFrom: p.LinesFrom, LinesOff: p.LinesOff, Nodes: []api.DiagNode{}, Groups: []api.DiagGroup{}, Subscriptions: []api.DiagSubscription{},
		RuleSets: []string{}, Modules: []api.DiagModule{}, Rules: len(p.Rules),
	}
	for _, e := range p.Proxies {
		if n, err := e.Resolve(); err == nil {
			prof.Nodes = append(prof.Nodes, api.DiagNode{Name: clean(n.Name), Type: n.Type, Source: "profile"})
		}
	}
	for _, sub := range p.Subscriptions {
		c := s.loadSub(sub.Name)
		for _, n := range c.Nodes {
			prof.Nodes = append(prof.Nodes, api.DiagNode{Name: clean(n.Name), Type: n.Type, Source: "subscription:" + clean(sub.Name)})
		}
		prof.Subscriptions = append(prof.Subscriptions, api.DiagSubscription{Name: clean(sub.Name), Nodes: len(c.Nodes), UpdatedAt: c.UpdatedAt, LastError: clean(c.LastError)})
	}
	for _, rs := range p.RuleSets {
		prof.RuleSets = append(prof.RuleSets, clean(rs.Name))
	}
	for _, m := range s.st.Modules {
		dm := api.DiagModule{Name: clean(m.Name), Enabled: m.Enabled, Remote: m.URL != ""}
		if mod := s.module(m.Name); mod != nil {
			dm.Rules = len(mod.Rules)
		}
		prof.Modules = append(prof.Modules, dm)
	}
	if r, err := s.resolve(p); err == nil {
		for _, g := range r.Groups {
			prof.Groups = append(prof.Groups, api.DiagGroup{Name: clean(g.Name), Type: g.Type, Members: len(g.Members)})
		}
	}
	if s.autoBackupSupported() {
		a, w := s.st.AutoBackup, s.st.WebDAV
		interval, _, _, _ := a.settings()
		b := api.DiagBackups{Scheduled: a.Enabled, Interval: interval, LastError: clean(a.LastError), WebDAV: w.Enabled,
			ViaProxy: w.ViaProxy, IncludeSecrets: w.IncludeSecrets, PasswordSet: w.PasswordSet, UploadLastError: clean(w.LastError)}
		if u, err := url.Parse(w.URL); err == nil && u.Host != "" {
			b.WebDAVHost, b.PlainHTTP = u.Hostname(), u.Scheme == "http"
		}
		if w.Enabled {
			b.SecretStore = s.secretsStore().Info().Kind
		}
		d.Backups = b
	}
	d.LastDiagnosis = s.lastDiagnosis
	s.mu.Unlock()
	d.Profile = prof

	d.Notifications = []api.Notification{}
	for _, n := range s.Notifications(0).Recent {
		n.Text = clean(n.Text)
		n.Args = cleanArgs(n.Args, clean)
		d.Notifications = append(d.Notifications, n)
	}
	d.Events = []api.Event{}
	for _, e := range s.Events(diagEvents).Events {
		e.Text = clean(e.Text)
		e.Args = cleanArgs(e.Args, clean)
		d.Events = append(d.Events, e)
	}
	d.Logs = s.Logs(api.LogQuery{Limit: diagLogLines}).Logs
	d.Crash = clean(readCrashLog(s.home))
	d.Hang = clean(readTail(s.home, "hang.log"))
	s.diagHelperLogs(&d, clean)
	for i := range d.Logs {
		d.Logs[i].Text = servers.Replace(d.Logs[i].Text)
	}
	d.Unlock = s.diagUnlock()
	d.Tailnet = s.diagTailnet(clean)
	d.Memory = memoryReport()
	return d
}

// helperLogsTooOld is a report's helper_logs_error and `linker helper
// log`'s message for a Helper that predates POST /helper-logs.
const helperLogsTooOld = "the Linker Helper is older than this Linker and cannot hand over its logs: update Linker (Home's Update now, or `linker helper update`)"

// diagHelperLogs adds the ends of the Linker Helper's crash.log and
// helper.log, masked like the rest. Nothing when there is no Helper or
// it does not answer: enhanced mode then says so elsewhere.
func (s *Service) diagHelperLogs(d *api.Diagnostics, clean func(string) string) {
	r, ok := s.core.(core.HelperLogReader)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	l, err := r.HelperLogs(ctx)
	switch {
	case err == nil:
		d.HelperCrash, d.HelperCrashModified, d.HelperLog = clean(l.Crash), l.CrashModified, clean(l.Log)
		if d.HelperCrash == "" {
			d.HelperCrashModified = nil
		}
	case errors.Is(err, core.ErrHelperTooOld):
		d.HelperLogsError = helperLogsTooOld
	}
}

// diagUnlock counts the service checks: no line, region or per-line
// result goes into a report.
func (s *Service) diagUnlock() *api.DiagUnlock {
	if s.unlockSupported() != nil {
		return nil
	}
	l, _, info := s.unlockList()
	u := &api.DiagUnlock{List: "builtin", Services: len(l.Targets)}
	if info.Source != "builtin" {
		u.List = "downloaded"
	}
	for _, m := range s.unlock.cache.Results() {
		u.Lines++
		for _, r := range m {
			u.Results++
			if r.Status == api.UnlockError {
				u.Errors++
			}
			if r.Error == api.UnlockRateLimited {
				u.RateLimited++
			}
			if r.CheckedAt.After(u.LastCheck) {
				u.LastCheck = r.CheckedAt
			}
		}
	}
	return u
}

// serverMaskLocked replaces every node's server address (host:port, then
// the host alone) with server#N, numbered in profile order and then
// subscription order. Callers hold s.mu.
func (s *Service) serverMaskLocked() *strings.Replacer {
	var hosts []string
	ports := map[string][]int{}
	addServer := func(host string, port int) {
		if len(host) < 4 {
			return
		}
		if _, ok := ports[host]; !ok {
			hosts = append(hosts, host)
		}
		ports[host] = append(ports[host], port)
	}
	for _, e := range s.prof.Proxies {
		if n, err := e.Resolve(); err == nil {
			addServer(n.Server, n.Port)
		}
	}
	for _, sub := range s.prof.Subscriptions {
		for _, n := range s.loadSub(sub.Name).Nodes {
			addServer(n.Server, n.Port)
		}
	}
	name := map[string]string{}
	for i, h := range hosts {
		name[h] = fmt.Sprintf("server#%d", i+1)
	}
	// Longer hosts first, so one host inside another is not replaced in
	// part; host:port before the host alone (the replacer tries pairs in
	// order).
	byLen := slices.Clone(hosts)
	sort.SliceStable(byLen, func(i, j int) bool { return len(byLen[i]) > len(byLen[j]) })
	var pairs []string
	for _, h := range byLen {
		for _, p := range ports[h] {
			if p > 0 {
				pairs = append(pairs, net.JoinHostPort(h, strconv.Itoa(p)), name[h], h+":"+strconv.Itoa(p), name[h])
			}
		}
	}
	for _, h := range byLen {
		pairs = append(pairs, h, name[h])
	}
	return strings.NewReplacer(pairs...)
}

func cleanArgs(args map[string]string, clean func(string) string) map[string]string {
	if args == nil {
		return nil
	}
	out := maps.Clone(args)
	for k, v := range out {
		out[k] = clean(v)
	}
	return out
}

// DiagnosticsZip packs d as diagnostics.json and its logs as logs.txt.
func DiagnosticsZip(d api.Diagnostics, extra ...ZipFile) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name string, body []byte) error {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: d.GeneratedAt})
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	}
	js, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := add("diagnostics.json", append(js, '\n')); err != nil {
		return nil, err
	}
	if err := add("logs.txt", []byte(LogText(d.Logs))); err != nil {
		return nil, err
	}
	if d.Crash != "" {
		if err := add("crash.txt", []byte(d.Crash)); err != nil {
			return nil, err
		}
	}
	if d.Hang != "" {
		if err := add("hang.txt", []byte(d.Hang)); err != nil {
			return nil, err
		}
	}
	if d.HelperCrash != "" {
		if err := add("helper-crash.txt", []byte(d.HelperCrash)); err != nil {
			return nil, err
		}
	}
	if d.HelperLog != "" {
		if err := add("helper-log.txt", []byte(d.HelperLog)); err != nil {
			return nil, err
		}
	}
	for _, f := range extra {
		if err := add(f.Name, f.Body); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// LogText is log lines as plain text, one per line: time, level, source
// and text.
func LogText(lines []api.LogEntry) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Time.Format("2006-01-02T15:04:05.000Z07:00"))
		b.WriteByte(' ')
		b.WriteString(strings.ToUpper(l.Level))
		b.WriteString(strings.Repeat(" ", max(0, 5-len(l.Level))))
		b.WriteString(" [")
		b.WriteString(l.Source)
		b.WriteString("] ")
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// DiagnosticsFilename is the name of a report made at t, without extension.
func DiagnosticsFilename(t time.Time) string {
	return "linker-diagnostics-" + t.UTC().Format("20060102-150405")
}

// ZipFile is one more file for DiagnosticsZip.
type ZipFile struct {
	Name string
	Body []byte
}

// ProfileFiles are a Profile as files for the report: goroutines.txt,
// cpu.pprof and, from daemons that send one, heap.pprof.
func ProfileFiles(p api.CPUReport) []ZipFile {
	files := []ZipFile{{Name: "goroutines.txt", Body: []byte(p.Goroutines)}, {Name: "cpu.pprof", Body: p.CPU}}
	if len(p.Heap) > 0 {
		files = append(files, ZipFile{Name: "heap.pprof", Body: p.Heap})
	}
	return files
}

// heapProfile is where this process's memory in use was allocated, in
// pprof format (nil if the runtime cannot write it). It collects garbage
// first, so the profile shows what is live. Code locations only.
func heapProfile() []byte {
	runtime.GC()
	var b bytes.Buffer
	if err := pprof.Lookup("heap").WriteTo(&b, 0); err != nil {
		return nil
	}
	return b.Bytes()
}

// memoryReport is this process's Go memory now.
func memoryReport() *api.DiagMemory {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return &api.DiagMemory{HeapInUse: m.HeapInuse, HeapIdle: m.HeapIdle, HeapReleased: m.HeapReleased,
		Sys: m.Sys, Goroutines: runtime.NumGoroutine(), GCs: m.NumGC}
}

// Profile limits, in seconds of CPU profile.
const (
	ProfileDefault = 10
	ProfileMax     = 60
)

var profiling sync.Mutex

// Profile records where this process spends its time for seconds (a CPU
// profile), then every goroutine's stack and where its memory in use was
// allocated (a heap profile): for a report about high CPU or memory use,
// or a hang. One runs at a time. It holds code locations only.
func (s *Service) Profile(ctx context.Context, seconds int) (api.CPUReport, error) {
	if seconds == 0 {
		seconds = ProfileDefault
	}
	if seconds < 1 || seconds > ProfileMax {
		return api.CPUReport{}, errorf(api.CodeBadRequest, fmt.Sprintf("use 1 to %d seconds", ProfileMax), "bad seconds %d", seconds)
	}
	if !profiling.TryLock() {
		return api.CPUReport{}, errorf(api.CodeConflict, "wait for the profile being recorded to finish", "a profile is already being recorded")
	}
	defer profiling.Unlock()
	var cpu bytes.Buffer
	if err := pprof.StartCPUProfile(&cpu); err != nil {
		return api.CPUReport{}, errorf(api.CodeConflict, "wait for the other profile to finish", "start CPU profile: %v", err)
	}
	t := time.NewTimer(time.Duration(seconds) * time.Second)
	defer t.Stop()
	select {
	case <-ctx.Done():
		pprof.StopCPUProfile()
		return api.CPUReport{}, ctx.Err()
	case <-t.C:
	}
	pprof.StopCPUProfile()
	var g bytes.Buffer
	if err := pprof.Lookup("goroutine").WriteTo(&g, 2); err != nil {
		return api.CPUReport{}, errorf(api.CodeInternal, "", "goroutine stacks: %v", err)
	}
	return api.CPUReport{Seconds: seconds, Goroutines: g.String(), CPU: cpu.Bytes(), Heap: heapProfile()}, nil
}

// crashLogMax is how much of the end of crash.log a report keeps.
const crashLogMax = 64 << 10

// readCrashLog reads the end of home's crash.log, where the desktop app
// keeps fatal Go runtime errors ("" when there is none).
func readCrashLog(home string) string { return readTail(home, "crash.log") }

// readTail reads the end (at most crashLogMax) of one of the desktop app's
// logs in home: crash.log, or hang.log, where its UI-thread watchdog keeps
// the goroutine stacks of a hang ("" when there is none).
func readTail(home, name string) string {
	if home == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(home, name))
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > crashLogMax {
		f.Seek(fi.Size()-crashLogMax, io.SeekStart)
	}
	b, _ := io.ReadAll(io.LimitReader(f, crashLogMax))
	return string(b)
}

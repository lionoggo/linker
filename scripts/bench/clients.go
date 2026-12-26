//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// core is one client under test. prepare writes what start needs (outside
// the measured time); start launches fresh processes and returns at once:
// the caller times how long until the first request gets through.
type core interface {
	name() string
	version() string
	prepare(p profileSpec) error
	start(p profileSpec) error
	pids() []int // the processes whose memory and CPU count
	reload() error
	stop()
	alive() error
}

type env struct {
	o       *options
	dir     string // the run's work folder
	sec     secrets
	paths   map[string]string // downloaded cores
	pins    map[string]pin
	singbox map[string][]byte // Linker's compiled config per profile, for the official sing-box
	up      *upstream
	fwd     *forwarder
	ns      *netns
}

func newCore(e *env, name string) core {
	dir := filepath.Join(e.dir, name)
	switch name {
	case "linker":
		return &linkerCore{e: e, dir: dir, label: fmt.Sprintf("dev.linker.helper.bench%d", os.Getpid())}
	case "mihomo":
		return &yamlCore{e: e, dir: dir, cname: name}
	case "concord":
		return &yamlCore{e: e, dir: dir, cname: name}
	case "sing-box", "sing-box-nofp", "sing-box-nosniff", "sing-box-bare":
		return &singboxCore{e: e, dir: dir, variant: name}
	}
	return nil
}

// goMemer is a core that can say how its Go heap is used (Linker, from
// its diagnostics report), to tell live memory from heap Go keeps.
type goMemer interface {
	goMemory() (map[string]float64, error)
}

func (c *linkerCore) goMemory() (map[string]float64, error) {
	out, err := c.cli("diag", "export", "--output", "-")
	if err != nil {
		return nil, err
	}
	var d struct {
		Memory *struct {
			HeapInUse    float64 `json:"heap_in_use"`
			HeapIdle     float64 `json:"heap_idle"`
			HeapReleased float64 `json:"heap_released"`
			Sys          float64 `json:"sys"`
			Goroutines   float64 `json:"goroutines"`
		} `json:"memory"`
	}
	if err := json.Unmarshal(out, &d); err != nil {
		return nil, err
	}
	if d.Memory == nil {
		return nil, fmt.Errorf("no memory in the diagnostics report")
	}
	m := d.Memory
	const mb = 1 << 20
	return map[string]float64{
		"heap_in_use_mb": m.HeapInUse / mb,
		"heap_kept_mb":   (m.HeapIdle - m.HeapReleased) / mb,
		"sys_mb":         m.Sys / mb,
		"goroutines":     m.Goroutines,
	}, nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func procAlive(name string, ps ...*proc) error {
	for _, p := range ps {
		if p != nil && p.exited() {
			return fmt.Errorf("%s exited: %v", name, p.err)
		}
	}
	return nil
}

// ---- Linker ----

type linkerCore struct {
	e      *env
	dir    string
	label  string
	home   string
	daemon *proc
	helper *proc
}

func (c *linkerCore) name() string { return "linker" }

func (c *linkerCore) version() string { return linkerVersion(c.e.o.linker) }

// linkerVersion reads `linker --version`, which prints JSON when piped.
func linkerVersion(bin string) string {
	out, _ := exec.Command(bin, "--version").Output()
	var v struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(out, &v) == nil && v.Version != "" {
		return v.Version
	}
	return strings.TrimSpace(string(out))
}

func (c *linkerCore) cli(args ...string) ([]byte, error) {
	cmd := exec.Command(c.e.o.linker, append([]string{"--home", c.home, "--json"}, args...)...)
	cmd.Env = baseEnv(c.home)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("linker %s: %v: %s %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()), strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

func (c *linkerCore) startHelper() error {
	c.cleanHelper()
	p, err := spawn(spawnOpts{cpus: c.e.o.cpus.core, log: filepath.Join(c.dir, "helper.log"), env: baseEnv(c.home)},
		c.e.o.linker, "helper", "run", "--label", c.label, "--owner-uid", "0", "--owner-home", c.home)
	if err != nil {
		return err
	}
	c.helper = p
	sock := "/run/" + c.label + ".sock"
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(sock); err == nil {
			return nil
		}
		if p.exited() {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("Linker Helper did not start (see %s)", filepath.Join(c.dir, "helper.log"))
}

func (c *linkerCore) cleanHelper() {
	_ = os.Remove("/run/" + c.label + ".sock")
	_ = os.RemoveAll("/var/lib/" + c.label)
}

func (c *linkerCore) startDaemon() error {
	_ = os.Remove(filepath.Join(c.home, "daemon.json"))
	p, err := spawn(spawnOpts{cpus: c.e.o.cpus.core, log: filepath.Join(c.dir, "daemon.log"), env: baseEnv(c.home)},
		c.e.o.linker, "--home", c.home, "daemon", "run", "--addr", "127.0.0.1:19300", "--helper-label", c.label, "--no-updates")
	if err != nil {
		return err
	}
	c.daemon = p
	return nil
}

func (c *linkerCore) waitAPI() error {
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(filepath.Join(c.home, "daemon.json")); err == nil {
			if _, err := c.cli("status"); err == nil {
				return nil
			}
		}
		if c.daemon.exited() {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return fmt.Errorf("linker daemon did not answer (see %s)", filepath.Join(c.dir, "daemon.log"))
}

// prepare makes a fresh home with the profile imported and the core
// running when the daemon stopped, so start measures a relaunch: the
// daemon starts and resumes the core, as when the app opens.
func (c *linkerCore) prepare(p profileSpec) error {
	c.home = filepath.Join(c.dir, "home-"+p.String())
	_ = os.RemoveAll(c.home)
	if err := os.MkdirAll(c.home, 0o700); err != nil {
		return err
	}
	if p.tun {
		if err := c.startHelper(); err != nil {
			return err
		}
	}
	defer c.stop()
	if err := c.startDaemon(); err != nil {
		return err
	}
	if err := c.waitAPI(); err != nil {
		return err
	}
	if _, err := c.cli("settings", "set", "--listen", "127.0.0.1:"+strconv.Itoa(mixedPort), "--log-level", "warn",
		"--no-ipv6", "--no-update-reminders"); err != nil {
		return err
	}
	yml := filepath.Join(c.dir, p.String()+".yaml")
	if err := writeFile(yml, []byte(clashYAML(p, benchNodes(c.e.sec), false, ""))); err != nil {
		return err
	}
	if _, err := c.cli("profile", "import-clash", "--file", yml); err != nil {
		return err
	}
	if _, err := c.cli("core", "start"); err != nil {
		return err
	}
	if p.tun {
		if _, err := c.cli("tun", "on"); err != nil {
			return err
		}
	}
	out, err := c.cli("profile", "compile")
	if err != nil {
		return err
	}
	if c.e.singbox != nil {
		c.e.singbox[p.String()] = out
	}
	return writeFile(filepath.Join(c.dir, p.String()+".json"), out)
}

func (c *linkerCore) start(p profileSpec) error {
	if p.tun {
		if err := c.startHelper(); err != nil {
			return err
		}
	}
	return c.startDaemon()
}

func (c *linkerCore) pids() []int {
	var ps []int
	for _, p := range []*proc{c.daemon, c.helper} {
		if p != nil && !p.exited() {
			ps = append(ps, p.pid())
		}
	}
	return ps
}

func (c *linkerCore) reload() error {
	_, err := c.cli("rule", "add", "--rule", reloadRule)
	return err
}

func (c *linkerCore) stop() {
	c.daemon.stop(15 * time.Second)
	c.helper.stop(10 * time.Second)
	c.daemon, c.helper = nil, nil
	c.cleanHelper()
}

func (c *linkerCore) alive() error { return procAlive("linker", c.daemon, c.helper) }

// ---- mihomo and Concord: both read the Clash YAML as it is ----

type yamlCore struct {
	e     *env
	dir   string
	cname string
	spec  profileSpec
	p     *proc
}

func (c *yamlCore) name() string    { return c.cname }
func (c *yamlCore) version() string { return c.e.pins[c.cname].Version }
func (c *yamlCore) config() string  { return filepath.Join(c.dir, "config.yaml") }

func (c *yamlCore) prepare(p profileSpec) error {
	c.spec = p
	_ = os.RemoveAll(c.dir)
	return writeFile(c.config(), []byte(clashYAML(p, benchNodes(c.e.sec), c.cname == "mihomo", "")))
}

func (c *yamlCore) start(p profileSpec) error {
	var args []string
	if c.cname == "mihomo" {
		args = []string{"-d", c.dir, "-f", c.config()}
	} else {
		args = []string{"run", "-c", c.config(), "-d", c.dir}
	}
	var err error
	c.p, err = spawn(spawnOpts{cpus: c.e.o.cpus.core, log: filepath.Join(c.dir, "core.log"), env: baseEnv(c.dir), dir: c.dir},
		c.e.paths[c.cname], args...)
	return err
}

func (c *yamlCore) pids() []int {
	if c.p == nil || c.p.exited() {
		return nil
	}
	return []int{c.p.pid()}
}

// reload rewrites the profile with the extra rule and has the core read it
// again: mihomo through its controller, Concord on SIGHUP.
func (c *yamlCore) reload() error {
	if err := writeFile(c.config(), []byte(clashYAML(c.spec, benchNodes(c.e.sec), c.cname == "mihomo", reloadRule))); err != nil {
		return err
	}
	if c.cname != "mihomo" {
		return c.p.signal(syscall.SIGHUP)
	}
	body, _ := json.Marshal(map[string]string{"path": c.config()})
	req, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("http://127.0.0.1:%d/configs?force=true", ctlPort), bytes.NewReader(body))
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("mihomo PUT /configs: %s", resp.Status)
	}
	return nil
}

func (c *yamlCore) stop()        { c.p.stop(10 * time.Second); c.p = nil }
func (c *yamlCore) alive() error { return procAlive(c.cname, c.p) }

// ---- the official sing-box, running what Linker compiles ----

// singboxCore runs the official sing-box with Linker's compiled config.
// Its variants take one thing out of that config, to show what it costs:
// sing-box-nofp without the process lookup (route.find_process),
// sing-box-nosniff without the sniff action, sing-box-bare without both.
type singboxCore struct {
	e       *env
	dir     string
	cfg     map[string]any
	spec    profileSpec
	p       *proc
	variant string
}

func (c *singboxCore) name() string    { return c.variant }
func (c *singboxCore) version() string { return c.e.pins["sing-box"].Version }
func (c *singboxCore) config() string  { return filepath.Join(c.dir, "config.json") }

func (c *singboxCore) prepare(p profileSpec) error {
	c.spec = p
	raw, ok := c.e.singbox[p.String()]
	if !ok {
		return fmt.Errorf("no compiled config for %s", p)
	}
	_ = os.RemoveAll(c.dir)
	c.cfg = map[string]any{}
	if err := json.Unmarshal(raw, &c.cfg); err != nil {
		return fmt.Errorf("Linker's compiled config: %v", err)
	}
	// The one Linker-only piece of the TUN config, a DNS server that falls
	// back through a list (linker-dns-fallback), becomes the first server
	// of its list. The test traffic uses addresses, not names.
	if dns, ok := c.cfg["dns"].(map[string]any); ok {
		servers, _ := dns["servers"].([]any)
		byTag := map[string]map[string]any{}
		for _, s := range servers {
			if m, ok := s.(map[string]any); ok {
				if t, _ := m["tag"].(string); t != "" {
					byTag[t] = m
				}
			}
		}
		for i, s := range servers {
			m, _ := s.(map[string]any)
			if m == nil || m["type"] != "linker-dns-fallback" {
				continue
			}
			list, _ := m["servers"].([]any)
			if len(list) == 0 {
				return fmt.Errorf("linker-dns-fallback without servers")
			}
			first, _ := list[0].(string)
			repl := map[string]any{}
			for k, v := range byTag[first] {
				repl[k] = v
			}
			repl["tag"] = m["tag"]
			servers[i] = repl
		}
	}
	if route, ok := c.cfg["route"].(map[string]any); ok {
		if c.variant == "sing-box-nofp" || c.variant == "sing-box-bare" {
			delete(route, "find_process")
		}
		if c.variant == "sing-box-nosniff" || c.variant == "sing-box-bare" {
			rules, _ := route["rules"].([]any)
			kept := rules[:0]
			for _, r := range rules {
				if m, ok := r.(map[string]any); ok && m["action"] == "sniff" {
					continue
				}
				kept = append(kept, r)
			}
			route["rules"] = kept
		}
	}
	// Its own log and cache, in this folder; the rest as Linker wrote it.
	c.cfg["log"] = map[string]any{"level": "warn", "timestamp": true}
	if exp, ok := c.cfg["experimental"].(map[string]any); ok {
		if cf, ok := exp["cache_file"].(map[string]any); ok {
			cf["path"] = filepath.Join(c.dir, "cache.db")
		}
	}
	return c.write()
}

func (c *singboxCore) write() error {
	b, err := json.MarshalIndent(c.cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(c.config(), b)
}

func (c *singboxCore) start(p profileSpec) error {
	var err error
	c.p, err = spawn(spawnOpts{cpus: c.e.o.cpus.core, log: filepath.Join(c.dir, "core.log"), env: baseEnv(c.dir), dir: c.dir},
		c.e.paths["sing-box"], "run", "-c", c.config(), "-D", c.dir)
	return err
}

func (c *singboxCore) pids() []int {
	if c.p == nil || c.p.exited() {
		return nil
	}
	return []int{c.p.pid()}
}

// reload puts the extra rule first in the route rules and sends SIGHUP.
func (c *singboxCore) reload() error {
	direct := ""
	outs, _ := c.cfg["outbounds"].([]any)
	for _, o := range outs {
		if m, ok := o.(map[string]any); ok && m["type"] == "direct" {
			direct, _ = m["tag"].(string)
			break
		}
	}
	if direct == "" {
		return fmt.Errorf("compiled config has no direct outbound")
	}
	route, _ := c.cfg["route"].(map[string]any)
	if route == nil {
		return fmt.Errorf("compiled config has no route")
	}
	rules, _ := route["rules"].([]any)
	rule := map[string]any{"ip_cidr": []string{originIP + "/32"}, "action": "route", "outbound": direct}
	route["rules"] = append([]any{rule}, rules...)
	if err := c.write(); err != nil {
		return err
	}
	return c.p.signal(syscall.SIGHUP)
}

func (c *singboxCore) stop()        { c.p.stop(10 * time.Second); c.p = nil }
func (c *singboxCore) alive() error { return procAlive("sing-box", c.p) }

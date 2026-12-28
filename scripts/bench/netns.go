//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// cpuLayout pins the pieces to separate CPUs so they do not take each
// other's time: the core under test, the upstream (proxy server, origin,
// iperf3 server) and the load (this process, the iperf3 client).
type cpuLayout struct{ core, server, load string }

func parseCPUs(s string) (cpuLayout, error) {
	var l cpuLayout
	if s == "" {
		if runtime.NumCPU() < 4 {
			return l, nil
		}
		return cpuLayout{core: "0-1", server: "2", load: "3"}, nil
	}
	if s == "none" {
		return l, nil
	}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return l, fmt.Errorf("--cpus: %q is not name=list", part)
		}
		switch k {
		case "core":
			l.core = v
		case "server":
			l.server = v
		case "load":
			l.load = v
		default:
			return l, fmt.Errorf("--cpus: unknown name %q (core, server, load)", k)
		}
	}
	return l, nil
}

func (l cpuLayout) String() string {
	if l.core == "" {
		return "not pinned"
	}
	return fmt.Sprintf("core %s, server %s, load %s", l.core, l.server, l.load)
}

// pinSelf moves this process (every thread) to the load CPUs.
func pinSelf(cpus string) error {
	if cpus == "" {
		return nil
	}
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if out, err := exec.Command("taskset", "-a", "-p", "-c", cpus, t.Name()).CombinedOutput(); err != nil {
			return fmt.Errorf("taskset: %v: %s", err, out)
		}
	}
	return nil
}

// netns is the upstream namespace, held open by a sleeping process.
type netns struct {
	holder *exec.Cmd
	pid    int
}

func sh(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func (n *netns) sh(name string, args ...string) error {
	return sh("nsenter", append([]string{"-t", strconv.Itoa(n.pid), "-n", "--", name}, args...)...)
}

// checkPrivate refuses to run in a namespace with real interfaces: the
// setup adds routes, and TUN mode would capture the machine's traffic.
func checkPrivate() error {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return err
	}
	var ifs []string
	for _, line := range strings.Split(string(data), "\n")[2:] {
		name, _, ok := strings.Cut(line, ":")
		if name = strings.TrimSpace(name); ok && name != "lo" {
			ifs = append(ifs, name)
		}
	}
	if len(ifs) > 0 {
		return fmt.Errorf("not in a private network namespace (found %s); run under unshare -n (make bench does)", strings.Join(ifs, " "))
	}
	return nil
}

func setupNet() (*netns, error) {
	if err := checkPrivate(); err != nil {
		return nil, err
	}
	if err := sh("ip", "link", "set", "lo", "up"); err != nil {
		return nil, err
	}
	holder := exec.Command("unshare", "-n", "sleep", "infinity")
	holder.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := holder.Start(); err != nil {
		return nil, err
	}
	n := &netns{holder: holder, pid: holder.Process.Pid}
	self, _ := os.Readlink("/proc/self/ns/net")
	for i := 0; ; i++ {
		other, _ := os.Readlink(fmt.Sprintf("/proc/%d/ns/net", n.pid))
		if other != "" && other != self {
			break
		}
		if i > 200 {
			n.close()
			return nil, fmt.Errorf("upstream namespace did not appear")
		}
		time.Sleep(10 * time.Millisecond)
	}
	steps := []func() error{
		func() error { return sh("ip", "link", "add", "bc0", "type", "veth", "peer", "name", "bu0") },
		func() error { return sh("ip", "link", "set", "bu0", "netns", strconv.Itoa(n.pid)) },
		func() error { return sh("ip", "addr", "add", clientIP+"/30", "dev", "bc0") },
		func() error { return sh("ip", "link", "set", "bc0", "up") },
		// A default route, as on a real machine: TUN mode follows it to
		// find the interface its own traffic leaves by.
		func() error { return sh("ip", "route", "add", "default", "via", gatewayIP, "dev", "bc0") },
		func() error { return n.sh("ip", "link", "set", "lo", "up") },
		func() error { return n.sh("ip", "addr", "add", gatewayIP+"/30", "dev", "bu0") },
		func() error { return n.sh("ip", "addr", "add", serverIP+"/32", "dev", "bu0") },
		func() error { return n.sh("ip", "addr", "add", originIP+"/32", "dev", "bu0") },
		func() error { return n.sh("ip", "link", "set", "bu0", "up") },
		// Anything else (a core looking for the internet: DNS, updates)
		// fails at once instead of waiting for a timeout.
		func() error { return n.sh("sysctl", "-q", "-w", "net.ipv4.ip_forward=1") },
		func() error { return n.sh("ip", "route", "add", "unreachable", "default") },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			n.close()
			return nil, err
		}
	}
	return n, nil
}

func (n *netns) close() {
	if n.holder != nil && n.holder.Process != nil {
		_ = n.holder.Process.Kill()
		_ = n.holder.Wait()
	}
	_ = exec.Command("ip", "link", "del", "bc0").Run()
}

// proc is a started program. Wrappers (nsenter, taskset) exec into it, so
// its pid is the program's own.
type proc struct {
	name string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

type spawnOpts struct {
	ns   *netns // run in the upstream namespace
	cpus string
	log  string
	env  []string
	dir  string
}

func spawn(o spawnOpts, name string, args ...string) (*proc, error) {
	argv := append([]string{name}, args...)
	if o.cpus != "" {
		argv = append([]string{"taskset", "-c", o.cpus}, argv...)
	}
	if o.ns != nil {
		argv = append([]string{"nsenter", "-t", strconv.Itoa(o.ns.pid), "-n", "--"}, argv...)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Dir = o.dir
	cmd.Env = o.env
	if cmd.Env == nil {
		cmd.Env = baseEnv("")
	}
	if o.log != "" {
		f, err := os.OpenFile(o.log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		cmd.Stdout, cmd.Stderr = f, f
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &proc{name: name, cmd: cmd, done: make(chan struct{})}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	return p, nil
}

// baseEnv is a small, fixed environment, so nothing from the caller's
// (proxy variables, LINKER_*, GOGC) reaches the cores.
func baseEnv(home string) []string {
	if home == "" {
		home = os.TempDir()
	}
	return []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + home, "LANG=C.UTF-8"}
}

func (p *proc) pid() int { return p.cmd.Process.Pid }

func (p *proc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func (p *proc) signal(sig syscall.Signal) error { return p.cmd.Process.Signal(sig) }

// stop ends the program with SIGTERM, then SIGKILL after the grace time,
// and sweeps its process group.
func (p *proc) stop(grace time.Duration) {
	if p == nil || p.exited() {
		return
	}
	_ = p.signal(syscall.SIGTERM)
	select {
	case <-p.done:
	case <-time.After(grace):
		_ = p.signal(syscall.SIGKILL)
		<-p.done
	}
	_ = syscall.Kill(-p.pid(), syscall.SIGKILL)
}

func raiseNoFile() {
	lim := syscall.Rlimit{Cur: 1 << 16, Max: 1 << 16}
	var cur syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &cur) == nil && cur.Max > lim.Max {
		lim.Max = cur.Max
	}
	_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim)
}

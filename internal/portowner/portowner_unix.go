//go:build !windows

package portowner

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func listening(port int) (Owner, bool) {
	if o, ok := viaLsof(port); ok {
		return o, true
	}
	if runtime.GOOS == "linux" {
		return viaProc(port)
	}
	return Owner{}, false
}

// viaLsof asks lsof (macOS; most Linux desktops): -F p prints the pid.
func viaLsof(port int) (Owner, bool) {
	path, err := exec.LookPath("lsof")
	if err != nil {
		for _, p := range []string{"/usr/sbin/lsof", "/usr/bin/lsof"} {
			if _, err := os.Stat(p); err == nil {
				path = p
			}
		}
	}
	if path == "" {
		return Owner{}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, path, "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fpc").Output()
	var o Owner
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "p") && o.PID == 0:
			o.PID, _ = strconv.Atoi(line[1:])
		case strings.HasPrefix(line, "c") && o.Exe == "":
			o.Exe = line[1:]
		}
	}
	if o.PID <= 0 {
		return Owner{}, false
	}
	if exe := exeOf(o.PID); exe != "" {
		o.Exe = exe
	}
	return o, true
}

// exeOf is a process's full executable path where the OS tells.
func exeOf(pid int) string {
	if runtime.GOOS == "linux" {
		p, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
		return p
	}
	out, err := exec.Command("/bin/ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	p := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// viaProc reads /proc (Linux without lsof): the listening socket's inode
// in /proc/net/tcp{,6}, then the process with that socket open.
func viaProc(port int) (Owner, bool) {
	inodes := map[string]bool{}
	hexPort := strings.ToUpper(strconv.FormatInt(int64(port), 16))
	for len(hexPort) < 4 {
		hexPort = "0" + hexPort
	}
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		fh, err := os.Open(f)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			// local_address rem_address st ... inode (field 9)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			if i := strings.LastIndex(fields[1], ":"); i >= 0 && fields[1][i+1:] == hexPort {
				inodes["socket:["+fields[9]+"]"] = true
			}
		}
		fh.Close()
	}
	if len(inodes) == 0 {
		return Owner{}, false
	}
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		fds, err := os.ReadDir("/proc/" + p.Name() + "/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			if l, err := os.Readlink("/proc/" + p.Name() + "/fd/" + fd.Name()); err == nil && inodes[l] {
				return Owner{PID: pid, Exe: exeOf(pid)}, true
			}
		}
	}
	return Owner{}, false
}

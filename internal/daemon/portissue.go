package daemon

import (
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/portowner"
	"github.com/chenhg5/linker/internal/profile"
)

var busyRe = regexp.MustCompile(`listen tcp ([^ ]+?): bind: (?:address already in use|Only one usage of each socket address)`)

// portIssue recognizes a start failure caused by a listen address another
// program holds, says which setting it is, and finds a free port next to it.
func portIssue(msg string, p *profile.Profile) *api.StartIssue {
	addr := ""
	if m := busyRe.FindStringSubmatch(msg); m != nil {
		addr = m[1]
	} else if strings.Contains(msg, "address already in use") || strings.Contains(msg, "Only one usage of each socket address") {
		addr = p.Listen // the core did not say which; the main port is the usual one
	} else {
		return nil
	}
	var setting string
	for _, l := range listenSettings(p) {
		if l[1] != "" && l[1] == addr {
			setting = l[0]
			break
		}
	}
	if setting == "" {
		// Not one of Linker's own listen settings: still a busy port, but
		// there is no setting to change here.
		return &api.StartIssue{Reason: "port_in_use", Listen: addr}
	}
	return &api.StartIssue{Reason: "port_in_use", Setting: setting, Listen: addr, FreeListen: freeNear(addr, p)}
}

// namePortHolder says which program listens on the busy address, where
// the system tells.
func (s *Service) namePortHolder(issue *api.StartIssue) {
	_, p, err := net.SplitHostPort(issue.Listen)
	if err != nil {
		return
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return
	}
	o, ok := portowner.Listening(port)
	if !ok {
		return
	}
	issue.HolderPID, issue.HolderName = o.PID, o.Name()
	self := s.appExe
	if self == "" {
		self, _ = os.Executable()
	}
	issue.HolderLinker = o.PID != os.Getpid() && o.Exe != "" && sameFile(o.Exe, self)
}

// sameFile: two paths name the same file.
func sameFile(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

// freeNear returns the first address after addr (same host, up to 50 ports
// on) that is free now and is not another of Linker's own listen settings.
func freeNear(addr string, p *profile.Profile) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return ""
	}
	for i := n + 1; i <= n+50 && i <= 65535; i++ {
		cand := net.JoinHostPort(host, strconv.Itoa(i))
		if linkerPort(p, strconv.Itoa(i)) {
			continue
		}
		ln, err := net.Listen("tcp", cand)
		if err != nil {
			continue
		}
		ln.Close()
		return cand
	}
	return ""
}

// linkerPort: one of Linker's own ports already uses this port number.
func linkerPort(p *profile.Profile, port string) bool {
	for _, l := range listenSettings(p) {
		if _, lp, err := net.SplitHostPort(l[1]); err == nil && lp == port {
			return true
		}
	}
	for _, l := range p.Listeners {
		if _, lp, err := net.SplitHostPort(l.Listen); err == nil && lp == port {
			return true
		}
	}
	return false
}

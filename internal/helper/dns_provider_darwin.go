package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func (macDNS) IndependentDNS(address string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-iUDP:53", "-Fptn")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) && exited.ExitCode() == 1 && len(out) == 0 && benignLsofStderr(stderr.String()) {
			return false, nil // lsof uses exit 1 for no matching sockets
		}
		return false, fmt.Errorf("inspect DNS listeners: %w", err)
	}
	if !benignLsofStderr(stderr.String()) {
		return false, errors.New("DNS listener inspection was incomplete")
	}
	return independentDNSListener(string(out), address, os.Getpid())
}

// lsof's field output contains socket metadata only, never traffic or
// credentials. A connected UDP client whose remote port is 53 is not a
// local DNS listener. Unknown address-family evidence is an error.
func independentDNSListener(output, address string, ownPID int) (bool, error) {
	want, err := netip.ParseAddr(address)
	if err != nil {
		return false, err
	}
	want = want.Unmap()
	pid, family := 0, ""
	seenOwner := false
	for _, line := range strings.Split(output, "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, err = strconv.Atoi(line[1:])
			if err != nil || pid <= 0 {
				return false, errors.New("invalid DNS listener owner")
			}
			family = ""
			seenOwner = true
		case 'f':
			family = ""
		case 't':
			family = line[1:]
		case 'n':
			if pid == ownPID || strings.Contains(line, "->") {
				continue
			}
			host, port, splitErr := net.SplitHostPort(line[1:])
			if splitErr != nil {
				return false, errors.New("unrecognized DNS listener address")
			}
			if port != "53" {
				continue
			}
			if pid == 0 {
				return false, errors.New("unknown DNS listener owner")
			}
			if host == "*" {
				// A macOS IPv6 wildcard socket is dual-stack unless it
				// asked otherwise, so it may well answer on an IPv4
				// address too: keep the address (never overwrite what
				// another provider may serve).
				if family == "IPv4" && want.Is4() || family == "IPv6" {
					return true, nil
				}
				return false, errors.New("cannot verify wildcard DNS listener address family")
			}
			if addr, parseErr := netip.ParseAddr(host); parseErr == nil && addr.Unmap() == want {
				if pid == 0 {
					return false, errors.New("unknown DNS listener owner")
				}
				return true, nil
			}
		}
	}
	if !seenOwner {
		return false, errors.New("DNS listener output contained no owner metadata")
	}
	return false, nil
}

// benignLsofStderr: lsof warns on stderr about file systems it cannot stat
// (a stale network mount) and still lists every socket; only such warnings
// leave the inspection complete.
func benignLsofStderr(stderr string) bool {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "lsof: WARNING:") || strings.HasPrefix(line, "Output information may be incomplete") {
			continue
		}
		return false
	}
	return true
}

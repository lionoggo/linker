package helper

import (
	"context"
	"fmt"
	"net/netip"
	"os/exec"
	"strings"
	"time"
)

const networksetup = "/usr/sbin/networksetup"

type macDNS struct{}

func dnsCommand(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, networksetup, args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("networksetup %s failed: %w", args[0], err)
	}
	// networksetup may print an error and nevertheless exit successfully.
	if strings.Contains(string(b), "** Error:") {
		return nil, fmt.Errorf("networksetup %s reported an error", args[0])
	}
	return b, nil
}
func (macDNS) Services() ([]string, error) {
	out, err := dnsCommand("-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	return parseNetworkServices(string(out)), nil
}

// parseNetworkServices keeps service names byte-for-byte: macOS allows two
// services whose names differ only by trailing whitespace, and networksetup
// treats them as different services.
func parseNetworkServices(out string) []string {
	var svcs []string
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i == 0 || line == "" || strings.HasPrefix(line, "*") {
			continue
		}
		svcs = append(svcs, line)
	}
	return svcs
}

// AllServices also lists disabled services (marked "*" by networksetup):
// they exist, so their recovery entries are kept.
func (macDNS) AllServices() ([]string, error) {
	out, err := dnsCommand("-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	var svcs []string
	for i, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i == 0 || line == "" {
			continue
		}
		svcs = append(svcs, strings.TrimPrefix(line, "*"))
	}
	return svcs, nil
}

func (macDNS) Read(svc string) ([]string, error) {
	out, err := dnsCommand("-getdnsservers", svc)
	if err != nil {
		return nil, err
	}
	var ips []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if _, err := netip.ParseAddr(line); err != nil {
			if strings.Contains(line, "There aren't any DNS Servers set") {
				return nil, nil
			}
			return nil, fmt.Errorf("unrecognized DNS response for service %q", svc)
		}
		ips = append(ips, line)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("empty DNS response for service %q", svc)
	}
	return ips, nil
}
func (macDNS) Write(svc string, ips []string) error {
	args := append([]string{"-setdnsservers", svc}, ips...)
	if len(ips) == 0 {
		args = append(args, "Empty")
	}
	_, err := dnsCommand(args...)
	return err
}
func prepareDNSAt(dir, addr string) error { return (dnsManager{dir, macDNS{}}).prepare(addr) }
func pointDNSAt(dir, addr string) error   { return (dnsManager{dir, macDNS{}}).apply(addr) }
func restoreDNS(dir string) error         { return (dnsManager{dir, macDNS{}}).restore() }
func flushDNS() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/dscacheutil", "-flushcache").Run()
	_ = exec.CommandContext(ctx, "/usr/bin/killall", "-HUP", "mDNSResponder").Run()
}

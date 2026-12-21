package sysproxy

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// DisableOwned clears only settings still pointing at Linker's endpoint.
// User or other application changes are preserved, protocol by protocol.
func DisableOwned(host string, port int) error {
	svcs, err := services()
	if err != nil {
		return err
	}
	return disableOwnedServices(svcs, networksetup, host, port)
}

func disableOwnedServices(svcs []string, run func(...string) (string, error), host string, port int) error {
	var errs []error
	for _, svc := range svcs {
		for _, kind := range []struct{ read, write string }{
			{"-getwebproxy", "-setwebproxystate"}, {"-getsecurewebproxy", "-setsecurewebproxystate"}, {"-getsocksfirewallproxy", "-setsocksfirewallproxystate"},
		} {
			// A service that refuses the read (a VPN, iPhone USB) has no
			// proxy of Linker's: leave it alone rather than fail the whole
			// recovery. Any other read failure (a timeout) is unknown: it
			// may still point at Linker, so ownership is kept for a retry.
			out, err := run(kind.read, svc)
			if errors.Is(err, errRefused) {
				continue
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("read proxy %s on %q: %w", kind.read, svc, err))
				continue
			}
			if !pointsAt(out, host, port) {
				continue
			}
			_, err = run(kind.write, svc, "off")
			if err == nil {
				out, err = run(kind.read, svc)
				if err == nil && pointsAt(out, host, port) {
					err = errors.New("system proxy disable did not persist")
				}
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("restore proxy %s on %q: %w", kind.read, svc, err))
			}
		}
	}
	return errors.Join(errs...)
}

// pointsAt reports a setting that is on and names host:port. Anything it
// cannot read as that (off, no server, an odd port) is not Linker's.
func pointsAt(out, host string, port int) bool {
	var enabled, server, portText string
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Enabled":
			enabled = strings.TrimSpace(value)
		case "Server":
			server = strings.TrimSpace(value)
		case "Port":
			portText = strings.TrimSpace(value)
		}
	}
	if enabled != "Yes" || server == "" {
		return false
	}
	if p, err := strconv.Atoi(portText); err != nil || p != port {
		return false
	}
	a, aerr := netip.ParseAddr(strings.Trim(server, "[]"))
	b, berr := netip.ParseAddr(strings.Trim(host, "[]"))
	if aerr == nil && berr == nil {
		return a.Unmap() == b.Unmap()
	}
	return strings.EqualFold(strings.TrimSuffix(server, "."), strings.TrimSuffix(host, ".")) ||
		server == "localhost" && net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()
}

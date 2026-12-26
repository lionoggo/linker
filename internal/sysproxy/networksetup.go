package sysproxy

import (
	"errors"
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
)

// networkSetup is the macOS proxy settings, changed with networksetup.
// run runs it with args and returns its output; tests replace it.
type networkSetup struct {
	run func(args ...string) (string, error)
}

// proxyKinds are the settings Linker changes: networksetup's names for
// HTTP, HTTPS and SOCKS.
var proxyKinds = []string{"webproxy", "securewebproxy", "socksfirewallproxy"}

// adminRequired: networksetup refused because the change needs an
// administrator (a standard account, or System Settings › Privacy &
// Security › Advanced asks for one). It then exits with status 14 and
// says "Command requires admin privileges".
func adminRequired(exitCode int, out string) bool {
	return exitCode == 14 || strings.Contains(strings.ToLower(out), "requires admin privileges")
}

// services returns enabled network services (lines starting with * are disabled).
func (n networkSetup) services() ([]string, error) {
	out, err := n.run("-listallnetworkservices")
	if err != nil {
		return nil, err
	}
	return parseServices(out), nil
}

// parseServices keeps service names byte-for-byte: macOS allows two services
// whose names differ only by trailing whitespace, and networksetup treats
// them as different services.
func parseServices(out string) []string {
	var svcs []string
	for i, line := range strings.Split(out, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if i == 0 || line == "" || strings.HasPrefix(line, "*") {
			continue // first line is an explanatory header
		}
		svcs = append(svcs, line)
	}
	return svcs
}

func (n networkSetup) enable(host string, port int) error {
	svcs, err := n.services()
	if err != nil {
		return err
	}
	return enableServices(svcs, n.run, host, port)
}

// enableServices sets the proxy service by service. A service that refuses
// the setting (a VPN or Network Extension service prints "** Error:") does
// not keep the others from getting it: enabling succeeds when at least one
// service took every setting, and the refusals are logged. Needing an
// administrator is not about one service: it ends at the first command,
// and the error comes back as it was.
func enableServices(svcs []string, run func(...string) (string, error), host string, port int) error {
	p := strconv.Itoa(port)
	var bypass []string
	for _, b := range Bypass {
		if b != "<local>" {
			bypass = append(bypass, b)
		}
	}
	var errs []error
	ok := 0
	for _, s := range svcs {
		err := func() error {
			for _, kind := range proxyKinds {
				if _, err := run("-set"+kind, s, host, p); err != nil {
					return err
				}
			}
			_, err := run(append([]string{"-setproxybypassdomains", s}, bypass...)...)
			return err
		}()
		if errors.Is(err, ErrAdminRequired) {
			return err
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("service %q: %w", s, err))
			continue
		}
		ok++
	}
	if ok == 0 && len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, err := range errs {
		log.Printf("sysproxy: %v; other services were set", err)
	}
	return nil
}

// disable turns the proxy off on every service it can, then reports the
// ones that refused.
func (n networkSetup) disable() error {
	svcs, err := n.services()
	if err != nil {
		return err
	}
	return disableServices(svcs, n.run)
}

func disableServices(svcs []string, run func(...string) (string, error)) error {
	var errs []error
	for _, s := range svcs {
		for _, kind := range proxyKinds {
			_, err := run("-set"+kind+"state", s, "off")
			if errors.Is(err, ErrAdminRequired) {
				return err
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("service %q: %w", s, err))
			}
		}
	}
	return errors.Join(errs...)
}

// read is one proxy setting of service s: whether it is on, and its
// host:port.
func (n networkSetup) read(kind, s string) (on bool, server string, err error) {
	out, err := n.run("-get"+kind, s)
	if err != nil {
		return false, "", err
	}
	var host, port string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Enabled":
			on = strings.TrimSpace(v) == "Yes"
		case "Server":
			host = strings.TrimSpace(v)
		case "Port":
			port = strings.TrimSpace(v)
		}
	}
	return on, net.JoinHostPort(host, port), nil
}

func (n networkSetup) get() (Status, error) {
	svcs, err := n.services()
	if err != nil {
		return Status{}, err
	}
	st := Status{}
	for _, s := range svcs {
		on, server, err := n.read("webproxy", s)
		if err != nil || !on {
			continue
		}
		st.Enabled = true
		st.Server = server
		st.Services = append(st.Services, s)
	}
	return st, nil
}

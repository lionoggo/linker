package sysproxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// errRefused: networksetup answered, but refused the request for that
// service ("** Error:", e.g. a VPN service without proxy settings).
var errRefused = errors.New("the service refused the request")

func networksetup(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", args...).CombinedOutput()
	return networksetupResult(args[0], string(out), err)
}

// networksetupResult: "** Error:" output is a refusal whatever the exit
// status (a missing service exits 8); any other failure (a timeout kill)
// is unknown.
func networksetupResult(cmd, out string, err error) (string, error) {
	if strings.Contains(out, "** Error:") {
		return "", fmt.Errorf("networksetup %s: %s: %w", cmd, strings.TrimSpace(out), errRefused)
	}
	if err != nil {
		return "", fmt.Errorf("networksetup %s: %v: %s", cmd, err, strings.TrimSpace(out))
	}
	return out, nil
}

// services returns enabled network services (lines starting with * are disabled).
func services() ([]string, error) {
	out, err := networksetup("-listallnetworkservices")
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

func enable(host string, port int) error {
	svcs, err := services()
	if err != nil {
		return err
	}
	return enableServices(svcs, networksetup, host, port)
}

// enableServices sets the proxy service by service. A service that refuses
// the setting (a VPN or Network Extension service prints "** Error:") does
// not keep the others from getting it: enabling succeeds when at least one
// service took every setting, and the refusals are logged.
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
			for _, kind := range []string{"-setwebproxy", "-setsecurewebproxy", "-setsocksfirewallproxy"} {
				if _, err := run(kind, s, host, p); err != nil {
					return err
				}
			}
			_, err := run(append([]string{"-setproxybypassdomains", s}, bypass...)...)
			return err
		}()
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
func disable() error {
	svcs, err := services()
	if err != nil {
		return err
	}
	return disableServices(svcs, networksetup)
}

func disableServices(svcs []string, run func(...string) (string, error)) error {
	var errs []error
	for _, s := range svcs {
		for _, kind := range []string{"-setwebproxystate", "-setsecurewebproxystate", "-setsocksfirewallproxystate"} {
			if _, err := run(kind, s, "off"); err != nil {
				errs = append(errs, fmt.Errorf("service %q: %w", s, err))
			}
		}
	}
	return errors.Join(errs...)
}

func get() (Status, error) {
	svcs, err := services()
	if err != nil {
		return Status{}, err
	}
	st := Status{}
	for _, s := range svcs {
		out, err := networksetup("-getwebproxy", s)
		if err != nil {
			continue
		}
		var enabled bool
		var server, port string
		for _, line := range strings.Split(out, "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "Enabled":
				enabled = strings.TrimSpace(v) == "Yes"
			case "Server":
				server = strings.TrimSpace(v)
			case "Port":
				port = strings.TrimSpace(v)
			}
		}
		if enabled {
			st.Enabled = true
			st.Server = server + ":" + port
			st.Services = append(st.Services, s)
		}
	}
	return st, nil
}

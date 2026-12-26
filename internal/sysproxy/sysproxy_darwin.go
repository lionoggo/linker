package sysproxy

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// errRefused: networksetup answered, but refused the request for that
// service ("** Error:", e.g. a VPN service without proxy settings).
var errRefused = errors.New("the service refused the request")

var system = networkSetup{run: networksetup}

func networksetup(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/networksetup", args...).CombinedOutput()
	return networksetupResult(args[0], string(out), err)
}

// networksetupResult: a change only an administrator may make is
// ErrAdminRequired. Other "** Error:" output is a refusal whatever the exit
// status (a missing service exits 8); any other failure (a timeout kill)
// is unknown.
func networksetupResult(cmd, out string, err error) (string, error) {
	text := strings.TrimSpace(out)
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	}
	if err != nil && adminRequired(code, text) {
		return "", fmt.Errorf("networksetup %s: %w: %s", cmd, ErrAdminRequired, text)
	}
	if strings.Contains(out, "** Error:") {
		return "", fmt.Errorf("networksetup %s: %s: %w", cmd, text, errRefused)
	}
	if err != nil {
		return "", fmt.Errorf("networksetup %s: %v: %s", cmd, err, text)
	}
	return out, nil
}

func services() ([]string, error)        { return system.services() }
func enable(host string, port int) error { return system.enable(host, port) }
func disable() error                     { return system.disable() }
func get() (Status, error)               { return system.get() }

// effective reads `scutil --proxy`, the proxies apps get from
// SystemConfiguration (CFNetwork), for the network in use.
func effective() (Proxies, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return Proxies{}, fmt.Errorf("scutil --proxy: %v", err)
	}
	return parseScutil(string(out)), nil
}

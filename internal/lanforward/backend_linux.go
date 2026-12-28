package lanforward

import (
	"fmt"
	"os"
	"strings"
)

// System is this computer's forwarding: on Linux one IPv4 switch,
// /proc/sys/net/ipv4/ip_forward (key "ipv4").
type System struct {
	// Proc is the procfs root (tests); "" is /proc.
	Proc string
}

func (s System) path(key string) (string, error) {
	if key != "ipv4" {
		return "", fmt.Errorf("unknown forwarding switch %q", key)
	}
	root := s.Proc
	if root == "" {
		root = "/proc"
	}
	return root + "/sys/net/ipv4/ip_forward", nil
}

func (s System) Get(key string) (bool, error) {
	p, err := s.path(key)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(b)) == "1", nil
}

func (s System) Set(key string, on bool) error {
	p, err := s.path(key)
	if err != nil {
		return err
	}
	v := "0\n"
	if on {
		v = "1\n"
	}
	return os.WriteFile(p, []byte(v), 0o644)
}

// Keys are the switches to turn on for the gateway (Linux forwards on
// every interface once the switch is on).
func Keys(lan, tun string) ([]string, error) { return []string{"ipv4"}, nil }

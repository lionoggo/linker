package lanforward

import (
	"fmt"
	"os/exec"
	"strings"
)

// System is this computer's forwarding: on macOS one IPv4 switch,
// net.inet.ip.forwarding (key "ipv4").
type System struct{}

func sysctlName(key string) (string, error) {
	if key != "ipv4" {
		return "", fmt.Errorf("unknown forwarding switch %q", key)
	}
	return "net.inet.ip.forwarding", nil
}

func (System) Get(key string) (bool, error) {
	name, err := sysctlName(key)
	if err != nil {
		return false, err
	}
	out, err := exec.Command("/usr/sbin/sysctl", "-n", name).Output()
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) == "1", nil
}

func (System) Set(key string, on bool) error {
	name, err := sysctlName(key)
	if err != nil {
		return err
	}
	v := "0"
	if on {
		v = "1"
	}
	if out, err := exec.Command("/usr/sbin/sysctl", "-w", name+"="+v).CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Keys are the switches to turn on for the gateway (lan and tun are not
// needed: macOS forwards on every interface).
func Keys(lan, tun string) ([]string, error) { return []string{"ipv4"}, nil }

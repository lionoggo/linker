//go:build darwin && !ios

package power

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type SystemSleep struct{}

func (SystemSleep) Read() (bool, error) {
	b, err := pmset("-g")
	if err != nil {
		return false, err
	}
	return parseSleepDisabled(string(b))
}
func parseSleepDisabled(s string) (bool, error) {
	if !strings.Contains(s, "System-wide power settings:") {
		return false, errors.New("pmset did not report system-wide power settings")
	}
	for _, l := range strings.Split(s, "\n") {
		f := strings.Fields(l)
		if len(f) > 0 && f[0] == "SleepDisabled" {
			if len(f) == 2 && (f[1] == "0" || f[1] == "1") {
				return f[1] == "1", nil
			}
			return false, errors.New("invalid SleepDisabled value")
		}
	}
	// pmset omits an unset SleepDisabled key; the system default is false.
	return false, nil
}
func (SystemSleep) Write(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := pmset("-a", "disablesleep", v)
	return err
}
func pmset(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "/usr/bin/pmset", args...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("pmset: %w: %s", err, strings.TrimSpace(string(b)))
	}
	return b, nil
}

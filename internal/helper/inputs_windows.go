//go:build windows

package helper

import (
	"context"
	"errors"
	"io"

	"github.com/chenhg5/linker/internal/core"
)

// Windows privileged Check/Start remain disabled by beforeConfig until M2.
// Even if that gate is changed accidentally, never give the core a source path
// to reopen. Client-token authorization and copying from its held handle must
// replace this rejection before Windows file inputs can be activated.
func prepareConfig(config []byte, home, dir string, owner int) (preparedConfig, error) {
	b, err := sanitizeConfig(config, dir, owner, func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		return "", errors.New("helper: Windows file inputs require client-token authorization and private copies")
	})
	return preparedConfig{data: b}, err
}

// Sanitize's public validation path only inspects metadata. Production config
// preparation above cannot return the original path to a privileged core.
func validateInputPath(p, home string) (string, error) {
	if p == "" {
		return "", nil
	}
	pin, err := pinWindowsInput(p, home, nativeWindowsInputs{})
	if err != nil {
		return "", err
	}
	defer pin.close()
	return p, nil
}

// UpdateRuleSet: no rule set runs from a private copy here.
func (f *filtered) UpdateRuleSet(context.Context, string, string, int64, io.Reader) error {
	return core.ErrRuleSetUpdateUnsupported
}

func removeLeftInputs(string) error { return nil }

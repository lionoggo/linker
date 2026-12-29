//go:build !darwin && !linux && !windows

package helper

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenhg5/linker/internal/core"
)

// Windows privileged Check/Start remain disabled by beforeConfig until M2.
func prepareConfig(config []byte, home, dir string, _ int) (preparedConfig, error) {
	b, err := Sanitize(config, home, dir)
	return preparedConfig{data: b}, err
}

func validateInputPath(p, home string) (string, error) {
	if p == "" {
		return p, nil
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("file must be an absolute path inside your home folder")
	}
	realHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		real = filepath.Clean(p)
	}
	rel, err := filepath.Rel(realHome, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("file is outside your home folder")
	}
	return p, nil
}

// UpdateRuleSet: no rule set runs from a private copy here.
func (f *filtered) UpdateRuleSet(context.Context, string, string, int64, io.Reader) error {
	return core.ErrRuleSetUpdateUnsupported
}

func removeLeftInputs(string) error { return nil }

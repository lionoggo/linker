//go:build (!linux && !darwin && !windows) || android || ios

package neighbor

import "errors"

func Read() ([]Entry, error) { return nil, errors.New("neighbor cache unavailable on this platform") }

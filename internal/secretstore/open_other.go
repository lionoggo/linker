//go:build !darwin && !windows

package secretstore

import "path/filepath"

func open(home string) Store { return NewFileStore(filepath.Join(home, "secrets")) }

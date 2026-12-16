//go:build !windows

package daemon

import "os"

// replaceFile renames from over to: atomic, even while the file is open.
func replaceFile(from, to string) error { return os.Rename(from, to) }

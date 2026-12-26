package update

import (
	"os"
	"path/filepath"
)

// UpdateExePattern is the file name pattern of Windows release
// executables downloaded into the updates folder, e.g.
// Linker_v0.3.28_windows_amd64.exe.
const UpdateExePattern = "Linker_v*.exe"

// PruneUpdates removes downloaded Windows update executables matching
// UpdateExePattern from dir (#294), keeping keep (a file name; empty
// keeps none) and anything that cannot be removed right now (a file
// still running or locked). It returns the names it removed. A missing
// folder is not an error.
func PruneUpdates(dir, keep string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if ok, _ := filepath.Match(UpdateExePattern, name); !ok {
			continue
		}
		if keep != "" && name == keep {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err == nil {
			removed = append(removed, name)
		}
	}
	return removed
}

//go:build darwin || linux

package daemon

import "golang.org/x/sys/unix"

// diskFree is the room left for this user in dir's file system.
func diskFree(dir string) (uint64, bool) {
	var st unix.Statfs_t
	if unix.Statfs(dir, &st) != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}

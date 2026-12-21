//go:build (!darwin && !linux && !windows) || ios

package procstat

// osMemory: this OS is not asked (the Go runtime's figure stands in).
func osMemory() uint64 { return 0 }

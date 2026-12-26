//go:build (!darwin && !windows && !linux) || ios || android

package power

func AcquireIdle() (Lease, error) { return nil, ErrUnsupported }

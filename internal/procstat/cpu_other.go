//go:build !unix && !windows

package procstat

import "time"

func cpuTime() time.Duration { return 0 }

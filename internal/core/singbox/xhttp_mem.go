//go:build with_xhttp && !with_low_memory

package singbox

// Desktop and Android: Xray's own buffer sizes.
const (
	xhttpLowMemory       = false
	xhttpLowMemoryPost   = 0
	xhttpLowMemoryBuffer = 0
)

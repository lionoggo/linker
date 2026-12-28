//go:build with_xhttp && with_low_memory

package singbox

import "github.com/xtls/xray-core/transport/internet/splithttp"

// The iOS Packet Tunnel (with_low_memory, ~50 MiB): XHTTP's buffers are
// capped. Xray's packet-up mode otherwise sends (and holds) uploads of up
// to 1 MB per connection, and its pipes buffer up to 512 KiB each way.
const (
	xhttpLowMemory = true
	// xhttpLowMemoryPost is the largest upload a packet-up post carries
	// (scMaxEachPostBytes, unless the line sets it).
	xhttpLowMemoryPost = 128 << 10
	// xhttpLowMemoryBuffer is each connection's pipe buffer in Xray.
	xhttpLowMemoryBuffer = 64 << 10
	// xhttpLowMemoryH2Stream and xhttpLowMemoryH2Conn bound what the HTTP/2
	// client buffers per download and per HTTP/2 connection.
	xhttpLowMemoryH2Stream = 256 << 10
	xhttpLowMemoryH2Conn   = 1 << 20
)

func init() {
	// Xray's HTTP/2 client otherwise lets each download buffer 4 MiB, and
	// each HTTP/2 connection 1 GiB (third_party/xray-core-patches).
	splithttp.H2MaxReceiveBufferPerStream = xhttpLowMemoryH2Stream
	splithttp.H2MaxReceiveBufferPerConnection = xhttpLowMemoryH2Conn
}

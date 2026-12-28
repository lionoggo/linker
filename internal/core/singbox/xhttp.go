package singbox

import (
	"github.com/sagernet/sing-box/option"
)

// xhttpOptions configure a linker-xhttp outbound (core.TypeXHTTP): a VLESS
// line over Xray's XHTTP transport, which sing-box lacks. In builds with
// the with_xhttp tag it runs through an Xray instance in this process
// (xhttp_xray.go); the line stays an ordinary outbound to sing-box, so
// rules, groups, delay tests and traffic stats treat it like any other.
// The connection to the server goes out through sing-box's own dialer
// (detour, interface binding, domain resolver), never Xray's.
type xhttpOptions struct {
	option.DialerOptions
	option.ServerOptions
	UUID      string                     `json:"uuid"`
	TLS       *option.OutboundTLSOptions `json:"tls,omitempty"`
	Transport xhttpTransportOptions      `json:"transport"`
}

// xhttpTransportOptions are the XHTTP settings: host, path and mode, and
// the rest with Xray's own names (Extra).
type xhttpTransportOptions struct {
	Type    string            `json:"type"`
	Host    string            `json:"host,omitempty"`
	Path    string            `json:"path,omitempty"`
	Mode    string            `json:"mode,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Extra   map[string]any    `json:"extra,omitempty"`
}

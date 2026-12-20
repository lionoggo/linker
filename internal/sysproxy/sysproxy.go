// Package sysproxy points the operating system's HTTP/HTTPS/SOCKS proxy
// settings at Linker's local proxy and restores them.
package sysproxy

import "errors"

// ErrUnsupported is returned on platforms without an implementation.
var ErrUnsupported = errors.New("system proxy is not supported on this platform")

// Bypass lists hosts that never go through the system proxy.
var Bypass = []string{"localhost", "127.0.0.1", "::1", "*.local", "10.*", "172.16.*", "192.168.*", "<local>"}

// Status is the current OS proxy setting.
type Status struct {
	Enabled bool   `json:"enabled"`
	Server  string `json:"server,omitempty"` // host:port
	// Services lists the network services changed (macOS).
	Services []string `json:"services,omitempty"`
	// Owned: Linker set the OS proxy and turns it off again (the daemon
	// fills it in; another app's proxy reads as enabled but not owned).
	Owned bool `json:"owned,omitempty"`
}

// Enable sets the OS proxy to host:port for HTTP, HTTPS and SOCKS.
func Enable(host string, port int) error { return enable(host, port) }

// Disable turns the OS proxy off.
func Disable() error { return disable() }

// Get reads the OS proxy setting.
func Get() (Status, error) { return get() }

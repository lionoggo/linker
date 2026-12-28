//go:build !windows || !(amd64 || arm64)

package appblock

import "io"

// Supported reports whether this system can block apps.
func Supported() bool { return false }

// System is the firewall of this system: none here.
func System(Flavor) Firewall { return unsupported{} }

type unsupported struct{}

func (unsupported) Apply([]string) ([]string, error) { return nil, ErrUnsupported }
func (unsupported) Applied() ([]string, error)       { return nil, nil }
func (unsupported) Clear() error                     { return nil }
func (unsupported) PermitTUN([]string, string) (io.Closer, error) {
	return nil, ErrUnsupported
}

package appblock

import (
	"errors"
	"io"
)

// ErrUnsupported: this system cannot block apps yet (only Windows can).
var ErrUnsupported = errors.New("blocking apps when Linker is off is not available on this system yet")

// ErrAccess: changing (or reading) the filters needs administrator rights.
var ErrAccess = errors.New("needs administrator rights")

// Firewall is the operating system's side of the block.
type Firewall interface {
	// Apply makes the persistent block cover exactly these executables,
	// replacing what was there, in one transaction. Executables that do
	// not exist are left out and returned.
	Apply(exes []string) (missing []string, err error)
	// Applied lists the executables the persistent block covers now.
	Applied() ([]string, error)
	// Clear removes every filter and Linker's WFP objects.
	Clear() error
	// PermitTUN lets the executables through the named interface (the
	// TUN) until the returned Closer is closed or this process ends.
	PermitTUN(exes []string, iface string) (io.Closer, error)
}

// Flavor names whose objects a Firewall manages: the official app, the
// preview build and tests each have their own, so none touches another's.
type Flavor int

const (
	FlavorOfficial Flavor = iota
	FlavorPreview
	FlavorTest
)

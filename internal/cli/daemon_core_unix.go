//go:build !windows

package cli

import (
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/helper"
)

// platformRemote is the Linker Helper's core over its Unix socket, where a
// helper is supported; otherwise enhanced mode is unavailable.
func platformRemote(_ core.Core, label string) dual.Remote {
	if sock := helper.PathsFor(label).Socket; sock != "" {
		return remote.Dial(sock)
	}
	return nil
}

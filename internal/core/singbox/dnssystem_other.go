//go:build !darwin

package singbox

import "context"

// loadScopedResolvers is nil where Linker does not read the system's
// per-domain resolvers (Windows' NRPT and systemd-resolved's per-link
// domains are not read yet): only the hosts file applies there.
var loadScopedResolvers func(context.Context) ([]scopedResolver, error)

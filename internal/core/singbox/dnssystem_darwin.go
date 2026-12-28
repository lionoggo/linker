package singbox

import (
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/chenhg5/linker/internal/netaudit"
)

// loadScopedResolvers reads the per-domain resolvers macOS has: those a
// VPN client adds for its internal domains, and /etc/resolver files.
// Resolvers scoped to one interface (the second half of `scutil --dns`)
// repeat the default ones and are left out.
func loadScopedResolvers(ctx context.Context) ([]scopedResolver, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--dns").Output()
	if err != nil {
		return nil, errors.New("scutil --dns failed")
	}
	return scopedFrom(netaudit.ParseResolvers(string(b))), nil
}

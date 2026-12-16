package cli

import (
	"context"
	"errors"

	"github.com/chenhg5/linker/internal/api"
)

// ifExistsCommands take --if-exists: removing what is not there is then
// not an error, so a script or an agent can run them again safely.
var ifExistsCommands = []string{"rule remove", "group remove", "node remove", "sub remove", "module remove", "rulelist remove"}

// addIfExists gives those commands --if-exists. With it, a not_found
// answer becomes a Change that changed nothing (exit 0).
func addIfExists() {
	for _, c := range commands {
		for _, name := range ifExistsCommands {
			if c.name() != name {
				continue
			}
			c.Flags = append(c.Flags, FlagSpec{Name: "if-exists", Kind: KindBool, Usage: "nothing to remove is not an error: exit 0 with changed false"})
			run := c.Run
			c.Run = func(ctx context.Context, e *Env) (any, error) {
				out, err := run(ctx, e)
				var ae *api.Error
				if err != nil && e.Bool("if-exists") && errors.As(err, &ae) && ae.Code == api.CodeNotFound {
					return api.Change{DryRun: dry(e), Summary: "nothing to remove: " + ae.Message}, nil
				}
				return out, err
			}
		}
	}
}

package cli

import (
	"context"
	"fmt"
	"log"
	"net"
	"os"
	"os/user"
	"strconv"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/helper"
)

// runManagedHelper is `linker helper run --managed`: the Helper launchd
// starts from the app bundle (macOS, SMAppService). Its plist is the same
// for every user, so it works out its owner, replaces a Helper installed
// the old way (keeping its folder and recovery records), and logs to its
// folder.
func runManagedHelper(ctx context.Context, label string) error {
	if os.Geteuid() != 0 {
		return &api.Error{Code: api.CodeUnavailable, Message: "the managed Linker Helper runs as root, started by launchd"}
	}
	paths := helper.PathsFor(label)
	if paths.Socket == "" {
		return &api.Error{Code: api.CodeUnsupported, Message: "the Linker Helper runs on macOS and Linux"}
	}
	return helper.WithManagedDiagnostics(paths.Dir, func() error {
		// As the old install's plist set it: caches go to the Helper's folder.
		_ = os.Setenv("HOME", paths.Dir)
		// The owner first: an old install's plist names it, and is removed next.
		uid, err := helper.ManagedOwner(ctx, label)
		if err != nil {
			log.Printf("linker helper: no owner: %v", err)
			return err
		}
		if err := helper.MigrateLegacy(label); err != nil {
			log.Printf("linker helper: %v", err)
			return err
		}
		u, err := user.LookupId(strconv.Itoa(uid))
		if err != nil {
			return fmt.Errorf("owner uid %d: %w", uid, err)
		}
		return helper.Serve(ctx, helper.Options{Socket: paths.Socket, Dir: paths.Dir, OwnerUID: uid, OwnerHome: u.HomeDir, Core: NewCore(), Resolver: net.DefaultResolver, Managed: true})
	})
}

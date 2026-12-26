package helper

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// ManagedOwner is the owner of the managed Helper with label: from the
// Helper installed before, the owner file, or the user at the screen,
// waiting (until ctx ends) for someone to log in.
func ManagedOwner(ctx context.Context, label string) (int, error) {
	s := ownerSources{dir: PathsFor(label).Dir, legacyPlist: PathsFor(label).Plist, console: consoleUID, logf: log.Printf}
	for {
		uid, err := resolveOwner(s)
		if err != errNoConsoleUser {
			return uid, err
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// MigrateLegacy stops and removes a Helper with label installed the old
// way; its folder (and recovery records) stays for the managed Helper.
func MigrateLegacy(label string) error {
	p := PathsFor(label)
	return migrateLegacy(legacyInstall{
		label: label, plist: p.Plist, binary: p.Binary, loaded: loaded, logf: log.Printf,
		bootout: func(target string) error {
			if out, err := exec.Command("launchctl", "bootout", target).CombinedOutput(); err != nil {
				return fmt.Errorf("launchctl bootout: %v: %s", err, out)
			}
			return nil
		},
	})
}

// SetOwner makes uid the managed Helper's owner and restarts it (root).
func SetOwner(label string, uid int) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("changing the Linker Helper's owner needs administrator rights")
	}
	if err := writeOwnerFile(PathsFor(label).Dir, uid); err != nil {
		return err
	}
	log.Printf("linker helper: owner uid %d set by an administrator", uid)
	target := "system/" + DaemonLabel(label)
	if loaded(target) {
		if out, err := exec.Command("launchctl", "kickstart", "-k", target).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl kickstart: %v: %s", err, out)
		}
	}
	return nil
}

// consoleUID is the user logged in at the screen: the owner of
// /dev/console (root at the login window).
func consoleUID() (int, error) {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return -1, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return -1, fmt.Errorf("/dev/console: no owner")
	}
	return int(st.Uid), nil
}

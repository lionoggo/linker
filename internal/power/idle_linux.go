//go:build linux && !android

package power

import (
	"context"
	"fmt"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
	"os"
	"time"
)

func AcquireIdle() (Lease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("%w: logind system bus unavailable: %v", ErrUnsupported, err)
	}
	defer c.Close()
	var fd dbus.UnixFD
	err = c.Object("org.freedesktop.login1", "/org/freedesktop/login1").CallWithContext(ctx, "org.freedesktop.login1.Manager.Inhibit", 0, "idle:sleep", "Linker", "Serving LAN gateway devices", "block").Store(&fd)
	if err != nil {
		if e, ok := err.(dbus.Error); ok && (e.Name == "org.freedesktop.DBus.Error.ServiceUnknown" || e.Name == "org.freedesktop.DBus.Error.NameHasNoOwner") {
			return nil, fmt.Errorf("%w: logind is not installed", ErrUnsupported)
		}
		return nil, fmt.Errorf("logind sleep inhibitor unavailable (logind is required): %w", err)
	}
	unix.CloseOnExec(int(fd))
	f := os.NewFile(uintptr(fd), "linker-logind-inhibitor")
	return &lease{done: make(chan struct{}), release: f.Close}, nil
}

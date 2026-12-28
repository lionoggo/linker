package appshell

import (
	"errors"
	"fmt"
	"testing"
)

func TestBusyPort(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{fmt.Errorf("daemon: %w", errors.New("listen tcp 127.0.0.1:9097: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.")), 9097},
		{errors.New("daemon: listen tcp 127.0.0.1:9098: bind: address already in use"), 9098},
		{errors.New("daemon: listen tcp [::1]:9097: bind: address already in use"), 9097},
		{errors.New("daemon: open profile: permission denied"), 0},
		{nil, 0},
	} {
		if got := BusyPort(c.err); got != c.want {
			t.Errorf("%v: %d, want %d", c.err, got, c.want)
		}
	}
}

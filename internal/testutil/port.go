// Package testutil holds helpers shared by tests. It is imported only from
// _test.go files.
package testutil

import (
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"testing"
)

// Ports below every system's dynamic (ephemeral) range: Linux starts it at
// 32768, Windows and macOS at 49152.
const (
	stableLow  = 15000
	stableHigh = 32000
)

var (
	givenMu sync.Mutex
	given   = map[int]bool{}
)

// FreePort returns a port on 127.0.0.1 that is free for both TCP and UDP
// (Shadowsocks and mixed inbounds listen on both).
//
// The port is outside the system's dynamic range. A daemon under test
// rebinds its ports on every reload, and between closing the old listener
// and opening the new one the port is free: a dynamic-range port can then
// be handed to an outgoing connection of any process (on Windows that
// blocks the bind: "Only one usage of each socket address"). Ports below
// the range are never handed out that way. Windows also reserves ranges
// of ports (Hyper-V, WSL), so each port must take both TCP and UDP. If no
// such port is found, it falls back to ports the system gives.
//
// A port is not given twice in one test process.
func FreePort(t testing.TB) int {
	t.Helper()
	var last error
	for i := 0; i < 400; i++ {
		var port int
		switch {
		case i < 300:
			port = stableLow + rand.IntN(stableHigh-stableLow)
		case i%2 == 0:
			u, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port = u.LocalAddr().(*net.UDPAddr).Port
			u.Close()
		default:
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			port = l.Addr().(*net.TCPAddr).Port
			l.Close()
		}
		if !take(port) {
			continue
		}
		if last = bothFree(port); last == nil {
			return port
		}
	}
	t.Fatalf("no port free for both TCP and UDP: %v", last)
	return 0
}

// take marks port as given; false if it already was.
func take(port int) bool {
	givenMu.Lock()
	defer givenMu.Unlock()
	if given[port] {
		return false
	}
	given[port] = true
	return true
}

// bothFree reports whether port can be listened on over TCP and UDP.
func bothFree(port int) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	defer l.Close()
	u, err := net.ListenPacket("udp", addr)
	if err != nil {
		return err
	}
	return u.Close()
}

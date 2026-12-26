package daemon

import (
	"net"
	"strings"
	"testing"
)

// The default API address taken by another program: the daemon moves to a
// free port of the same host; an address someone chose fails clearly.
func TestListenAPIFallsBackWhenTheAddressIsTaken(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	addr := held.Addr().String()

	ln, err := listenAPI(addr, true)
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	defer ln.Close()
	got := ln.Addr().(*net.TCPAddr)
	if got.String() == addr || !got.IP.IsLoopback() {
		t.Fatalf("fallback listens on %s, want another loopback port than %s", got, addr)
	}

	if ln, err := listenAPI(addr, false); err == nil {
		ln.Close()
		t.Fatal("without fallback a taken address was accepted")
	} else if !strings.Contains(err.Error(), "listen "+addr) {
		t.Fatalf("error does not name the address: %v", err)
	}

	// A free address is used as is.
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	want := free.Addr().String()
	free.Close()
	ln2, err := listenAPI(want, true)
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	if ln2.Addr().String() != want {
		t.Fatalf("free address %s: listens on %s", want, ln2.Addr())
	}
}

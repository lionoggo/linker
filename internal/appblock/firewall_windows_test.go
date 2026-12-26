//go:build windows && (amd64 || arm64)

package appblock

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The test binary doubles as the program being blocked: with
// APPBLOCK_TEST_DIAL set it dials that address and prints what happened.
func TestMain(m *testing.M) {
	if addr := os.Getenv("APPBLOCK_TEST_DIAL"); addr != "" {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		switch {
		case err == nil:
			c.Close()
			fmt.Print("open")
		case errors.Is(err, syscall.Errno(10013)): // WSAEACCES: a WFP block
			fmt.Print("blocked")
		default:
			fmt.Print("open") // refused, unreachable or timed out: not blocked
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLayouts(t *testing.T) {
	for name, got := range map[string]uintptr{
		"FWPM_FILTER0":           unsafe.Sizeof(filter{}),
		"FWPM_FILTER_CONDITION0": unsafe.Sizeof(condition{}),
		"FWPM_SESSION0":          unsafe.Sizeof(session{}),
		"FWPM_PROVIDER0":         unsafe.Sizeof(provider{}),
		"FWPM_SUBLAYER0":         unsafe.Sizeof(subLayer{}),
		"FWP_V6_ADDR_AND_MASK":   unsafe.Sizeof(v6AddrMask{}),
	} {
		want := map[string]uintptr{"FWPM_FILTER0": 200, "FWPM_FILTER_CONDITION0": 40, "FWPM_SESSION0": 72,
			"FWPM_PROVIDER0": 64, "FWPM_SUBLAYER0": 72, "FWP_V6_ADDR_AND_MASK": 17}[name]
		if got != want {
			t.Errorf("%s: %d bytes, C has %d", name, got, want)
		}
	}
	if off := unsafe.Offsetof(filter{}.providerContextKey); off != 152 {
		t.Errorf("FWPM_FILTER0.providerContextKey at %d, C has 152", off)
	}
	if off := unsafe.Offsetof(filter{}.filterID); off != 176 {
		t.Errorf("FWPM_FILTER0.filterId at %d, C has 176", off)
	}
}

// TestWFP adds real filters (the test flavor's own objects) and checks
// what copies of this program can reach. It changes the machine's
// firewall, so it runs only when asked (LINKER_WFP_TEST=1, CI's Windows
// job) and as administrator, and it removes everything it added.
func TestWFP(t *testing.T) {
	if os.Getenv("LINKER_WFP_TEST") != "1" {
		t.Skip("set LINKER_WFP_TEST=1 (as administrator) to add real WFP filters")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("LINKER_WFP_TEST needs an elevated test process")
	}
	fw := System(FlavorTest)
	t.Cleanup(func() {
		if err := fw.Clear(); err != nil {
			t.Errorf("clear: %v", err)
		}
	})
	if err := fw.Clear(); err != nil {
		t.Fatalf("clear leftovers: %v", err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir() // on the runner an 8.3 short path: appID must make it long
	marked := filepath.Join(dir, "App", "app-1.0.9", "marked.exe")
	other := filepath.Join(dir, "Other", "other.exe")
	for _, p := range []string{marked, other} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, src, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	loopback := ln.Addr().String()
	const outside = "192.0.2.1:9" // TEST-NET-1: neither loopback nor LAN; nothing answers
	const lan = "10.255.255.1:9"

	dial := func(exe, addr string) string {
		t.Helper()
		cmd := exec.Command(exe, "-test.run=^$")
		cmd.Env = append(os.Environ(), "APPBLOCK_TEST_DIAL="+addr)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %s: %v", exe, addr, err)
		}
		return strings.TrimSpace(string(out))
	}
	expect := func(step string, want map[[2]string]string) {
		t.Helper()
		for k, w := range want {
			if got := dial(k[0], k[1]); got != w {
				t.Errorf("%s: %s -> %s: %s, want %s", step, filepath.Base(k[0]), k[1], got, w)
			}
		}
	}

	expect("before", map[[2]string]string{{marked, outside}: "open", {marked, loopback}: "open"})

	missing, err := fw.Apply([]string{marked, filepath.Join(dir, "App", "gone.exe")})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(missing) != 1 || !strings.HasSuffix(missing[0], "gone.exe") {
		t.Errorf("missing = %q", missing)
	}
	expect("blocked", map[[2]string]string{
		{marked, outside}:  "blocked",
		{marked, loopback}: "open",
		{marked, lan}:      "open",
		{other, outside}:   "open",
	})
	got, err := fw.Applied()
	if err != nil || len(got) != 1 || got[0] != marked {
		t.Errorf("applied = %q, %v", got, err)
	}

	// Applying again replaces, without a gap or duplicates.
	if _, err := fw.Apply([]string{marked}); err != nil {
		t.Fatalf("apply again: %v", err)
	}
	expect("applied again", map[[2]string]string{{marked, outside}: "blocked"})

	// The TUN permit, here on the interface that reaches TEST-NET-1.
	iface := outgoingInterface(t, outside)
	permit, err := fw.PermitTUN([]string{marked}, iface)
	if err != nil {
		t.Fatalf("permit through %s: %v", iface, err)
	}
	expect("permitted", map[[2]string]string{{marked, outside}: "open"})
	permit.Close()
	expect("permit closed", map[[2]string]string{{marked, outside}: "blocked"})

	if err := fw.Clear(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	expect("cleared", map[[2]string]string{{marked, outside}: "open"})
	if got, err := fw.Applied(); err != nil || len(got) != 0 {
		t.Errorf("applied after clear = %q, %v", got, err)
	}
}

// outgoingInterface names the interface the system would use for addr.
func outgoingInterface(t *testing.T, addr string) string {
	t.Helper()
	c, err := net.Dial("udp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	local := c.LocalAddr().(*net.UDPAddr).IP
	c.Close()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, ifi := range ifs {
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(local) {
				return ifi.Name
			}
		}
	}
	t.Fatalf("no interface has %s", local)
	return ""
}

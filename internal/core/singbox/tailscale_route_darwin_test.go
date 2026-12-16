package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestTailscaleNativeRouteLookup(t *testing.T) {
	loopback, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"127.0.0.1", "::1", "::ffff:127.0.0.1"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		iface, err := tailscaleRouteInterface(ctx, netip.MustParseAddr(address))
		cancel()
		if err != nil || iface.Index != loopback.Index || iface.Name != loopback.Name {
			t.Fatalf("loopback route returned %v, %v", iface, err)
		}
	}
}

func TestTailscaleNativeRouteCancellationAndInvalidAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := tailscaleRouteInterface(ctx, netip.MustParseAddr("127.0.0.1")); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled route query returned %v", err)
	}
	if _, err := tailscaleRouteInterface(context.Background(), netip.Addr{}); err == nil {
		t.Fatal("invalid route target accepted")
	}
}

func TestTailscaleNativeConcurrentRoutes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	start := tailscaleRouteSequence.Load()
	for range 16 {
		workers.Go(func() {
			iface, err := tailscaleRouteInterface(ctx, netip.MustParseAddr("127.0.0.1"))
			if err != nil || iface.Name != "lo0" {
				t.Errorf("parallel route query: %v, %v", iface, err)
			}
		})
	}
	workers.Wait()
	if tailscaleRouteSequence.Load()-start != 16 {
		t.Fatal("parallel routing socket queries did not receive distinct sequence numbers")
	}
}

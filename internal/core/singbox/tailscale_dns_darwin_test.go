package singbox

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/netaudit"
	"golang.org/x/sys/unix"
)

func TestTailscaleDNSNativeSocketBinding(t *testing.T) {
	iface, err := net.InterfaceByName("lo0")
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	conn, err := dialTailscaleDNSWith(context.Background(), "udp", pc.LocalAddr().String(),
		func(context.Context) (*net.Interface, error) { return iface, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var index int
	var socketErr error
	err = raw.Control(func(fd uintptr) {
		index, socketErr = unix.GetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF)
	})
	if err != nil || socketErr != nil || index != iface.Index {
		t.Fatalf("socket interface = %d, want %d; %v, %v", index, iface.Index, err, socketErr)
	}
}

func TestScopedResolverCacheSharesObservationsAndDiscardsOldInterfaces(t *testing.T) {
	var cache scopedResolverCache
	var observed atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	read := func(ctx context.Context) ([]netaudit.Resolver, error) {
		if observed.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return []netaudit.Resolver{{Interface: "utun7"}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var workers sync.WaitGroup
	for range 12 {
		workers.Go(func() {
			r, err := cache.get(ctx, "utun7", read)
			if err != nil || len(r) != 1 {
				t.Errorf("shared result: %v, %v", r, err)
			}
		})
	}
	<-entered
	close(release)
	workers.Wait()
	if got := observed.Load(); got != 1 {
		t.Fatalf("scoped DNS reads = %d, want 1", got)
	}
	if _, err := cache.get(ctx, "utun8", read); err != nil || observed.Load() != 2 {
		t.Fatalf("changed interface reused the old observation: %v", err)
	}
	cache.invalidate()
	want := errors.New("resolver observation failed")
	if _, err := cache.get(ctx, "utun8", func(context.Context) ([]netaudit.Resolver, error) { return nil, want }); !errors.Is(err, want) {
		t.Fatalf("failure used a stale cache: %v", err)
	}
	if _, err := cache.get(ctx, "utun8", read); err != nil || observed.Load() != 3 {
		t.Fatalf("failure was cached: %v", err)
	}
}

func TestTailscaleDNSNativeDiscoveryFailure(t *testing.T) {
	want := errors.New("route is a physical interface")
	conn, err := dialTailscaleDNSWith(context.Background(), "udp", "127.0.0.1:53",
		func(context.Context) (*net.Interface, error) { return nil, want })
	if conn != nil || !errors.Is(err, want) {
		t.Fatalf("discovery rejection did not prevent a usable socket: %v, %v", conn, err)
	}
}

func TestScopedResolverCacheExpiryAndInFlightInvalidation(t *testing.T) {
	var cache scopedResolverCache
	var calls atomic.Int32
	read := func(context.Context) ([]netaudit.Resolver, error) {
		calls.Add(1)
		return []netaudit.Resolver{{Interface: "utun7"}}, nil
	}
	if _, err := cache.get(context.Background(), "utun7", read); err != nil {
		t.Fatal(err)
	}
	cache.mu.Lock()
	cache.until = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	if _, err := cache.get(context.Background(), "utun7", read); err != nil || calls.Load() != 2 {
		t.Fatalf("expired resolver observation was reused: calls=%d, %v", calls.Load(), err)
	}
	cache.invalidate()
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := cache.get(context.Background(), "utun7", func(ctx context.Context) ([]netaudit.Resolver, error) {
			close(entered)
			select {
			case <-release:
				return []netaudit.Resolver{{Interface: "utun7"}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		result <- err
	}()
	<-entered
	cache.invalidate()
	close(release)
	if err := <-result; err == nil {
		t.Fatal("an in-flight stale observation survived invalidation")
	}
	if _, err := cache.get(context.Background(), "utun8", read); err != nil || calls.Load() != 3 {
		t.Fatalf("stale observation poisoned the next lookup: %v", err)
	}
}

func TestScopedResolverCacheCallerCancellation(t *testing.T) {
	var cache scopedResolverCache
	ctx, cancel := context.WithCancel(context.Background())
	entered, release := make(chan struct{}), make(chan struct{})
	first := make(chan error, 1)
	read := func(probe context.Context) ([]netaudit.Resolver, error) {
		close(entered)
		select {
		case <-release:
			return []netaudit.Resolver{{Interface: "utun7"}}, nil
		case <-probe.Done():
			return nil, probe.Err()
		}
	}
	go func() {
		_, err := cache.get(ctx, "utun7", read)
		first <- err
	}()
	<-entered
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller did not return: %v", err)
	}
	close(release)
	second, secondCancel := context.WithTimeout(context.Background(), time.Second)
	defer secondCancel()
	resolvers, err := cache.get(second, "utun7", read)
	if err != nil || len(resolvers) != 1 {
		t.Fatalf("cancelled caller cancelled the shared observation: %v", err)
	}
}

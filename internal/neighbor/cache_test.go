package neighbor

import (
	"errors"
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestCacheCoalescesReadsAndSkipsOwnTUNAddress(t *testing.T) {
	now := time.Unix(100, 0)
	reads, localReads := 0, 0
	ip, own := netip.MustParseAddr("192.0.2.20"), netip.MustParseAddr("172.19.0.1")
	c := cache{now: func() time.Time { return now }, read: func() ([]Entry, error) { reads++; return []Entry{{IP: ip, MAC: "02:00:00:00:00:01"}}, nil }, local: func() (map[netip.Addr]bool, error) { localReads++; return map[netip.Addr]bool{own: true}, nil }}
	for range 100 {
		if _, ok := c.lookup(own); ok {
			t.Fatal("local TUN address identified as a client")
		}
	}
	if reads != 0 || localReads != 1 {
		t.Fatal(reads, localReads)
	}
	var wg sync.WaitGroup
	for range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if _, ok := c.lookup(ip); !ok {
					t.Error("missing cached identity")
				}
			}
		}()
	}
	wg.Wait()
	if reads != 1 || localReads != 1 {
		t.Fatal("not a single coalesced read", reads, localReads)
	}
	now = now.Add(cacheTTL)
	c.lookup(ip)
	if reads != 2 || localReads != 2 {
		t.Fatal("TTL did not refresh", reads, localReads)
	}
}

func TestCacheFailureDoesNotRetainSuccessfulIdentity(t *testing.T) {
	now := time.Unix(100, 0)
	reads := 0
	fail := false
	ip := netip.MustParseAddr("192.0.2.20")
	c := cache{now: func() time.Time { return now }, local: func() (map[netip.Addr]bool, error) { return nil, nil }, read: func() ([]Entry, error) {
		reads++
		if fail {
			return nil, errors.New("OS read failed")
		}
		return []Entry{{IP: ip, MAC: "02:00:00:00:00:01"}}, nil
	}}
	if _, ok := c.lookup(ip); !ok {
		t.Fatal("warmup")
	}
	now = now.Add(cacheTTL)
	fail = true
	if rows, err := c.snapshot(false); err == nil || len(rows) != 0 {
		t.Fatal("error reused previous success")
	}
	for range 100 {
		if _, ok := c.lookup(ip); ok {
			t.Fatal("failed lookup returned stale MAC")
		}
	}
	if reads != 2 {
		t.Fatal("error flooded OS reads", reads)
	}
	fail = false
	now = now.Add(cacheTTL)
	if _, ok := c.lookup(ip); !ok || reads != 3 {
		t.Fatal("did not recover", reads)
	}
}

func BenchmarkCachedLookup(b *testing.B) {
	ip := netip.MustParseAddr("192.0.2.20")
	reads := 0
	c := cache{now: func() time.Time { return time.Unix(100, 0) }, local: func() (map[netip.Addr]bool, error) { return nil, nil }, read: func() ([]Entry, error) { reads++; return []Entry{{IP: ip, MAC: "02:00:00:00:00:01"}}, nil }}
	c.lookup(ip)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		c.lookup(ip)
	}
	b.StopTimer()
	if reads != 1 {
		b.Fatal("cached lookup performed extra OS reads", reads)
	}
}

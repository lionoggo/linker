package appshell

import (
	"testing"
	"time"
)

func TestCachedStatusAsksOncePerTTL(t *testing.T) {
	reads, answer := 0, HelperRequiresApproval
	c := NewCachedStatus(func() string { reads++; return answer }, 15*time.Second)
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }

	for i := 0; i < 15; i++ { // a status read every second
		if got := c.Status(); got != HelperRequiresApproval {
			t.Fatalf("read %d: %q", i, got)
		}
		now = now.Add(time.Second)
	}
	if reads != 1 {
		t.Fatalf("asked macOS %d times in 15 s, want 1", reads)
	}

	answer = HelperEnabled // approved in System Settings
	if got := c.Status(); got != HelperEnabled || reads != 2 {
		t.Fatalf("after the TTL: %q, %d reads; want enabled, 2", got, reads)
	}

	answer = HelperNotRegistered
	c.Forget()
	if got := c.Status(); got != HelperNotRegistered || reads != 3 {
		t.Fatalf("after Forget: %q, %d reads; want not_registered, 3", got, reads)
	}

	now = now.Add(-time.Hour) // the clock went back: ask again
	c.Status()
	if reads != 4 {
		t.Fatalf("after the clock went back: %d reads, want 4", reads)
	}
}

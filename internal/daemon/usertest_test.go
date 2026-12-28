package daemon

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// userCore records, for each speed test, whether it was the user's.
type userCore struct {
	speedCore
	user *[]bool
}

func (c userCore) Test(ctx context.Context, names []string, url string, timeout time.Duration) ([]core.Delay, error) {
	*c.user = append(*c.user, core.IsUserTest(ctx))
	return c.speedCore.Test(ctx, names, url, timeout)
}

// A speed test from a page, the phone apps or `linker test` (POST
// /v1/test) is the user's: the automatic groups then move to its fastest
// line. The latency round of speed picking, which Linker runs by itself,
// is not.
func TestOnlyTheUsersSpeedTestIsMarked(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte(`mode: rule
listen: 127.0.0.1:27996
proxies:
  - {name: a, type: socks, server: 10.0.0.1, port: 1080}
  - {name: b, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [Auto, a, b]}
  - {name: Auto, type: smart, proxies: [a, b]}
  - {name: Fastest, type: select, pick: speed, proxies: [a, b]}
rules:
  - MATCH,Proxy
`), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	var user []bool
	c := userCore{speedCore: speedCore{fakeCore: fakeCore{on: &on}, ms: map[string]int{"a": 90, "b": 40}, bps: map[string]int64{"a": 1 << 20, "b": 1 << 20}, selected: map[string]string{}}, user: &user}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(context.Background(), api.TestRequest{Group: "Proxy"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PickBySpeed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(user) != 2 || !user[0] || user[1] {
		t.Fatalf("user tests %v, want [true false]: the user's test, then speed picking's", user)
	}
}

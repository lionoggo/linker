package remote

import (
	"context"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// testCore says whether each speed test it got was the user's.
type testCore struct {
	core.Core
	user *[]bool
}

func (c testCore) Test(ctx context.Context, names []string, _ string, _ time.Duration) ([]core.Delay, error) {
	*c.user = append(*c.user, core.IsUserTest(ctx))
	return []core.Delay{{Name: names[0], MS: 1}}, nil
}

// A speed test the user asked for stays theirs through the helper, so the
// helper's automatic groups move to its fastest line; Linker's own stays
// Linker's.
func TestSpeedTestKeepsWhoAskedThroughTheHelper(t *testing.T) {
	var user []bool
	c := serve(t, Handler(testCore{user: &user}))
	for _, ctx := range []context.Context{core.UserTest(context.Background()), context.Background()} {
		if _, err := c.Test(ctx, []string{"A"}, "http://127.0.0.1/", time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if len(user) != 2 || !user[0] || user[1] {
		t.Fatalf("the helper's core saw user tests %v, want [true false]", user)
	}
}

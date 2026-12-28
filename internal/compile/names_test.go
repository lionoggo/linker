package compile

import (
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// TestSharedNames: the names the Helper and the embedded core read
// (internal/core) are the ones the compiler and the profile write.
func TestSharedNames(t *testing.T) {
	for _, c := range [][2]string{
		{StrategyRoundRobin, core.StrategyRoundRobin},
		{StrategyConsistentHashing, core.StrategyConsistentHashing},
		{profile.StrategyRoundRobin, core.StrategyRoundRobin},
		{profile.StrategyConsistentHashing, core.StrategyConsistentHashing},
		{profile.PolicyDirect, core.PolicyDirect},
		{profile.ListenerTagPrefix, core.ListenerTagPrefix},
	} {
		if c[0] != c[1] {
			t.Errorf("%q != %q", c[0], c[1])
		}
	}
}

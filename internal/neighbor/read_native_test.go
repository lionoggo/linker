//go:build (darwin && !ios) || (linux && !android) || windows

package neighbor

import "testing"

// This exercises the native, read-only OS API, without resolving any address.
func TestReadPassiveNative(t *testing.T) {
	rows, err := Read()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("passive neighbor rows=%d usable_addresses=%d", len(rows), len(Index(rows)))
}

package dual

import (
	"context"
	"testing"
)

type compatibleRemote struct {
	fake
	name, version string
}

func (r *compatibleRemote) CompatibleContext(_ context.Context, name, version string) (bool, error) {
	r.name, r.version = name, version
	return true, nil
}

func TestHelperCompatibilityUsesLocalEngineAndDoesNotRestart(t *testing.T) {
	local, remote := &fake{}, &compatibleRemote{fake: fake{running: true}}
	d := New(local, remote)
	ok, err := d.HelperCompatible(t.Context())
	if err != nil || !ok || remote.name != local.Name() || remote.version != local.Version() {
		t.Fatalf("probe=%t %v engine=%s version=%s", ok, err, remote.name, remote.version)
	}
	if local.starts != 0 || remote.starts != 0 || !remote.running {
		t.Fatal("probe changed the core lifecycle")
	}
}

func TestInProcessHelperAdapterKeepsCompatibility(t *testing.T) {
	remote := &fake{running: true}
	ok, err := New(&fake{}, remote).HelperCompatible(t.Context())
	if err != nil || !ok || !remote.running || remote.starts != 0 {
		t.Fatalf("compatible=%t error=%v", ok, err)
	}
}

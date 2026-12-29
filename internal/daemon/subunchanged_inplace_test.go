package daemon

import (
	"context"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Contents delivered to the running core need no restart by an unchanged
// subscription; contents it did not take are loaded by one.
func TestUnchangedSubscriptionAfterDeliveries(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	r.mu.Lock()
	r.files["/air.yaml"] = providerYAML("HK-1", "JP-1")
	r.mu.Unlock()
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Update = "Air", "https://lists.example/air.yaml", true
	if _, err := r.AddSubscription(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	sub := func(what string, want int) {
		t.Helper()
		before := r.loads
		res, err := r.UpdateSubscriptions(t.Context(), nil)
		if err != nil || res[0].Error != "" || r.loads-before != want {
			t.Fatalf("%s: %d starts, want %d; %+v %v", what, r.loads-before, want, res, err)
		}
	}
	sub("same lines", 0)
	r.serve("geoip-cn", "v2")
	r.serve("Ads", "v2.example")
	r.update("delivered", false, 0, "geoip-cn binary", "set-Ads binary")
	sub("after a delivery", 0)
	for i, code := range []string{"refused", core.RuleSetUnconfirmed} {
		r.h.update = func(context.Context, string, string) error { return &core.RuleSetError{Code: code} }
		r.serve("geoip-cn", []string{"v3", "v4"}[i])
		r.update(code, false, 0, "geoip-cn binary")
		r.h.update = nil
		sub(code, 1)
		sub(code+", loaded", 0)
		r.update(code+", loaded", true, 0)
	}
}

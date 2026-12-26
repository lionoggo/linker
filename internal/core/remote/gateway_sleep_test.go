package remote

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/power"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
)

type gatewaySleepInfoCore struct{ core.Core }

func (gatewaySleepInfoCore) Name() string    { return "fixture" }
func (gatewaySleepInfoCore) Version() string { return "fixture" }
func (gatewaySleepInfoCore) Running() bool   { return true }
func (gatewaySleepInfoCore) GatewaySleepState() power.LidState {
	return power.LidState{Reason: "restore_failed", Detail: "fixture sleep failure"}
}

func TestHelperInfoPreservesFeaturesAndGatewaySleep(t *testing.T) {
	c := serve(t, Handler(gatewaySleepInfoCore{}))
	var got infoResp
	if err := c.call(context.Background(), "/info", nil, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.Features, core.FeatureLimits) {
		t.Fatalf("listener speed-cap capability missing: %v", got.Features)
	}
	if !got.Running || got.Boot == "" || got.Sleep.Reason != "restore_failed" {
		t.Fatalf("gateway sleep identity/report missing: %+v", got)
	}
}

func TestGatewaySleepOldHelper(t *testing.T) {
	c := serve(t, http.NewServeMux())
	if _, err := c.KeepGatewayLid(context.Background()); !errors.Is(err, core.ErrHelperTooOld) {
		t.Fatalf("old Helper: %v", err)
	}
}

func TestGatewaySleepReportIsCachedAndHealthIsBounded(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("POST /info", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(infoResp{Running: true, Linker: "fixture", Revision: "revision", Boot: "boot", Sleep: power.LidState{Held: true, Reason: "restore_failed", Detail: "fixture sleep failure"}})
	})
	c := serve(t, mux)
	h, err := c.GatewayPowerHealth(context.Background())
	if err != nil || !h.Running || h.Identity != "fixture/revision/boot" {
		t.Fatalf("health: %+v %v", h, err)
	}
	for i := 0; i < 10; i++ {
		if st := c.GatewaySleepState(); st.Reason != "restore_failed" || !st.Held {
			t.Fatalf("report: %+v", st)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("cached report performed Helper I/O")
	}
}

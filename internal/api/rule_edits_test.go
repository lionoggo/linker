package api

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestRuleAddOmittedPositionAppendsAndExplicitZeroStays(t *testing.T) {
	for _, tc := range []struct {
		body     string
		position int
	}{{`{"rule":"DOMAIN,example.test,DIRECT"}`, -1}, {`{"rule":"DOMAIN,example.test,DIRECT","position":0}`, 0}, {`{"rule":"DOMAIN,example.test,DIRECT","position":-1}`, -1}} {
		var req RuleAdd
		if err := json.Unmarshal([]byte(tc.body), &req); err != nil || req.Position != tc.position {
			t.Fatalf("position: %d, error %v", req.Position, err)
		}
	}
	var req RuleAdd
	if err := json.Unmarshal([]byte(`{"rule":"DOMAIN,example.test,DIRECT","unknown":true,"for":"1h","ttl":3}`), &req); err != nil {
		t.Fatalf("unknown field rejected: %v", err)
	}
	if req.Rule != "DOMAIN,example.test,DIRECT" || req.For != "1h" || req.Position != -1 || !slices.Equal(req.Ignored, []string{"ttl", "unknown"}) {
		t.Fatalf("decoded %+v", req)
	}
}

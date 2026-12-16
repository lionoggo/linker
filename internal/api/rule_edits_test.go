package api

import (
	"encoding/json"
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
	if err := json.Unmarshal([]byte(`{"rule":"DOMAIN,example.test,DIRECT","unknown":true}`), &req); err == nil {
		t.Fatal("unknown field accepted")
	}
}

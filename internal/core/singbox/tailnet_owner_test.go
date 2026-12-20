package singbox

import (
	"testing"

	"github.com/sagernet/sing-box/adapter"
)

func TestTailnetSelfOwnerMatchesItsUserID(t *testing.T) {
	st := &adapter.TailscaleEndpointStatus{
		Self: &adapter.TailscalePeer{StableID: "self", UserID: 2},
		UserGroups: []*adapter.TailscaleUserGroup{
			{UserID: 1, LoginName: "other@example.test"},
			{UserID: 2, LoginName: "owner@example.test"},
		},
	}
	if got := convertTailnetStatus("TAILNET", st).Self.Owner; got != "owner@example.test" {
		t.Fatalf("self owner: %q", got)
	}
	for _, id := range []int64{0, 3} {
		st.Self.UserID = id
		if got := convertTailnetStatus("TAILNET", st).Self.Owner; got != "" {
			t.Fatalf("unknown user %d borrowed another account: %q", id, got)
		}
	}
}

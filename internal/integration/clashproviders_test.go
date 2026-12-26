package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// A Clash config's proxy-providers become subscriptions: the groups that
// use them keep using them, and their lines follow the provider.
func TestImportClashProviders(t *testing.T) {
	h := newHarness(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("proxies:\n" +
			"  - {name: HK 01, type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: x}\n" +
			"  - {name: JP 01, type: ss, server: jp.example.com, port: 8388, cipher: aes-128-gcm, password: x}\n" +
			"  - {name: Expires 2026-12-31, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: x}\n"))
	}))
	defer provider.Close()
	cfg := `
proxy-providers:
  air:
    type: http
    url: ` + provider.URL + `/sub?token=secret
    interval: 3600
    exclude-filter: "Expires"
    override: {additional-prefix: "Air "}
  local: {type: file, path: ./local.yaml}
proxy-groups:
  - {name: Proxy, type: select, use: [air, local]}
rules:
  - MATCH,Proxy
`
	var ci api.ClashImportResult
	code, out, errs := h.runIn(cfg, "profile", "import-clash", "--file", "-")
	if code != 0 || json.Unmarshal([]byte(out), &ci) != nil {
		t.Fatalf("import-clash: %d %s %s", code, out, errs)
	}
	if !slices.Equal(ci.SubscriptionsAdded, []string{"air"}) {
		t.Fatalf("added: %+v", ci)
	}
	var dropped []string
	for _, w := range ci.Dropped {
		dropped = append(dropped, w.Item+": "+w.Reason)
	}
	if !slices.ContainsFunc(dropped, func(s string) bool { return strings.HasPrefix(s, "proxy-provider local:") }) ||
		!slices.ContainsFunc(dropped, func(s string) bool { return strings.Contains(s, `proxy-provider "local" dropped`) }) {
		t.Fatalf("dropped: %v", dropped)
	}
	var subs []api.SubscriptionInfo
	h.ok(&subs, "sub", "list")
	if len(subs) != 1 || subs[0].Name != "air" || subs[0].Interval != "1h" || subs[0].Exclude != "Expires" {
		t.Fatalf("subs: %+v", subs)
	}
	var res []api.SubscriptionUpdateResult
	h.ok(&res, "sub", "update")
	if len(res) != 1 || res[0].Nodes != 3 {
		t.Fatalf("update: %+v", res)
	}
	var groups []struct{ Members []string }
	h.ok(&groups, "group", "list")
	if len(groups) != 1 || !slices.Equal(groups[0].Members, []string{"Air HK 01", "Air JP 01"}) {
		t.Fatalf("groups: %+v", groups)
	}

	// Imported again: the provider's URL is a subscription already, so
	// that one is used, not a second copy.
	code, out, errs = h.runIn(cfg, "profile", "import-clash", "--file", "-")
	var again api.ClashImportResult
	if code != 0 || json.Unmarshal([]byte(out), &again) != nil || len(again.SubscriptionsAdded) != 0 {
		t.Fatalf("import again: %d %s %s", code, out, errs)
	}
	h.ok(&subs, "sub", "list")
	h.ok(&groups, "group", "list")
	if len(subs) != 1 || len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("again: subs %+v groups %+v", subs, groups)
	}
}

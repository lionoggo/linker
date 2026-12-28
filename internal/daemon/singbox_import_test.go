package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
)

// A provider's sing-box subscription (made up): two lines and the
// outbounds that are not lines.
const singBoxSub = `{
  "outbounds": [
    {"type": "selector", "tag": "Proxy", "outbounds": ["SB Tokyo", "SB LA"]},
    {"type": "trojan", "tag": "SB Tokyo", "server": "127.0.0.1", "server_port": 20443, "password": "sb-secret", "tls": {"enabled": true, "server_name": "jp.example.com"}},
    {"type": "shadowsocks", "tag": "SB LA", "server": "127.0.0.1", "server_port": 20388, "method": "aes-128-gcm", "password": "sb-secret"},
    {"type": "direct", "tag": "direct"}
  ]
}`

// sing-box JSON works as a subscription and pasted into the Add box,
// which share the same reader.
func TestSingBoxSubscriptionAndPaste(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(singBoxSub))
	}))
	t.Cleanup(srv.Close)
	s, _ := newHistService(t)
	if _, err := s.AddSubscription(context.Background(), subReq("sb", srv.URL+"/sub", true)); err != nil {
		t.Fatal(err)
	}
	list, err := s.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	var fromSub []string
	for _, n := range list.Nodes {
		if n.Source == "subscription:sb" {
			fromSub = append(fromSub, n.Name)
		}
	}
	if !slices.Equal(fromSub, []string{"SB Tokyo", "SB LA"}) {
		t.Fatalf("subscription lines %v", fromSub)
	}

	res, err := s.ImportNodes(api.ImportRequest{Text: `[{"type":"vless","tag":"Pasted","server":"127.0.0.1","server_port":21443,"uuid":"b831381d-6324-4d53-ad4f-8cda48b30811"},{"type":"tor","tag":"T"}]`})
	if err != nil {
		t.Fatal(err)
	}
	if res.Format != node.FormatSingBox || !slices.Equal(res.Imported, []string{"Pasted"}) || len(res.Skipped) != 1 || res.Skipped[0].Item != "tor T" {
		t.Fatalf("paste: %+v", res)
	}
}

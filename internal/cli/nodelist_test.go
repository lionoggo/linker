package cli

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
)

func TestNodeSource(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "all": "", "manual": "profile", "profile": "profile",
		"airport": "subscription:airport", "subscription:x": "subscription:x",
	} {
		if got := nodeSource(in); got != want {
			t.Errorf("nodeSource(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHumanNodesSaysWhatTheLimitLeftOut(t *testing.T) {
	var b strings.Builder
	humanNodes(&b, api.NodeList{Nodes: []api.NodeInfo{{Node: node.Node{Name: "JP 01", Type: "shadowsocks"}, Source: "profile"}}, Total: 3, Truncated: true})
	if !strings.Contains(b.String(), "… 2 more (3 match") {
		t.Fatal(b.String())
	}
	b.Reset()
	humanNodes(&b, api.NodeList{Nodes: []api.NodeInfo{{Node: node.Node{Name: "JP 01"}}}, Total: 1})
	if strings.Contains(b.String(), "more") {
		t.Fatal(b.String())
	}
}

package daemon

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// TestRemoveLines: deleting lines added by hand saves a recovery point,
// and takes them out of the groups and rules that name them.
func TestRemoveLines(t *testing.T) {
	s, _, _ := newTempService(t)
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "x.example", Via: "node:us"}); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.RemoveNodes(api.NamesRequest{Names: []string{"us"}, DryRun: true}); err != nil || ch.Applied || ch.BackupID != "" {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	ch, err := s.RemoveNodes(api.NamesRequest{Names: []string{"us"}})
	if err != nil || !ch.Applied || ch.BackupID == "" {
		t.Fatalf("remove: %+v %v", ch, err)
	}
	list, err := s.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range list.Nodes {
		if n.Name == "us" {
			t.Fatal("the line is still there")
		}
	}
	for _, g := range s.prof.Groups {
		if slices.Contains(g.Proxies, "us") {
			t.Errorf("group %s still names it", g.Name)
		}
	}
	for _, r := range s.prof.Rules {
		if strings.HasSuffix(r, ",us") {
			t.Errorf("rule %q still names it", r)
		}
	}
}

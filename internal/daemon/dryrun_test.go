package daemon

import (
	"context"
	"os"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Dry runs of select, close, start, stop and the speed pick check what
// they can and change nothing.
func TestDryRunsChangeNothing(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27995\nproxies:\n  - {name: tw, type: socks, server: 10.0.0.1, port: 1080}\n  - {name: la, type: socks, server: 10.0.0.2, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [tw, la]}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	var closed []string
	c := connCore{fakeCore: fakeCore{on: &on}, closed: &closed, conns: []core.Connection{{ID: "a", Chain: []string{"Proxy", "tw"}}}}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	before := s.st.Selected["Proxy"]
	ch, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "la", DryRun: true})
	if err != nil || !ch.DryRun || ch.Applied || s.st.Selected["Proxy"] != before {
		t.Fatalf("select dry run: %+v %v, selected %q", ch, err, s.st.Selected["Proxy"])
	}
	if !ch.Changed {
		t.Fatal("select dry run of another member says nothing would change")
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "tw"}); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "tw", DryRun: true}); err != nil || ch.Changed {
		t.Fatalf("select dry run of the current member: %+v %v", ch, err)
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "nope", DryRun: true}); err == nil {
		t.Fatal("select dry run took an unknown member")
	}

	if ch, err := s.CloseConnections(api.CloseRequest{ID: "a", DryRun: true}); err != nil || !ch.DryRun || len(closed) != 0 {
		t.Fatalf("close dry run: %+v %v, closed %v", ch, err, closed)
	}
	if _, err := s.CloseConnections(api.CloseRequest{ID: "gone", DryRun: true}); err == nil {
		t.Fatal("close dry run took an unknown id")
	}
	if ch, err := s.CloseConnections(api.CloseRequest{All: true, DryRun: true}); err != nil || !ch.DryRun || len(closed) != 0 {
		t.Fatalf("close all dry run: %+v %v", ch, err)
	}

	ch = s.StopPreview()
	if !ch.DryRun || ch.SummaryCode != api.SumCoreStopped || !c.Running() {
		t.Fatalf("stop dry run: %+v running %v", ch, c.Running())
	}
	on = false
	ch, err = s.Start(api.StartRequest{DryRun: true})
	if err != nil || !ch.DryRun || ch.SummaryCode != api.SumCoreStarted || c.Running() || s.st.Running {
		t.Fatalf("start dry run: %+v %v running %v", ch, err, c.Running())
	}
}

func TestSpeedDryRunMovesNoGroup(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte(`mode: rule
listen: 127.0.0.1:27994
proxies:
  - {name: slow, type: socks, server: 10.0.0.1, port: 1080}
  - {name: fast, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [slow, fast]}
  - {name: Auto, type: select, pick: speed, proxies: [slow, fast]}
rules:
  - MATCH,Proxy
`), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	c := speedCore{fakeCore: fakeCore{on: &on}, ms: map[string]int{"slow": 50, "fast": 90}, bps: map[string]int64{"slow": 100 << 10, "fast": 4 << 20}, selected: map[string]string{}}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.PreviewSpeedPicks(context.Background())
	if err != nil || !res.DryRun || res.Groups["Auto"] != "fast" {
		t.Fatalf("preview: %+v %v", res, err)
	}
	if c.selected["Auto"] != "" || len(s.Speeds().Groups) != 0 {
		t.Fatalf("dry run moved Auto to %q (last picks %v)", c.selected["Auto"], s.Speeds().Groups)
	}
}

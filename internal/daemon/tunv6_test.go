package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// v6RefusingCore fails a start whose TUN has an IPv6 address the way the
// core does on a Windows computer with IPv6 switched off (#372).
type v6RefusingCore struct {
	fakeCore
	starts *[][]string // the TUN addresses of each start
}

// It is the Linker Helper's core, as enhanced mode needs.
func (v6RefusingCore) UseRemote(bool) error             { return nil }
func (v6RefusingCore) Remoted() bool                    { return true }
func (v6RefusingCore) HelperReady(context.Context) bool { return true }

func (c v6RefusingCore) Start(cfg []byte) error {
	var conf struct {
		Inbounds []struct {
			Type    string   `json:"type"`
			Address []string `json:"address"`
		} `json:"inbounds"`
	}
	if err := json.Unmarshal(cfg, &conf); err != nil {
		return err
	}
	for _, in := range conf.Inbounds {
		if in.Type != "tun" {
			continue
		}
		*c.starts = append(*c.starts, in.Address)
		for _, a := range in.Address {
			if strings.Contains(a, ":") {
				return errors.New("sing-box start: start inbound: start inbound/tun[tun-in]: configure tun interface: set ipv6 address: Element not found.")
			}
		}
	}
	return c.fakeCore.Start(cfg)
}

// Enhanced mode starts on a computer that will not give its interface an
// IPv6 address: once without it, and later builds leave it out at once.
func TestEnhancedModeStartsWhenIPv6IsRefused(t *testing.T) {
	had := systemHasIPv6
	systemHasIPv6 = func() bool { return true } // as on Windows (#372)
	t.Cleanup(func() { systemHasIPv6 = had })
	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:17999\ntun: true\ngroups:\n  - {name: Proxy, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,Proxy\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var starts [][]string
	s, err := New(Config{Home: home, Core: v6RefusingCore{fakeCore: fakeCore{on: &on}, starts: &starts}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !on || len(starts) != 2 || len(starts[0]) != 2 || len(starts[1]) != 1 || strings.Contains(starts[1][0], ":") {
		t.Fatalf("running %v, TUN addresses per start %v: want an IPv6 address refused, then IPv4 only", on, starts)
	}
	found := false
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, "would not give the enhanced-mode interface an IPv6 address (set ipv6 address: Element not found.); enhanced mode runs with IPv4 only") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no event: %+v", s.Events(0).Events)
	}
	// The next start builds IPv4 only from the start: no failed try.
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if len(starts) != 3 || len(starts[2]) != 1 {
		t.Fatalf("restart: TUN addresses per start %v", starts)
	}
}

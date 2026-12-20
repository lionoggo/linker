package daemon

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

const externalTailnetProfile = "mode: rule\ntun_preserve_tailscale: true\nrules: [\"MATCH,DIRECT\"]\n"

func TestTailnetModeSwitchIsOneProfileTransaction(t *testing.T) {
	s, _ := tailnetService(t, externalTailnetProfile)
	path := filepath.Join(s.home, "profile.yaml")
	before, _ := os.ReadFile(path)
	revision := s.rev
	preserve := false
	req := api.TailscaleSet{Config: &profile.Tailscale{Hostname: "linker-test"}, PreserveExternal: &preserve, ProfileRevision: revision, DryRun: true}
	if _, err := s.SetTailscale(req); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) || s.prof.Tailscale != nil || !s.prof.TUNPreserveTailscale || s.rev != revision {
		t.Fatal("dry run changed the profile or mode")
	}
	req.DryRun = false
	if _, err := s.SetTailscale(req); err != nil {
		t.Fatal(err)
	}
	if s.prof.Tailscale == nil || s.prof.Tailscale.Hostname != "linker-test" || s.prof.TUNPreserveTailscale {
		t.Fatal("mode and built-in configuration were not saved together")
	}
	preserve = true
	if _, err := s.SetTailscale(api.TailscaleSet{Off: true, PreserveExternal: &preserve, ProfileRevision: s.rev}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Tailscale != nil || !s.prof.TUNPreserveTailscale {
		t.Fatal("external mode retained the built-in configuration")
	}
}

func TestTailnetModeFailureKeepsBothSettings(t *testing.T) {
	for _, name := range []string{"conflict", "invalid", "mutually exclusive", "connected external client"} {
		t.Run(name, func(t *testing.T) {
			yaml := externalTailnetProfile
			if name == "connected external client" {
				yaml = "tun: true\n" + yaml
			}
			s, _ := tailnetService(t, yaml)
			path := filepath.Join(s.home, "profile.yaml")
			before, _ := os.ReadFile(path)
			preserve := false
			req := api.TailscaleSet{Config: &profile.Tailscale{}, PreserveExternal: &preserve, ProfileRevision: s.rev}
			switch name {
			case "conflict":
				req.ProfileRevision = "stale"
			case "invalid":
				req.Config.AllowLocalPorts = []int{0}
			case "mutually exclusive":
				preserve = true
			case "connected external client":
				externalTailnet = func() string { return "utun-test" }
			}
			if _, err := s.SetTailscale(req); err == nil {
				t.Fatal("invalid mode switch succeeded")
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) || s.prof.Tailscale != nil || !s.prof.TUNPreserveTailscale {
				t.Fatal("failed switch changed part of the profile")
			}
		})
	}
}

func TestTailnetExternalModeWithoutBuiltinKeepsLegacyOffBehaviour(t *testing.T) {
	s, _ := tailnetService(t, "rules: [\"MATCH,DIRECT\"]\n")
	if _, err := s.SetTailscale(api.TailscaleSet{Off: true}); err == nil {
		t.Fatal("legacy off no longer rejects an absent tailnet")
	}
	preserve := true
	if _, err := s.SetTailscale(api.TailscaleSet{Off: true, PreserveExternal: &preserve, ProfileRevision: s.rev}); err != nil {
		t.Fatal(err)
	}
	if !s.prof.TUNPreserveTailscale || s.prof.Tailscale != nil {
		t.Fatal("external-only mode was not saved")
	}
}

package integration

import (
	"encoding/json"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

func TestTailnetModeFlagThroughCLI(t *testing.T) {
	h := newHarness(t)
	var ch api.Change
	h.ok(&ch, "tailscale", "set", "--off", "--preserve-external=on")
	var settings api.Settings
	h.ok(&settings, "settings", "show")
	if settings.TUNPreserveTailscale == nil || !*settings.TUNPreserveTailscale {
		t.Fatal("external mode was not enabled")
	}
	code, stdout, stderr := h.run("tailscale", "set", "--preserve-external=off", "--hostname", "cli-test", "--dry-run")
	if code != cli.ExitDryRun || json.Unmarshal([]byte(stdout), &ch) != nil {
		t.Fatalf("dry run: %d %s", code, stderr)
	}
	var tailnet api.TailscaleStatus
	h.ok(&tailnet, "tailscale", "status")
	h.ok(&settings, "settings", "show")
	if tailnet.Configured || settings.TUNPreserveTailscale == nil || !*settings.TUNPreserveTailscale {
		t.Fatal("dry run changed either mode setting")
	}
	h.ok(&ch, "tailscale", "set", "--preserve-external=off", "--hostname", "cli-test")
	h.ok(&tailnet, "tailscale", "status")
	h.ok(&settings, "settings", "show")
	if !tailnet.Configured || tailnet.Config.Hostname != "cli-test" || settings.TUNPreserveTailscale == nil || *settings.TUNPreserveTailscale {
		t.Fatal("CLI did not switch both settings together")
	}
}

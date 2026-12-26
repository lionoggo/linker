package cli

import (
	stdbytes "bytes"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

func TestUpdateCheckHumanErrorKinds(t *testing.T) {
	for _, c := range commands {
		if c.Noun != "update" || c.Verb != "check" {
			continue
		}
		for kind, want := range map[string]string{"rate_limited": "GitHub rate limit; try later", "unreachable": "Can't reach GitHub", "failed": "Update check failed", "": "Update check failed"} {
			var out stdbytes.Buffer
			c.Human(&out, api.UpdateInfo{Error: "fixture detail", ErrorKind: kind})
			if got := out.String(); !strings.Contains(got, want) || !strings.Contains(got, "fixture detail") {
				t.Fatalf("%q: %s", kind, got)
			}
		}
		return
	}
	t.Fatal("update check command missing")
}

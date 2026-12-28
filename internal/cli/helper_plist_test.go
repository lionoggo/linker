package cli

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/helper"
)

// The launchd plist the app bundles (make app fills it in) runs a command
// this CLI has, with the flags it has, under the Helper's daemon label.
func TestHelperDaemonPlist(t *testing.T) {
	b, err := os.ReadFile("../../cmd/linker-app/build/helper-daemon.plist")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ label, id string }{{helper.Label, "dev.linker.app"}, {helper.PreviewLabel, "dev.linker.app.preview"}} {
		s := strings.NewReplacer("@DAEMON_LABEL@", helper.DaemonLabel(c.label), "@HELPER_LABEL@", c.label, "@ID@", c.id).Replace(string(b))
		if strings.Contains(s, "@") && regexp.MustCompile(`@[A-Z_]+@`).MatchString(s) {
			t.Fatalf("placeholder left: %s", s)
		}
		value := func(key string) string {
			m := regexp.MustCompile(`<key>` + key + `</key>\s*<string>([^<]*)</string>`).FindStringSubmatch(s)
			if m == nil {
				t.Fatalf("no %s", key)
			}
			return m[1]
		}
		if value("Label") != helper.DaemonLabel(c.label) || value("BundleProgram") != "Contents/Resources/linker" {
			t.Fatalf("Label %q BundleProgram %q", value("Label"), value("BundleProgram"))
		}
		arr := regexp.MustCompile(`(?s)<key>ProgramArguments</key>\s*<array>(.*?)</array>`).FindStringSubmatch(s)
		var args []string
		for _, m := range regexp.MustCompile(`<string>([^<]*)</string>`).FindAllStringSubmatch(arr[1], -1) {
			args = append(args, m[1])
		}
		if strings.Join(args, " ") != "linker helper run --label "+c.label+" --managed" {
			t.Fatalf("args %q", args)
		}
		cmd, rest := find(args[1:])
		if cmd == nil || cmd.name() != "helper run" {
			t.Fatalf("the plist runs a command the CLI does not have: %q", args)
		}
		for _, a := range rest {
			if f, ok := strings.CutPrefix(a, "--"); ok {
				found := false
				for _, fs := range cmd.Flags {
					found = found || fs.Name == f
				}
				if !found {
					t.Fatalf("helper run has no flag --%s", f)
				}
			}
		}
		if !strings.Contains(s, "<string>"+c.id+"</string>") || !strings.Contains(s, "<key>KeepAlive</key>\n\t<true/>") {
			t.Fatalf("bundle id or KeepAlive missing:\n%s", s)
		}
	}
}

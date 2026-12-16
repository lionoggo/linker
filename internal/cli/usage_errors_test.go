package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb strings.Builder
	code := Main(append([]string{"--home", t.TempDir()}, args...), strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestGlobalFlagErrorIsJSON(t *testing.T) {
	var out, errb strings.Builder
	code := Main([]string{"--bogus", "status"}, strings.NewReader(""), &out, &errb)
	var e struct{ Error, Message, Suggestion string }
	if code != ExitUsage || json.Unmarshal([]byte(errb.String()), &e) != nil || e.Error != "bad_request" || !strings.Contains(e.Message, "bogus") || e.Suggestion == "" {
		t.Fatalf("exit %d, stderr %q", code, errb.String())
	}
}

// Values outside a flag's enum are usage errors (exit 2) naming the
// allowed values, refused before the daemon is asked (none runs here).
func TestEnumFlagsAreCheckedBeforeTheDaemon(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"mode", "set", "--mode", "turbo"}, "rule|global|direct"},
		{[]string{"group", "set", "--name", "G", "--type", "fastest"}, "select|url-test|fallback|load-balance|smart"},
		{[]string{"stats", "series", "--range", "1y"}, "today|7d|30d"},
		{[]string{"netpolicy", "set", "--name", "n", "--type", "wifi", "--type", "lte"}, "wifi|ethernet|other"},
		{[]string{"profile", "import-clash", "--file", "x.yaml", "--override", "mode,listen"}, "dns.policy"},
	} {
		code, _, stderr := runCLI(t, tc.args...)
		var e struct{ Error, Message, Suggestion string }
		if code != ExitUsage || json.Unmarshal([]byte(stderr), &e) != nil || e.Error != "bad_request" || !strings.Contains(e.Suggestion, tc.want) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, stderr)
		}
	}
	// An allowed value goes on to the daemon, which is not running here.
	if code, _, stderr := runCLI(t, "mode", "set", "--mode", "global"); code != ExitUnavailable {
		t.Errorf("allowed value: exit %d %s", code, stderr)
	}
}

func TestEnumInHelpAndSchema(t *testing.T) {
	_, out, _ := runCLI(t, "mode", "set", "--help")
	if !strings.Contains(out, "--mode <rule|global|direct> (required)") {
		t.Fatal(out)
	}
	_, out, _ = runCLI(t, "netpolicy", "set", "--help")
	if !strings.Contains(out, "--type <wifi|ethernet|other, repeatable>") {
		t.Fatal(out)
	}
	_, out, _ = runCLI(t, "schema")
	var sc struct {
		Commands []struct {
			Noun, Verb string
			Flags      []struct {
				Name string
				Enum []string
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &sc); err != nil {
		t.Fatal(err)
	}
	for _, c := range sc.Commands {
		if c.Noun == "mode" && c.Verb == "set" {
			if f := c.Flags[0]; f.Name != "mode" || strings.Join(f.Enum, ",") != "rule,global,direct" {
				t.Fatal(f)
			}
			return
		}
	}
	t.Fatal("no mode set in schema")
}

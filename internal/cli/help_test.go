package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

func mainOut(args ...string) (int, string, string) {
	var out, errb strings.Builder
	code := Main(args, strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestVersionFlag(t *testing.T) {
	code, out, _ := mainOut("--version")
	var v struct{ Version string }
	if code != ExitOK || json.Unmarshal([]byte(out), &v) != nil || v.Version == "" {
		t.Fatalf("exit %d %q", code, out)
	}
}

func TestGroupHelp(t *testing.T) {
	for _, args := range [][]string{{"node", "--help"}, {"node", "-h"}, {"help", "node"}} {
		code, out, _ := mainOut(args...)
		if code != ExitOK || !strings.HasPrefix(out, "linker node — ") || !strings.Contains(out, "linker node list ") || !strings.Contains(out, "linker node test ") || strings.Contains(out, "linker rule ") {
			t.Fatalf("%v: exit %d\n%s", args, code, out)
		}
	}
	// An alias's noun works too.
	if code, out, _ := mainOut("subscription", "--help"); code != ExitOK || !strings.Contains(out, "sub use") {
		t.Fatalf("alias: %d %s", code, out)
	}
}

func TestHelpCommand(t *testing.T) {
	if code, out, _ := mainOut("help", "node", "test"); code != ExitOK || !strings.HasPrefix(out, "linker node test — ") || !strings.Contains(out, "--timeout-ms") {
		t.Fatalf("help node test: %d %s", code, out)
	}
	if code, out, _ := mainOut("help", "status"); code != ExitOK || !strings.HasPrefix(out, "linker status — ") {
		t.Fatalf("help status: %d %s", code, out)
	}
	if code, out, _ := mainOut("help"); code != ExitOK || !strings.Contains(out, "linker help <noun> [verb]") {
		t.Fatalf("help: %d %s", code, out)
	}
	if code, _, errs := mainOut("help", "frob"); code != ExitUsage || !strings.Contains(errs, "bad_request") {
		t.Fatalf("help frob: %d %s", code, errs)
	}
}

// A noun without a verb, or with an unknown one, lists the noun's verbs.
func TestNounWithoutVerbListsVerbs(t *testing.T) {
	for _, args := range [][]string{{"node"}, {"node", "frob"}, {"node", "--bogus"}} {
		code, _, errs := mainOut(args...)
		var e struct{ Error, Suggestion string }
		if code != ExitUsage || json.Unmarshal([]byte(errs), &e) != nil || !strings.Contains(e.Suggestion, "verbs: list, share") || !strings.Contains(e.Suggestion, "linker node --help") {
			t.Fatalf("%v: %d %s", args, code, errs)
		}
	}
}

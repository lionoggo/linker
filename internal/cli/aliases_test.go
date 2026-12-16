package cli

import (
	"strings"
	"testing"
)

// An alias runs the same command and shows in the schema; no alias names
// another command.
func TestAliases(t *testing.T) {
	for alias, name := range map[string]string{"profile show": "profile get", "profile backups": "profile list-backups", "subscription use": "sub use"} {
		cmd, rest := find(strings.Fields(alias))
		if cmd == nil || len(rest) != 0 || cmd.name() != name {
			t.Errorf("%s -> %v", alias, cmd)
		}
		if _, out, _ := mainOut(append(strings.Fields(alias), "--help")...); !strings.HasPrefix(out, "linker "+name+" — ") {
			t.Errorf("%s --help: %s", alias, out)
		}
	}
	names := map[string]bool{}
	for _, c := range commands {
		names[c.name()] = true
	}
	for _, c := range commands {
		for _, a := range c.Aliases {
			if names[a] {
				t.Errorf("alias %q of %s is another command", a, c.name())
			}
		}
	}
	_, one, _ := schemaOf(t, "--command", "profile show")
	if len(one.Commands) != 1 || one.Commands[0].Verb != "get" {
		t.Fatalf("schema: %+v", one.Commands)
	}
	if _, out, _ := mainOut("schema", "--command", "profile get"); !strings.Contains(out, `"profile show"`) {
		t.Fatal("aliases not in the schema")
	}
}

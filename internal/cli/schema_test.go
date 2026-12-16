package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

type schemaOut struct {
	SchemaVersion int `json:"schema_version"`
	Commands      []struct {
		Noun, Verb, Summary string
		Flags               []struct {
			Name string
			Enum []string
		}
	}
	ExitCodes map[string]int `json:"exit_codes"`
	RuleTypes []any          `json:"rule_types"`
}

func schemaOf(t *testing.T, args ...string) (int, schemaOut, string) {
	t.Helper()
	code, out, errs := mainOut(append([]string{"schema"}, args...)...)
	var s schemaOut
	if code == ExitOK {
		if err := json.Unmarshal([]byte(out), &s); err != nil {
			t.Fatal(err)
		}
	}
	return code, s, errs
}

func TestSchemaParts(t *testing.T) {
	_, full, _ := schemaOf(t)
	if full.SchemaVersion != SchemaVersion || len(full.Commands) != len(commands) || full.ExitCodes["dry_run_ok"] != ExitDryRun || len(full.RuleTypes) == 0 {
		t.Fatalf("full: version %d, %d commands", full.SchemaVersion, len(full.Commands))
	}
	_, one, _ := schemaOf(t, "--command", "node test")
	if len(one.Commands) != 1 || one.Commands[0].Noun != "node" || one.Commands[0].Verb != "test" || len(one.Commands[0].Flags) == 0 || one.ExitCodes == nil || one.RuleTypes != nil {
		t.Fatalf("one: %+v", one)
	}
	// An alias names the same command.
	if _, alias, _ := schemaOf(t, "--command", "subscription use"); len(alias.Commands) != 1 || alias.Commands[0].Noun != "sub" {
		t.Fatalf("alias: %+v", alias.Commands)
	}
	_, noun, _ := schemaOf(t, "--noun", "rule")
	if len(noun.Commands) < 5 || len(noun.RuleTypes) == 0 {
		t.Fatalf("noun rule: %d commands, %d rule types", len(noun.Commands), len(noun.RuleTypes))
	}
	for _, c := range noun.Commands {
		if c.Noun != "rule" {
			t.Fatalf("noun rule has %s %s", c.Noun, c.Verb)
		}
	}
	_, brief, _ := schemaOf(t, "--brief")
	if len(brief.Commands) != len(commands) || brief.Commands[0].Summary == "" || brief.Commands[0].Flags != nil {
		t.Fatalf("brief: %+v", brief.Commands[0])
	}
	for _, args := range [][]string{{"--command", "node frob"}, {"--command", "node test extra"}, {"--noun", "frob"}} {
		if code, _, errs := schemaOf(t, args...); code != ExitNotFound || !strings.Contains(errs, "schema --brief") {
			t.Errorf("%v: exit %d %s", args, code, errs)
		}
	}
}

func TestSiteCategoryEnumFollowsTheDaemon(t *testing.T) {
	_, one, _ := schemaOf(t, "--command", "site route")
	for _, f := range one.Commands[0].Flags {
		if f.Name == "category" {
			if strings.Join(f.Enum, ",") != strings.Join(siteCategories(), ",") || len(f.Enum) < 5 {
				t.Fatal(f.Enum)
			}
			return
		}
	}
	t.Fatal("no --category")
}

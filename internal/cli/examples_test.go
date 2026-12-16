package cli

import (
	"strings"
	"testing"
)

// words splits an example like a shell would, enough for these: quotes
// group words, and only the part after the last pipe is linker's.
func words(s string) []string {
	if i := strings.LastIndex(s, "| linker "); i >= 0 {
		s = s[i+2:]
	}
	var out []string
	var cur strings.Builder
	quote := rune(0)
	in := false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote, in = r, true
		case quote == 0 && r == ' ':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// Every example names its own command and only flags it has.
func TestExamplesUseRealFlags(t *testing.T) {
	for name := range moreExamples {
		if cmd, rest := find(strings.Fields(name)); cmd == nil || len(rest) > 0 {
			t.Errorf("moreExamples names no command %q", name)
		}
	}
	for _, c := range commands {
		for _, ex := range c.allExamples() {
			for _, part := range strings.Split(ex, "; ") {
				w := words(part)
				if len(w) < 2 || w[0] != "linker" && !(w[0] == "sudo" && len(w) > 2 && w[1] == "linker") {
					t.Errorf("%s: %q does not run linker", c.name(), part)
					continue
				}
				if w[0] == "sudo" {
					w = w[1:]
				}
				cmd, args := find(w[1:])
				if cmd != c {
					t.Errorf("%s: %q runs another command", c.name(), part)
					continue
				}
				for _, a := range args {
					if !strings.HasPrefix(a, "--") {
						continue
					}
					f := strings.SplitN(strings.TrimPrefix(a, "--"), "=", 2)[0]
					ok := f == "dry-run" && c.DryRun
					for _, fs := range c.Flags {
						ok = ok || fs.Name == f || fs.Kind == KindOnOff && "no-"+fs.Name == f
					}
					if !ok {
						t.Errorf("%s: %q has no flag --%s", c.name(), part, f)
					}
				}
			}
		}
	}
}

func TestHelpLeadsWithExamplesAndGroupsCommands(t *testing.T) {
	_, out, _ := mainOut("node", "test", "--help")
	ex, fl := strings.Index(out, "Examples:"), strings.Index(out, "Flags:")
	if ex < 0 || fl < ex || strings.Count(out[ex:fl], "linker node test") < 3 {
		t.Fatal(out)
	}
	_, root, _ := mainOut("--help")
	for _, g := range helpGroups {
		if !strings.Contains(root, "\n"+g.Title+":\n") {
			t.Errorf("root help lacks %q", g.Title)
		}
	}
	if strings.Contains(root, "\nOther:\n") {
		t.Errorf("commands outside every group:\n%s", root[strings.Index(root, "\nOther:"):])
	}
	for _, c := range commands {
		if !strings.Contains(root, "  "+c.name()+" ") {
			t.Errorf("root help lacks %s", c.name())
		}
	}
}

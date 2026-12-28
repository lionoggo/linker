package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/skill"
)

// The skill only names commands and flags that exist.
func TestSkillCommandsExist(t *testing.T) {
	re := regexp.MustCompile("`linker ([a-z-]+)(?: ([a-z-]+))?([^`]*)`")
	flagRe := regexp.MustCompile(`--([a-z][a-z-]*)`)
	for _, m := range re.FindAllStringSubmatch(string(skill.Content), -1) {
		// A command without a verb, then its flags: `linker schema --brief`.
		if strings.HasPrefix(m[2], "-") {
			m[3], m[2] = " "+m[2]+m[3], ""
		}
		var c *Command
		// A verb of two words: `linker device gateway on`.
		for _, cmd := range commands {
			if v, rest, ok := strings.Cut(strings.TrimPrefix(m[3], " "), " "); ok || rest == "" {
				if v != "" && !strings.HasPrefix(v, "-") && cmd.Noun == m[1] && cmd.Verb == m[2]+" "+v {
					c, m[3] = cmd, " "+rest
				}
			}
		}
		for _, cmd := range commands {
			if c != nil {
				break
			}
			if cmd.Noun == m[1] && (cmd.Verb == m[2] || cmd.Verb == "" && m[2] == "") {
				c = cmd
			}
		}
		if c == nil {
			t.Errorf("skill names unknown command %q", strings.TrimSpace(m[0]))
			continue
		}
		for _, f := range flagRe.FindAllStringSubmatch(m[3], -1) {
			if f[1] == "dry-run" && c.DryRun {
				continue
			}
			found := false
			for _, fs := range c.Flags {
				found = found || fs.Name == f[1] || fs.Kind == KindOnOff && "no-"+fs.Name == f[1]
			}
			if !found {
				t.Errorf("%s: no flag --%s", m[0], f[1])
			}
		}
	}
}

// notInSkill are commands an agent never runs itself.
var notInSkill = map[string]string{
	"helper run":       "the Linker Helper service's own entry point, started by launchd or systemd",
	"helper set-owner": "an administrator's command (sudo) for a Mac shared by several users",
}

// The skill names every command, so an agent that reads it knows they
// exist: as `linker noun verb`, as `noun verb` after another one, or in a
// list such as `linker rule add/set/remove`.
func TestSkillNamesEveryCommand(t *testing.T) {
	nouns := map[string]bool{}
	for _, c := range commands {
		nouns[c.Noun] = true
	}
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(string(skill.Content), -1) {
		w := strings.Fields(m[1])
		if len(w) > 0 && w[0] == "linker" {
			w = w[1:]
		}
		if len(w) == 0 || !nouns[w[0]] {
			continue
		}
		if len(w) == 1 || strings.HasPrefix(w[1], "-") {
			named[w[0]] = true
			continue
		}
		if len(w) > 2 && !strings.HasPrefix(w[2], "-") {
			for _, v := range regexp.MustCompile(`[/|\\]+`).Split(w[2], -1) {
				named[w[0]+" "+w[1]+" "+v] = true
			}
		}
		for _, v := range regexp.MustCompile(`[/|\\]+`).Split(w[1], -1) {
			named[w[0]+" "+v] = true
		}
	}
	for _, c := range commands {
		if _, ok := notInSkill[c.name()]; ok || named[c.name()] {
			continue
		}
		t.Errorf("SKILL.md does not name `linker %s`", c.name())
	}
}

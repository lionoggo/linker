package jumplist

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/traymenu"
)

func TestTasks(t *testing.T) {
	for _, c := range []struct {
		lang   i18n.Lang
		titles []string
		desc   string // the first task's tooltip
	}{
		{i18n.En, []string{"Rule Mode", "Global Mode", "Direct Mode", "", "Open Linker", "Quit Linker"}, "Switch Linker to Rule Mode"},
		{i18n.Zh, []string{"规则模式", "全局模式", "直连模式", "", "打开 Linker", "退出 Linker"}, "将 Linker 切换到规则模式"},
		{i18n.ZhTW, []string{"規則模式", "全域模式", "直連模式", "", "開啟 Linker", "結束 Linker"}, "將 Linker 切換到規則模式"},
	} {
		tasks := Tasks(c.lang, "Linker")
		if len(tasks) != len(c.titles) {
			t.Fatalf("%s: %d tasks, want %d", c.lang, len(tasks), len(c.titles))
		}
		for i, task := range tasks {
			if task.Separator != (c.titles[i] == "") {
				t.Errorf("%s: task %d separator = %v", c.lang, i, task.Separator)
			}
			if task.Title != c.titles[i] {
				t.Errorf("%s: task %d title = %q, want %q", c.lang, i, task.Title, c.titles[i])
			}
			if task.Separator {
				continue
			}
			if task.Description == "" {
				t.Errorf("%s: task %q has no description", c.lang, task.Title)
			}
			// Every task's argument parses back, alone.
			if _, ok := Parse([]string{task.Args}); !ok {
				t.Errorf("%s: task %q: args %q do not parse", c.lang, task.Title, task.Args)
			}
		}
		if tasks[0].Description != c.desc {
			t.Errorf("%s: description %q, want %q", c.lang, tasks[0].Description, c.desc)
		}
	}
	// The preview app's own name.
	if got := Tasks(i18n.En, "Linker Preview")[5].Title; got != "Quit Linker Preview" {
		t.Errorf("preview quit title %q", got)
	}
}

func TestTasksArgs(t *testing.T) {
	var args []string
	for _, task := range Tasks(i18n.En, "Linker") {
		if !task.Separator {
			args = append(args, task.Args)
		}
	}
	want := []string{"--jump=mode:rule", "--jump=mode:global", "--jump=mode:direct", "--jump=open", "--jump=quit"}
	if strings.Join(args, " ") != strings.Join(want, " ") {
		t.Errorf("args %q, want %q", args, want)
	}
}

func TestParse(t *testing.T) {
	ok := map[string]Action{
		"--jump=mode:rule":   {Kind: KindMode, Mode: "rule"},
		"--jump=mode:global": {Kind: KindMode, Mode: "global"},
		"--jump=mode:direct": {Kind: KindMode, Mode: "direct"},
		"--jump=open":        {Kind: KindOpen},
		"--jump=quit":        {Kind: KindQuit},
	}
	for arg, want := range ok {
		got, isJump := Parse([]string{arg})
		if !isJump || got != want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", arg, got, isJump, want)
		}
		if got.Arg() != arg {
			t.Errorf("%+v.Arg() = %q, want %q", got, got.Arg(), arg)
		}
	}
	for _, args := range [][]string{
		nil,
		{},
		{""},
		{"--jump"},
		{"--jump="},
		{"--jump=mode"},
		{"--jump=mode:"},
		{"--jump=mode:turbo"},
		{"--jump=mode:Rule"},
		{"--jump=MODE:rule"},
		{"--jump=Quit"},
		{"--jump=quit "},
		{" --jump=quit"},
		{"--jump=quit:now"},
		{"--jump=open:settings"},
		{"--jump=mode:rule:x"},
		{"-jump=quit"},
		{"--jump quit"},
		{"--jump", "quit"},
		{"--jump=quit", "--jump=open"},
		{"--jump=quit", "--hidden"},
		{"--hidden", "--jump=quit"},
		{"linker://mode?m=global"},
		{"linker://x?--jump=quit"},
		{"--hidden"},
	} {
		if a, isJump := Parse(args); isJump {
			t.Errorf("Parse(%q) = %+v; want not a jump action", args, a)
		}
	}
}

func TestTray(t *testing.T) {
	for a, want := range map[Action]traymenu.Action{
		{Kind: KindMode, Mode: "global"}: {Kind: traymenu.ActMode, Mode: "global"},
		{Kind: KindOpen}:                 {Kind: traymenu.ActOpen},
		{Kind: KindQuit}:                 {Kind: traymenu.ActQuit},
		{Kind: "other"}:                  {},
	} {
		if got := a.Tray(); got != want {
			t.Errorf("%+v.Tray() = %+v, want %+v", a, got, want)
		}
	}
}

// testAppID is a list no real app shows.
const testAppID = "dev.linker.test.jumplist"

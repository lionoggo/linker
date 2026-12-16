// Package jumplist is the Windows taskbar jump list of the desktop app: a
// right click on its taskbar icon offers the modes (Rule, Global, Direct),
// opening the window and quitting. Each task starts the app's exe again
// with one argument (--jump=...); the running app receives it as a second
// launch and carries it out.
//
// This file is the part every platform builds and tests: which tasks there
// are, in which words, and parsing the argument back. Set and Clear write
// the list through the shell's COM interfaces on Windows
// (jumplist_windows.go) and do nothing elsewhere (jumplist_other.go).
package jumplist

import (
	"errors"
	"fmt"
	"strings"

	"github.com/chenhg5/linker/internal/i18n"
	"github.com/chenhg5/linker/internal/traymenu"
)

// Task is one entry in the jump list's Tasks section: a shortcut to the
// app's exe with Args. A Separator task is a line between groups of tasks;
// its other fields are not used.
type Task struct {
	Title       string // shown in the list
	Args        string // the command line after the exe (one --jump=... argument)
	Description string // the tooltip
	IconIndex   int    // icon in the exe's resources
	Separator   bool
}

// ErrUnavailable matches (errors.Is) the errors of Set and Clear that mean
// this Windows has no shell jump lists to write (the shell's COM classes
// are not registered, as on Server Core), rather than that writing failed.
var ErrUnavailable = errors.New("jump lists are not available on this system")

// Kinds of jump actions.
const (
	KindMode = "mode" // switch to Mode
	KindOpen = "open" // show the window
	KindQuit = "quit" // quit the app
)

// Action is what a jump list task asks the app to do.
type Action struct {
	Kind string
	Mode string // KindMode: rule, global or direct
}

// argPrefix starts the argument of every task.
const argPrefix = "--jump="

// modes are the modes the list offers, in the tray's order.
var modes = []string{"rule", "global", "direct"}

// Arg is the command-line argument that asks for a.
func (a Action) Arg() string {
	if a.Kind == KindMode {
		return argPrefix + KindMode + ":" + a.Mode
	}
	return argPrefix + a.Kind
}

// Tray is a as the tray menu's action, which the app already knows how to
// run (the same Service calls and the same error dialog).
func (a Action) Tray() traymenu.Action {
	switch a.Kind {
	case KindMode:
		return traymenu.Action{Kind: traymenu.ActMode, Mode: a.Mode}
	case KindOpen:
		return traymenu.Action{Kind: traymenu.ActOpen}
	case KindQuit:
		return traymenu.Action{Kind: traymenu.ActQuit}
	}
	return traymenu.Action{}
}

// Parse reads a jump action from the app's command-line arguments (without
// the program name). It is strict: only a single argument that is exactly
// one of the tasks' arguments counts; anything else (no argument, more
// arguments, another value, other letter case) is not a jump action and
// the caller treats the launch as it otherwise would.
func Parse(args []string) (Action, bool) {
	if len(args) != 1 {
		return Action{}, false
	}
	v, ok := strings.CutPrefix(args[0], argPrefix)
	if !ok {
		return Action{}, false
	}
	switch v {
	case KindOpen:
		return Action{Kind: KindOpen}, true
	case KindQuit:
		return Action{Kind: KindQuit}, true
	}
	if m, ok := strings.CutPrefix(v, KindMode+":"); ok {
		for _, known := range modes {
			if m == known {
				return Action{Kind: KindMode, Mode: m}, true
			}
		}
	}
	return Action{}, false
}

// Tasks is the list for the app called name, in lang: the three modes, a
// separator, then Open and Quit. Titles are the tray menu's words.
func Tasks(lang i18n.Lang, name string) []Task {
	w := traymenu.WordsFor(lang, name)
	modeTitle := i18n.Pick(lang, "%s Mode", "%s模式", "%s模式")
	switchTo := i18n.Pick(lang, "Switch %s to %s", "将 %s 切换到%s", "將 %s 切換到%s")
	var tasks []Task
	for i, label := range []string{w.Rule, w.Global, w.Direct} {
		title := fmt.Sprintf(modeTitle, label)
		tasks = append(tasks, Task{
			Title:       title,
			Args:        Action{Kind: KindMode, Mode: modes[i]}.Arg(),
			Description: fmt.Sprintf(switchTo, name, title),
		})
	}
	tasks = append(tasks,
		Task{Separator: true},
		Task{Title: w.Open, Args: Action{Kind: KindOpen}.Arg(), Description: w.Open},
		Task{Title: w.Quit, Args: Action{Kind: KindQuit}.Arg(), Description: w.Quit},
	)
	return tasks
}

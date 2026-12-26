package main

import (
	"sync"

	"github.com/chenhg5/linker/internal/jumplist"
	"github.com/chenhg5/linker/internal/traymenu"
)

// jumpRunner carries out the tasks of the Windows taskbar jump list
// (internal/jumplist): each starts Linker's exe again with one --jump=...
// argument. In a running app that arrives as a second launch (links.go);
// the first launch handles its own (main.go). Actions run as the tray
// menu's do (tray.run): the same Service calls, and errors in the same
// dialog. Actions that arrive before the daemon and the tray exist wait.
//
// They run without asking: the argument comes only from launching the exe
// itself, on this computer. The linker:// handler Linker registers passes
// a link only as "%1", a single argument that starts with the scheme, so
// a web page cannot put --jump=... on the command line.
type jumpRunner struct {
	mu      sync.Mutex
	run     func(traymenu.Action)
	waiting []jumplist.Action
}

// ready is called once the tray exists, with its run.
func (j *jumpRunner) ready(run func(traymenu.Action)) {
	j.mu.Lock()
	j.run = run
	waiting := j.waiting
	j.waiting = nil
	j.mu.Unlock()
	if len(waiting) > 0 {
		go func() {
			for _, a := range waiting {
				run(a.Tray())
			}
		}()
	}
}

// handle runs a, or keeps it until ready.
func (j *jumpRunner) handle(a jumplist.Action) {
	j.mu.Lock()
	run := j.run
	if run == nil {
		if len(j.waiting) < 4 {
			j.waiting = append(j.waiting, a)
		}
		j.mu.Unlock()
		return
	}
	j.mu.Unlock()
	go run(a.Tray())
}

// secondLaunchJump reads a jump action from a second launch's arguments:
// os.Args of that process (program name first), or the arguments alone as
// POST /v1/app/show passes them (the instance lock forwards os.Args[1:]).
func secondLaunchJump(args []string) (jumplist.Action, bool) {
	if len(args) == 0 {
		return jumplist.Action{}, false
	}
	if a, ok := jumplist.Parse(args[1:]); ok {
		return a, true
	}
	return jumplist.Parse(args)
}

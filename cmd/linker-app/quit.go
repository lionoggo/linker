package main

import "sync"

// quitController defers actual termination until network recovery succeeds.
// It is shared by native Quit/Cmd+Q and programmatic quit requests.
type quitController struct {
	mu            sync.Mutex
	allowed, busy bool
	prepare       func() error
	quit          func()
	fail          func(error)
	// sessionEnding reports a logout, restart or shutdown asking the app
	// to quit. Cancelling that would abort it, so the app quits at once
	// and OnShutdown recovers the network within its time limit.
	sessionEnding func() bool
	// leaving is called when a quit is asked for, and staying when it was
	// given up because recovery failed: the crash guardian must not bring
	// back a Linker that is quitting, nor one ended by force while its quit
	// hangs. leaving runs on the UI thread and must not block. Nil does
	// nothing.
	leaving, staying func()
}

func (q *quitController) configure(prepare func() error, quit func(), fail func(error)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.prepare, q.quit, q.fail = prepare, quit, fail
}

func (q *quitController) allow() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.allowed = true
}

func (q *quitController) shouldQuit() bool {
	if q.leaving != nil {
		q.leaving()
	}
	q.mu.Lock()
	if q.allowed || q.prepare == nil || q.sessionEnding != nil && q.sessionEnding() {
		q.mu.Unlock()
		return true
	}
	if q.busy {
		q.mu.Unlock()
		return false
	}
	q.busy = true
	prepare, quit, fail := q.prepare, q.quit, q.fail
	q.mu.Unlock()
	go func() {
		if err := prepare(); err != nil {
			if q.staying != nil {
				q.staying() // before another quit can begin
			}
			q.mu.Lock()
			q.busy = false
			q.mu.Unlock()
			if fail != nil {
				fail(err)
			}
			return
		}
		q.allow()
		quit()
	}()
	return false
}

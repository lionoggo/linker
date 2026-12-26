package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/instance"
)

// DaemonRunning is what `linker daemon run` answers when a Linker already
// runs for its home: it hands over to that one (exit 0) instead of failing
// on its ports.
type DaemonRunning struct {
	AlreadyRunning bool   `json:"already_running"`
	PID            int    `json:"pid,omitempty"`
	Message        string `json:"message"`
}

// claimDaemon takes home's instance lock for `linker daemon run`. When a
// Linker that answers holds it, it returns a DaemonRunning to print; when
// the holder does not answer, an error that names it (the CLI never ends
// another process).
func claimDaemon(ctx context.Context, home string) (*instance.Lock, *DaemonRunning, error) {
	l, h, err := instance.Acquire(home)
	if err == nil {
		return l, nil, nil
	}
	if !errors.Is(err, instance.ErrHeld) {
		return nil, nil, &api.Error{Code: api.CodeUnavailable, Message: "instance lock: " + err.Error()}
	}
	self, _ := os.Executable()
	v := instance.Decide(h, instance.Probe{
		Answers: func() bool { return answers(ctx, home) },
		Alive:   instance.Alive, Exe: instance.ExeOf, Self: self,
	})
	switch v {
	case instance.Forward:
		return nil, &DaemonRunning{AlreadyRunning: true, PID: h.PID,
			Message: fmt.Sprintf("Linker is already running for %s (process %d); use it (linker status)", home, h.PID)}, nil
	case instance.Gone:
		if l, err := instance.WaitFree(home, 3*time.Second); err == nil {
			return l, nil, nil
		}
	}
	// Quitting, hung, or something else: wait a little, then say who.
	if l, err := instance.WaitFree(home, 5*time.Second); err == nil {
		return l, nil, nil
	}
	return nil, nil, &api.Error{Code: api.CodeUnavailable,
		Message:    fmt.Sprintf("another Linker (process %d) holds %s but does not answer", h.PID, home),
		Suggestion: "quit it (or `kill " + strconv.Itoa(h.PID) + "` if it is stuck), then try again",
		Retryable:  true}
}

func answers(ctx context.Context, home string) bool {
	c, err := client.New(home)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var st map[string]any
	return c.Do(ctx, http.MethodGet, "/v1/status", nil, &st) == nil
}

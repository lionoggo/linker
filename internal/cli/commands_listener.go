package cli

import (
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// listenerLimit reads --limit-down and --limit-up (Mbit/s), at least one
// of them given: the one left out has no cap, and zeros remove the limit
// (an empty limit). With neither this is not called, and the daemon keeps
// the saved limit.
func listenerLimit(e *Env) (*profile.ListenerLimit, error) {
	var lim profile.ListenerLimit
	for _, f := range []struct {
		name string
		v    *float64
	}{{"limit-down", &lim.Down}, {"limit-up", &lim.Up}} {
		if !e.Has(f.name) {
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(e.Str(f.name)), 64)
		if err != nil || n < 0 {
			return nil, &api.Error{Code: api.CodeBadRequest, Message: "--" + f.name + " takes Mbit/s, such as 20 or 0.5 (0 removes the cap)"}
		}
		*f.v = n
	}
	return &lim, nil
}

// limitText is a listener's cap for people: "down 20 / up 5 Mbit/s".
func limitText(l *profile.ListenerLimit) string {
	var parts []string
	if l.Down > 0 {
		parts = append(parts, "down "+strconv.FormatFloat(l.Down, 'f', -1, 64))
	}
	if l.Up > 0 {
		parts = append(parts, "up "+strconv.FormatFloat(l.Up, 'f', -1, 64))
	}
	return strings.Join(parts, " / ") + " Mbit/s"
}

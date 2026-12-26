package daemon

import (
	"errors"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// goneLines maps each line the current profile's rules name that is gone
// now (no subscription has it) to what its traffic uses meanwhile; see
// profile.GoneRef. Callers hold s.mu.
func (s *Service) goneLines() map[string]string {
	r, err := s.resolve(s.prof)
	if err != nil {
		return nil
	}
	var m map[string]string
	for _, g := range r.Gone {
		if g.Using != "" && (g.Where == "rules" || strings.HasPrefix(g.Where, "sub_rules.")) {
			if m == nil {
				m = map[string]string{}
			}
			m[g.Policy] = g.Using
		}
	}
	return m
}

// goneInfo is the api.GoneLine of policy, nil when it is not gone.
func goneInfo(gone map[string]string, policy string) *api.GoneLine {
	if use, ok := gone[policy]; ok {
		return &api.GoneLine{Line: policy, Using: use}
	}
	return nil
}

// withGone extends isNode with the lines that are gone, so a page still
// shows the line the person chose (node:<name>) next to the gone note.
func withGone(isNode func(string) bool, gone map[string]string) func(string) bool {
	return func(n string) bool {
		if _, ok := gone[n]; ok {
			return true
		}
		return isNode(n)
	}
}

// goneWarnings are the texts of gone, for Change and Status warnings.
func goneWarnings(gone []profile.GoneRef) []string {
	var out []string
	for _, g := range gone {
		if t := g.Text(); !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// droppedBy are the warnings of the places that name a line a
// subscription update dropped: in before (the subscription's lines before
// the update) and gone now.
func droppedBy(before []string, gone []profile.GoneRef) []string {
	var hit []profile.GoneRef
	for _, g := range gone {
		if slices.Contains(before, g.Policy) {
			hit = append(hit, g)
		}
	}
	return goneWarnings(hit)
}

// newlyGone refuses a write that brings in a name that does not exist
// (a typo): references r has to missing lines that the saved profile does
// not already have. A reference whose line a subscription dropped stays
// accepted as written (a profile fetched and put back, a rule moved), and
// loading, refreshing and starting never fail on one. Callers hold s.mu.
func (s *Service) newlyGone(r *profile.Resolved) error {
	if len(r.Gone) == 0 {
		return nil
	}
	had := map[string]bool{}
	if cur, err := s.resolve(s.prof); err == nil {
		for _, g := range cur.Gone {
			had[g.GoneKey()] = true
		}
	}
	var errs []error
	for _, g := range r.Gone {
		if !had[g.GoneKey()] {
			errs = append(errs, errors.New(g.Unknown()))
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errorf(api.CodeInvalid, "use DIRECT, REJECT, a group or a node that exists (`linker node list`, `linker group list`); `linker profile check` shows every problem", "%v", errors.Join(errs...))
}

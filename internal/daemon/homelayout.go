package daemon

import (
	"regexp"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
)

// homeCardID is what a home card id may look like: the UI's own names
// (connection, fastest, plan-usage), short and plain.
var homeCardID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// checkHomeLayout refuses a layout the UI could not have written: too
// many cards, odd ids, the same card twice or an unknown size. Ids the
// daemon does not know are fine (the UI owns the cards). Version 0 is
// taken as HomeLayoutVersion.
func checkHomeLayout(l *api.HomeLayout) error {
	if l.Version == 0 {
		l.Version = api.HomeLayoutVersion
	}
	if l.Version < 0 {
		return errorf(api.CodeBadRequest, "", "home_layout version %d", l.Version)
	}
	if len(l.Cards) > api.MaxHomeCards {
		return errorf(api.CodeBadRequest, "", "home_layout has %d cards, at most %d", len(l.Cards), api.MaxHomeCards)
	}
	seen := map[string]bool{}
	for _, c := range l.Cards {
		if !homeCardID.MatchString(c.ID) {
			return errorf(api.CodeBadRequest, "a card id is lower-case letters, digits and dashes", "home card id %q", c.ID)
		}
		if seen[c.ID] {
			return errorf(api.CodeBadRequest, "", "home card %q is in the layout twice", c.ID)
		}
		seen[c.ID] = true
		if c.Size != "" && !slices.Contains(api.HomeCardSizes, c.Size) {
			return errorf(api.CodeBadRequest, "size is one of "+strings.Join(api.HomeCardSizes, ", "), "home card %q: size %q", c.ID, c.Size)
		}
	}
	return nil
}

func cloneHomeLayout(l *api.HomeLayout) *api.HomeLayout {
	if l == nil {
		return nil
	}
	return &api.HomeLayout{Version: l.Version, Cards: append([]api.HomeCard{}, l.Cards...)}
}

func sameHomeLayout(a, b *api.HomeLayout) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Version == b.Version && slices.Equal(a.Cards, b.Cards)
}

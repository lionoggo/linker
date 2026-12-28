package singbox

import (
	"os"
	"slices"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/option"

	"github.com/chenhg5/linker/internal/core"
)

// androidUserRange is how many uids each Android user (the main one, a
// work profile, Private Space) has: an app's uid is user*100000 + app id.
const androidUserRange = 100000

// ownerRules finds the Android rules that check the app of a connection
// on the TUN (compile's androidOwnerRules): the marker rule (user_id
// OwnerOutsideUser) and per-app include's (an AND whose package and
// user matchers are inverted, so it matches every connection whose app is
// not known).
func ownerRules(opts option.Options) (marker, include []int) {
	if opts.Route == nil {
		return nil, nil
	}
	for i, r := range opts.Route.Rules {
		if r.Type == "logical" {
			l := r.LogicalOptions
			pkg, uid := false, false
			for _, s := range l.Rules {
				d := s.DefaultOptions
				pkg = pkg || (len(d.PackageName) > 0 && d.Invert)
				uid = uid || (len(d.UserID) > 0 && d.Invert)
			}
			if l.Action == "reject" && pkg && uid {
				include = append(include, i)
			}
			continue
		}
		d := r.DefaultOptions
		if d.Action == "reject" && len(d.Inbound) > 0 && slices.Equal([]int32(d.UserID), []int32{core.OwnerOutsideUser}) {
			marker = append(marker, i)
		}
	}
	return marker, include
}

// bindOwnerRules gives those rules their meaning. The marker refuses a
// connection whose app is unknown or of another Android user. Without
// owner lookups (Android 9 and older: findsOwners false) no app is ever
// known, so every owner rule is switched off rather than refuse all.
// self is this app's uid. Install before Start; rules is Router.Rules (as
// for recordRefusals).
func bindOwnerRules(rules []adapter.Rule, opts option.Options, findsOwners bool, self int) {
	marker, include := ownerRules(opts)
	for _, i := range marker {
		if i < len(rules) {
			rules[i] = &ownerOutsideRule{Rule: rules[i], inbounds: opts.Route.Rules[i].DefaultOptions.Inbound, on: findsOwners, self: int32(self)}
		}
	}
	if !findsOwners {
		for _, i := range include {
			if i < len(rules) {
				rules[i] = offRule{rules[i]}
			}
		}
	}
}

type ownerOutsideRule struct {
	adapter.Rule
	inbounds []string
	on       bool
	self     int32
}

var _ adapter.Rule = (*ownerOutsideRule)(nil)

func (r *ownerOutsideRule) Match(md *adapter.InboundContext) bool {
	if !r.on || !slices.Contains(r.inbounds, md.Inbound) {
		return false
	}
	p := md.ProcessInfo
	if p == nil || p.UserId < 0 {
		return true // the system could not name the app
	}
	return p.UserId/androidUserRange != r.self/androidUserRange
}

// offRule never matches.
type offRule struct{ adapter.Rule }

func (offRule) Match(*adapter.InboundContext) bool { return false }

// selfUID is this process's uid: on Android, the app's.
func selfUID() int { return os.Getuid() }

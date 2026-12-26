package daemon

import (
	"slices"
	"strconv"

	"github.com/chenhg5/linker/internal/profile"
)

// mergeImportedSubs sets p's subscriptions to kept (the person's) and the
// imported ones (a Clash config's proxy-providers). An imported one whose
// URL a kept one has is that one (which takes its User-Agent when it has
// none of its own); a name a kept one has gets a number.
// Groups' use lists follow. It returns the names of those added.
func mergeImportedSubs(p *profile.Profile, kept, imported []profile.Subscription) []string {
	p.Subscriptions = kept
	taken := map[string]bool{}
	for _, s := range kept {
		taken[s.Name] = true
	}
	for _, e := range p.Proxies {
		taken[e.Name] = true
	}
	for _, g := range p.Groups {
		taken[g.Name] = true
	}
	rename := map[string]string{}
	var added []string
	for _, sub := range imported {
		if i := slices.IndexFunc(kept, func(k profile.Subscription) bool { return k.URL == sub.URL }); i >= 0 {
			rename[sub.Name] = kept[i].Name
			if kept[i].UserAgent == "" {
				// The provider may answer only that client.
				kept[i].UserAgent = sub.UserAgent
			}
			continue
		}
		name := sub.Name
		for n := 2; taken[name]; n++ {
			name = sub.Name + " " + strconv.Itoa(n)
		}
		taken[name] = true
		rename[sub.Name] = name
		sub.Name = name
		p.Subscriptions = append(p.Subscriptions, sub)
		added = append(added, name)
	}
	for i := range p.Groups {
		use := p.Groups[i].Use[:0:0]
		for _, u := range p.Groups[i].Use {
			if r, ok := rename[u]; ok {
				u = r
			}
			if !slices.Contains(use, u) {
				use = append(use, u)
			}
		}
		p.Groups[i].Use = use
	}
	return added
}

// kickUpdates asks the background loop to fetch what is due now.
func (s *Service) kickUpdates() {
	if s.ruleKick == nil {
		return
	}
	select {
	case s.ruleKick <- struct{}{}:
	default:
	}
}

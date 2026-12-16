package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// installTimeout bounds reading the subscription a one-click import adds.
const installTimeout = 90 * time.Second

// installInterval is how often an imported subscription is read again.
const installInterval = "12h"

// SubscriptionWithURL is the name of the subscription at raw, or "".
func (s *Service) SubscriptionWithURL(raw string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.prof.Subscriptions {
		if sub.URL == raw {
			return sub.Name
		}
	}
	return ""
}

// InstallSubscription adds the subscription a one-click import link names
// (linker://install-config), the way the Subscriptions page adds one: read
// it now, put its lines in the main group, and pick a line when there was
// none. A subscription with the same address is updated instead; a name in
// use gets a number. The address is never logged or put in events.
func (s *Service) InstallSubscription(req api.SubscriptionInstall) (api.Change, error) {
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	defer cancel()
	if name := s.SubscriptionWithURL(req.URL); name != "" {
		res, err := s.UpdateSubscriptions(ctx, []string{name})
		if err != nil {
			return api.Change{}, err
		}
		for _, r := range res {
			if r.Error != "" {
				// The update's own known problem (sub.http, sub.network, ...).
				e := errorf(api.CodeUnavailable, "check the subscription on the Subscriptions page", "update %s: %s", name, r.Error)
				e.ReasonCode, e.ReasonArgs = r.ErrorCode, r.ErrorArgs
				return api.Change{}, e
			}
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return sum(api.SumSubsUpdated, "subscriptions updated").change(api.Change{Applied: true, Revision: s.rev}), nil
	}
	s.mu.Lock()
	name := uniqueSubName(s.prof, req.Name)
	group := mainGroupOf(s.prof)
	s.mu.Unlock()
	// 12h, as the Subscriptions page adds one.
	return s.AddSubscription(ctx, api.SubscriptionAdd{Subscription: profile.Subscription{Name: name, URL: req.URL, Interval: installInterval}, Group: group, Update: true})
}

// uniqueSubName is name, or name 2, name 3, ... when taken.
func uniqueSubName(p *profile.Profile, name string) string {
	taken := map[string]bool{}
	for _, sub := range p.Subscriptions {
		taken[sub.Name] = true
	}
	if !taken[name] {
		return name
	}
	for i := 2; ; i++ {
		if n := fmt.Sprintf("%s %d", name, i); !taken[n] {
			return n
		}
	}
}

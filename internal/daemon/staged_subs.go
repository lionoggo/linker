package daemon

import "maps"

// withStagedSubsLocked runs fn with fetched subscription caches layered over
// the current ones, then restores the current caches. Callers hold s.mu.
func (s *Service) withStagedSubsLocked(fetched map[string]*subCache, fn func() error) error {
	old := s.subs
	s.subs = maps.Clone(old)
	defer func() { s.subs = old }()
	for name, c := range fetched {
		s.subs[name] = c
	}
	return fn()
}

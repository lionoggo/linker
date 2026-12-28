package daemon

import "maps"

// GlobalHotkeys returns a copy of the desktop's saved shortcuts. Registration
// and runtime errors belong to the desktop app, not the headless daemon.
func (s *Service) GlobalHotkeys() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.st.GlobalHotkeys)
}

// SaveGlobalHotkeys persists local preferences without reloading the profile
// or touching the core, system proxy or enhanced mode.
func (s *Service) SaveGlobalHotkeys(bindings map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.st.GlobalHotkeys
	s.st.GlobalHotkeys = maps.Clone(bindings)
	if s.home != "" {
		if err := s.writeStateLocked(); err != nil {
			s.st.GlobalHotkeys = prev
			return err
		}
	}
	return nil
}

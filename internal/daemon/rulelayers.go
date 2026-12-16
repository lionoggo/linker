package daemon

import "github.com/chenhg5/linker/internal/profile"

// Which layer a connection's rule belongs to (GET /v1/requests): the core
// reports the rule a connection matched by its text; the build knows, for
// each of the config's route rules, its text (core.RuleChecker) and the
// profile rule it routes for (compile.Result.RuleOrigin), and so its layer.

// ruleLayers maps rule text to the layer of the first route rule with that
// text (the one the core matches first): "override:<name>", a temporary
// rule's id or "module:<name>", "" for the person's own rules. layerOf
// gives the layer of an index of the built profile's rules.
//
// names and origin describe the same rules, one for one; when their counts
// differ (a core that names rules another way), nothing is paired rather
// than the wrong rules.
func ruleLayers(names []string, origin []int, layerOf func(int) string) map[string]string {
	out := map[string]string{}
	if len(names) != len(origin) {
		return out
	}
	for k, name := range names {
		if origin[k] < 0 || name == "" {
			continue
		}
		if _, seen := out[name]; seen {
			continue
		}
		out[name] = layerOf(origin[k])
	}
	return out
}

// startCore starts cfg, the config the latest build made, and keeps that
// build's rule layers for the connections it routes. Callers hold s.mu.
//
// A service check needs a core that stays up: a start or reload stops
// it, so its lines do not come back failed (and cached so) mid-reload.
func (s *Service) startCore(cfg []byte, previous ...*profile.Profile) error {
	s.stopUnlockRun()
	if err := s.core.Start(cfg); err != nil {
		return s.failDNSReload(err, s.builtNamedDNS, previous...)
	}
	s.noteGeoSets(s.builtGeo)
	s.compiledFiles = s.builtFiles
	m := s.builtRules
	s.runRules.Store(&m)
	s.runNamedDNS, s.runDNSRevision = s.builtNamedDNS, s.rev
	s.dnsReloadSuspended = false
	s.runDNSGeneration++
	// Whatever loaded this config built the state in force: an automatic
	// reload waiting for the Linker Helper (network.go) is done.
	s.clearReloadPendingLocked()
	return nil
}

// layerOfRule is the layer of the running config's rule with that text,
// "" for the person's own rules or when it is not known.
func (s *Service) layerOfRule(rule string) string {
	m := s.runRules.Load()
	if m == nil || rule == "" {
		return ""
	}
	return (*m)[rule]
}

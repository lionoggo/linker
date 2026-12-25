package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// ruleConfigBase identifies configured rule conditions and their sources.
// Live selections and network observations belong to the preview baseline,
// not the identity used to navigate from a request to its configured rule.
func (s *Service) ruleConfigBase() string {
	b, _ := json.Marshal(struct {
		Revision string
		Layers   []layer
		Modules  []backup.Module
		Mode     string
	}{s.rev, s.liveLayers(), s.backupModulesLocked(), s.effectiveMode(s.prof)})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type requestReference struct {
	Index    *int
	Revision string
	Layer    string
}

type ruleReferences struct {
	Revision string
	LoadedAt time.Time
	Indexes  map[string]int
	Layers   map[string]string
}

func ruleIndexes(names []string, origin []int, source func(int) (string, int)) map[string]int {
	out := map[string]int{}
	if len(names) != len(origin) {
		return out
	}
	seen := map[string]bool{}
	for i, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if origin[i] < 0 {
			continue
		}
		layer, own := source(origin[i])
		if layer == "" {
			out[name] = own
		}
	}
	return out
}

func (s *Service) ruleReference(c core.Connection) requestReference {
	r := s.runReferences.Load()
	if r == nil || c.Start.IsZero() || c.Start.Before(r.LoadedAt) {
		return requestReference{}
	}
	out := requestReference{Revision: r.Revision, Layer: r.Layers[c.Rule]}
	if i, ok := r.Indexes[c.Rule]; ok {
		out.Index = &i
	}
	return out
}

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
	if err := s.timeStart(func() error { return s.core.Start(cfg) }); err != nil {
		return s.failDNSReload(err, s.builtNamedDNS, previous...)
	}
	s.noteGeoSets(s.builtGeo)
	s.compiledFiles = s.builtFiles
	m := s.builtRules
	s.runRules.Store(&m)
	s.runReferences.Store(&ruleReferences{Revision: s.ruleConfigBase(), LoadedAt: time.Now(), Indexes: s.builtIndexes, Layers: m})
	s.runNamedDNS, s.runDNSRevision = s.builtNamedDNS, s.rev
	s.runULA = s.builtULA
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

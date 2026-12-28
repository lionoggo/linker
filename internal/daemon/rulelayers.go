package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/compile"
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
// rule's id, "module:<name>" or "sub_rules:<table>" (a sub-rule table's
// rules: fixed, from compile.Result.RuleLayer), "" for the person's own
// rules. layerOf gives the layer of an index of the built profile's rules.
//
// names and origin describe the same rules, one for one; when their counts
// differ (a core that names rules another way), nothing is paired rather
// than the wrong rules.
func ruleLayers(names []string, origin []int, fixed []string, layerOf func(int) string) map[string]string {
	out := map[string]string{}
	if len(names) != len(origin) || (fixed != nil && len(fixed) != len(origin)) {
		return out
	}
	for k, name := range names {
		if name == "" {
			continue
		}
		if _, seen := out[name]; seen {
			continue
		}
		switch {
		case fixed != nil && fixed[k] != "":
			out[name] = fixed[k]
		case origin[k] >= 0:
			out[name] = layerOf(origin[k])
		}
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
	// Looked at before the start: a file replaced meanwhile counts as not
	// loaded, at worst one reload too many, never a missed one.
	setFiles := configSetFiles(cfg)
	err := s.timeStart(func() error {
		err := s.startWithGateway(cfg)
		// A start can fail on something the next try can avoid: the stats
		// API's port, free when it was picked, taken since by another
		// program; or a system that will not give the interface an IPv6
		// address (#372). Each try fixes one of them (the rule set files
		// stay the same). Together they are one start.
		for try := 0; err != nil && try < 4; try++ {
			next, ok := s.retryConfig(cfg, err)
			if !ok {
				break
			}
			cfg = next
			err = s.startWithGateway(cfg)
		}
		return err
	})
	if err != nil {
		// A start that failed said why; the Helper watch does not repeat
		// it (WatchHelper recovers only a core that ran and was lost).
		s.hrec.seenUp = false
		// Only now, with every try used up, is a core that carried named
		// DNS stopped on purpose.
		return s.failDNSReload(err, s.builtNamedDNS, previous...)
	}
	s.coreStarts.Add(1)
	s.refreshAppBlockPermitLocked() // a new TUN: let blocked apps through it
	s.runSetFiles, s.geoTried = setFiles, nil
	s.noteGeoSets(s.builtGeo)
	s.compiledFiles = s.builtFiles
	fetch := s.builtFetch
	s.fetchVia.Store(&fetch)
	s.runDeviceFallback = s.builtDeviceFallback
	s.runDeviceNetwork = s.builtDeviceNetwork
	s.deviceFallbackAt = time.Now()
	s.runPending = append([]string(nil), s.builtPending...)
	if len(s.runPending) > 0 && s.ruleKick != nil {
		select { // fetch the missing rule data now, not at the next tick
		case s.ruleKick <- struct{}{}:
		default:
		}
	}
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
	lines := s.builtRuleLines
	s.runRuleLines.Store(&lines)
	return nil
}

// ruleLines maps rule text to the profile rule line of the first route
// rule with that text (see ruleLayers); rules Linker adds itself have
// none. In rule mode the MATCH rule is the core's final outbound, which
// the core reports as "final".
func ruleLines(names []string, origin []int, rules []profile.Rule, ruleMode bool) map[string]string {
	out := map[string]string{}
	if ruleMode {
		for _, r := range rules {
			if r.Type == profile.RuleMatch {
				out["final"] = r.Line
				break
			}
		}
	}
	if len(names) != len(origin) {
		return out
	}
	for k, name := range names {
		if _, seen := out[name]; seen || name == "" {
			continue
		}
		if i := origin[k]; i >= 0 && i < len(rules) {
			out[name] = rules[i].Line
		}
	}
	return out
}

// lineOfRule is the profile rule line of the running config's rule with
// that text, "" when not known.
func (s *Service) lineOfRule(rule string) string {
	m := s.runRuleLines.Load()
	if m == nil || rule == "" {
		return ""
	}
	return (*m)[rule]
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

// retryConfig is cfg changed so that a start that failed with err can
// succeed, or false when err is not one a change can avoid.
func (s *Service) retryConfig(cfg []byte, err error) ([]byte, bool) {
	if compile.TUNIPv6Refused(err) {
		// Start without the interface's IPv6 address, as on a system
		// without IPv6, and keep to that until Linker restarts.
		v4, ok, _ := compile.WithoutTUNIPv6(cfg)
		if !ok {
			return nil, false
		}
		s.tunNoIPv6 = true
		msg := err.Error()
		s.event("start", "this computer would not give the enhanced-mode interface an IPv6 address (%s); enhanced mode runs with IPv4 only", msg[strings.Index(msg, "set ipv6 address"):])
		return v4, true
	}
	if moved, ok := s.moveFetchPort(cfg, err); ok {
		return moved, true
	}
	return s.moveController(cfg, err)
}

// moveFetchPort is cfg with the fetch port (compile.Options.Fetch) on a
// new free port, when err says the start could not listen on the one cfg
// names; the Service keeps the new address for later builds.
func (s *Service) moveFetchPort(cfg []byte, err error) ([]byte, bool) {
	var c map[string]any
	d := json.NewDecoder(bytes.NewReader(cfg))
	d.UseNumber() // numbers stay as written
	if d.Decode(&c) != nil {
		return nil, false
	}
	ins, _ := c["inbounds"].([]any)
	for _, x := range ins {
		in, _ := x.(map[string]any)
		if in == nil || in["tag"] != compile.TagFetchIn {
			continue
		}
		host, _ := in["listen"].(string)
		port, _ := in["listen_port"].(json.Number)
		old := net.JoinHostPort(host, port.String())
		if !strings.Contains(err.Error(), old) {
			return nil, false
		}
		addr := privateAddr()
		for addr == old || addr == s.ctrl || addr == s.ctrlTUN || addr == s.fetchPort || addr == s.fetchPortTUN {
			addr = privateAddr()
		}
		switch old {
		case s.fetchPort:
			s.fetchPort = addr
		case s.fetchPortTUN:
			s.fetchPortTUN = addr
		}
		_, p, _ := net.SplitHostPort(addr)
		n, _ := strconv.Atoi(p)
		in["listen"], in["listen_port"] = "127.0.0.1", n
		moved, merr := json.Marshal(c)
		if merr != nil {
			return nil, false
		}
		s.builtFetch = addr
		s.event("start", "the port for Linker's own downloads %s was taken by another program; using %s", old, addr)
		return moved, true
	}
	return nil, false
}

// moveController is cfg with its stats API on a new free port, when err
// says the start could not listen on the one cfg names; the Service keeps
// the new address for later builds.
func (s *Service) moveController(cfg []byte, err error) ([]byte, bool) {
	var c map[string]any
	d := json.NewDecoder(bytes.NewReader(cfg))
	d.UseNumber() // numbers stay as written
	if d.Decode(&c) != nil {
		return nil, false
	}
	exp, _ := c["experimental"].(map[string]any)
	clash, _ := exp["clash_api"].(map[string]any)
	old, _ := clash["external_controller"].(string)
	if old == "" || !strings.Contains(err.Error(), old) {
		return nil, false
	}
	addr := privateAddr()
	for addr == old || addr == s.ctrl || addr == s.ctrlTUN {
		addr = privateAddr()
	}
	switch old {
	case s.ctrl:
		s.ctrl = addr
	case s.ctrlTUN:
		s.ctrlTUN = addr
	}
	clash["external_controller"] = addr
	moved, merr := json.Marshal(c)
	if merr != nil {
		return nil, false
	}
	s.event("start", "the stats port %s was taken by another program; using %s", old, addr)
	return moved, true
}

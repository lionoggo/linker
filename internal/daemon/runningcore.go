package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// Starting the core over ends every open connection, so an update that
// brought nothing new must not do it (UpdateSubscriptions). What decides is
// not what the update changed but what the core runs with: a start also
// loads whatever waited for one (geo data, a change the core missed), so it
// is left out only when it would change nothing. In doubt the core starts
// over: at worst that is one start too many, never a core left behind.

// coreInput identifies what a start with cfg, the config of the latest
// build, gives the core and what this service then notes about it. The
// members select groups start on are left out: they move while the core
// runs, and coreIsCurrentLocked asks the core for them. "" when it cannot
// tell. Callers hold s.mu.
func (s *Service) coreInput(cfg []byte) string {
	c, _, ok := splitSelections(cfg)
	if !ok {
		return ""
	}
	device := ""
	if s.builtDeviceFallback != nil {
		device = s.builtDeviceNetwork
	}
	remoted := false
	if sw, ok := s.core.(switcher); ok {
		remoted = sw.Remoted()
	}
	b, err := json.Marshal(struct {
		Config  json.RawMessage
		Files   map[string]compile.LocalRuleSet // unused copies too: compiledFiles
		Rules   string                          // the revision requests refer to
		Gateway string                          // forwarding depends on the interface
		Device  string
		Remoted bool
	}{c, s.builtFiles, s.ruleConfigBase(), fmt.Sprint(s.lanGW.plan), device, remoted})
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// splitSelections is cfg, with its keys in a fixed order, without the
// members its select groups start on, and those members by group.
func splitSelections(cfg []byte) ([]byte, map[string]string, bool) {
	d := json.NewDecoder(bytes.NewReader(cfg))
	d.UseNumber() // numbers stay as written
	var c map[string]any
	if d.Decode(&c) != nil {
		return nil, nil, false
	}
	sel := map[string]string{}
	outs, _ := c["outbounds"].([]any)
	for _, x := range outs {
		o, _ := x.(map[string]any)
		if o == nil || o["type"] != "selector" {
			continue
		}
		tag, _ := o["tag"].(string)
		if m, _ := o["default"].(string); m != "" {
			sel[tag] = m
		}
		delete(o, "default")
	}
	b, err := json.Marshal(c)
	return b, sel, err == nil
}

// coreIsCurrentLocked reports whether the running core already is what
// starting it with cfg, just built for p, would make it, and nothing waits
// for a start. Callers hold s.mu and know that the core runs.
func (s *Service) coreIsCurrentLocked(p *profile.Profile, cfg []byte) bool {
	if s.runInput == "" || s.reloadPending != nil || s.dnsReloadSuspended {
		return false
	}
	if sw, ok := s.core.(switcher); ok && sw.Remoted() != s.wantRemote(s.effectiveProfile(p)) {
		return false // pickCore would move it
	}
	if gw := s.lanGW; gw.started && (gw.forwarding != core.ForwardingOn || gw.dnsErr != "") {
		return false // a start tries the rest of the gateway again
	}
	if s.coreInput(cfg) != s.runInput {
		return false
	}
	// The same rule set files may have new contents by now.
	if len(s.staleSets(s.builtFiles)) > 0 || s.frozenSetsChanged(p) {
		return false
	}
	return s.selectionsInForce(cfg)
}

// frozenSetsChanged reports whether a rule set of named DNS, which every
// core reads only when it starts, was replaced since. Callers hold s.mu.
func (s *Service) frozenSetsChanged(p *profile.Profile) bool {
	for key := range dnsPolicyRuleSets(p) {
		f, ok := s.builtFiles[key]
		if !ok {
			continue // no copy yet, as when the core started: see coreInput
		}
		was, ok := s.runSetFiles[f.Path]
		if !ok {
			return true
		}
		// A copy is replaced by a new file, and only by other contents.
		now, err := os.Stat(f.Path)
		if err != nil || now.Size() != was.Size() || !now.ModTime().Equal(was.ModTime()) {
			return true
		}
	}
	return false
}

// selectionsInForce reports whether the core's select groups are on the
// members cfg starts them on: a live switch can have failed.
func (s *Service) selectionsInForce(cfg []byte) bool {
	_, want, ok := splitSelections(cfg)
	if !ok {
		return false
	}
	if len(want) == 0 {
		return true
	}
	groups, err := s.core.Groups()
	if err != nil {
		return false
	}
	live := map[string]string{}
	for _, g := range groups {
		live[g.Name] = g.Selected
	}
	for g, m := range want {
		if live[g] != m {
			return false
		}
	}
	return true
}

// kickPendingRuleData asks the background loop to fetch the rule data the
// running config stands in for now, not at its next tick. Callers hold s.mu.
func (s *Service) kickPendingRuleData() {
	if len(s.runPending) == 0 || s.ruleKick == nil {
		return
	}
	select {
	case s.ruleKick <- struct{}{}:
	default:
	}
}

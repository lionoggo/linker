package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/profile"
)

// Network policies (profile.NetworkPolicy) switch the mode or lines by
// network. What a policy sets is an overlay on the person's own settings:
// it is never written to profile.yaml or state.json, so leaving the
// network brings back exactly what they had, and a choice made by hand on
// that network wins until the network changes.
//
// Locks: s.netMu guards only the snapshot, so Network() can be called
// with s.mu held (explain does). The order is always s.mu, then s.netMu.

// netOverlay is what the matching policy sets on top of the person's
// settings. Guarded by s.mu.
type netOverlay struct {
	policy string            // the matching policy's name; "" for none
	def    string            // its definition, to notice edits
	mode   string            // "" keeps the profile's mode
	sel    map[string]string // group -> member
}

func policyDef(p *profile.NetworkPolicy) string {
	b, _ := json.Marshal(p)
	return string(b)
}

// overlayFor is the overlay for network n under profile p. When the same
// policy (unchanged) still matches, prev is kept, so what was chosen by
// hand on this network stays chosen.
func overlayFor(p *profile.Profile, n netinfo.Snapshot, known bool, prev netOverlay) netOverlay {
	if !known {
		return netOverlay{}
	}
	pol := p.PolicyFor(n)
	if pol == nil {
		return netOverlay{}
	}
	def := policyDef(pol)
	if prev.policy == pol.Name && prev.def == def {
		return prev
	}
	return netOverlay{policy: pol.Name, def: def, mode: pol.Mode, sel: maps.Clone(pol.Select)}
}

// effectiveMode is the mode in force: the overlay's, else the profile's.
func (s *Service) effectiveMode(p *profile.Profile) string {
	if s.netOv.mode != "" {
		return s.netOv.mode
	}
	return p.Mode
}

// withOverlay returns p with the network policy's mode and the live
// layers' rules (layers.go), for building and explaining. Callers hold s.mu.
func (s *Service) withOverlay(p *profile.Profile) *profile.Profile {
	if m := s.effectiveMode(p); m != p.Mode {
		cp := *p
		cp.Mode = m
		p = &cp
	}
	return s.withLayers(p)
}

// overlaySelections adds the overlay's picks to sel, where the group
// still has that member.
func (s *Service) overlaySelections(r *profile.Resolved, sel map[string]string) {
	for g, m := range s.netOv.sel {
		if rg, ok := r.Group(g); ok && slices.Contains(rg.Members, m) {
			sel[g] = m
		}
	}
}

// usesSubnet reports whether any rule, also inside AND, OR and NOT, is a
// SUBNET rule: those compile against the current network, so a network
// change needs a reload.
func usesSubnet(p *profile.Profile) bool {
	found := false
	for _, line := range p.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			continue
		}
		r.Walk(func(x profile.Rule) { found = found || strings.EqualFold(x.Type, "SUBNET") })
		if found {
			return true
		}
	}
	return false
}

// Network returns the network the computer is on, and whether it has been
// read yet. It takes only s.netMu, so callers may hold s.mu.
func (s *Service) Network() (netinfo.Snapshot, bool) {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	return s.netSnap, s.netKnown
}

// readNetwork reads the current network (netinfo.Current; tests replace it).
func (s *Service) readNetwork(ctx context.Context) (netinfo.Snapshot, error) {
	if s.netRead != nil {
		return s.netRead(ctx)
	}
	return netinfo.Current(ctx)
}

// localKey is a cheap, permission-free summary of the interfaces and their
// addresses (no external tools): when it changes, the network may have.
func localKey() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var parts []string
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		as, _ := ifc.Addrs()
		for _, a := range as {
			parts = append(parts, ifc.Name+"="+a.String())
		}
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// netWatch decides when to read the full network (see WatchNetwork).
type netWatch struct {
	last, pending string    // local key read last time, and a change seen once
	full          time.Time // last full read, monotonic
	wall          time.Time // last look, wall clock (counts time asleep)
}

// step takes one look (the local key, now) and reports whether to read the
// full network: once a change of local addresses has held for two looks;
// right after the computer wakes (the wall clock jumped while the
// monotonic one, which stops in sleep, did not), since it may have woken
// on another network that hands out the same address; and every minute.
func (w *netWatch) step(key string, now time.Time) bool {
	wall := now.Round(0)
	woke := !w.wall.IsZero() && wall.Sub(w.wall) > 15*time.Second
	w.wall = wall
	refresh := false
	switch {
	case woke:
		refresh = true
	case key != w.last && key != w.pending:
		w.pending = key // changed: look once more, it may still be settling
	case key != w.last && key == w.pending:
		refresh = true
	case now.Sub(w.full) >= time.Minute:
		refresh = true
	}
	if refresh {
		w.last, w.pending, w.full = key, "", now
	}
	return refresh
}

// WatchNetwork follows the network until ctx ends: it looks at the local
// addresses every 5 seconds (cheap, no external tools) and reads the full
// network (gateway, router, Wi-Fi) when netWatch.step says so. On a phone
// the app says when the network changed (NetworkChanged) instead: reading
// the local addresses takes a netlink socket, which Android refuses apps.
func (s *Service) WatchNetwork(ctx context.Context) {
	s.refreshNetwork(ctx)
	if s.mobile() {
		s.watchNetworkByApp(ctx)
		return
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	w := netWatch{last: localKey(), full: time.Now(), wall: time.Now().Round(0)}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if w.step(localKey(), time.Now()) {
				s.refreshNetwork(ctx)
			}
		}
	}
}

// watchNetworkByApp reads the network when the app reports a change, and
// every minute in case a report was missed.
func (s *Service) watchNetworkByApp(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.netChanged:
		case <-tick.C:
		}
		s.refreshNetwork(ctx)
	}
}

// NetworkChanged tells the daemon the network may have changed (the phone
// apps call it from the system's network callbacks): it reads the network
// again soon. It does not block.
func (s *Service) NetworkChanged() {
	select {
	case s.netChanged <- struct{}{}:
	default: // a read is already due
	}
}

// refreshNetwork reads the network and, when it changed, applies the
// policies and SUBNET rules to it.
func (s *Service) refreshNetwork(ctx context.Context) {
	n, err := s.readNetwork(ctx)
	if err != nil {
		return
	}
	s.setNetwork(n)
}

// setNetwork records n and reacts when the network changed.
func (s *Service) setNetwork(n netinfo.Snapshot) {
	s.netMu.Lock()
	changed := !s.netKnown || s.netSnap.Fingerprint() != n.Fingerprint()
	s.netSnap, s.netKnown = n, true
	s.netMu.Unlock()
	if !changed {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onNetworkLocked(n)
}

// onNetworkLocked moves to the policy for network n: a change of lines is
// made live (no reload); a change of mode, or any change while SUBNET
// rules are in use, reloads once.
func (s *Service) onNetworkLocked(n netinfo.Snapshot) {
	old := s.netOv
	ov := overlayFor(s.prof, n, true, old)
	subnet := usesSubnet(s.prof)
	gateway := s.lanGatewayChanged() || s.lanAuthChanged() || s.lanSourcesChanged()
	device := s.runDeviceFallback != nil && s.runDeviceNetwork != s.deviceNetworkKey()
	if ov.policy == old.policy && ov.def == old.def && !subnet && !gateway && !device {
		return
	}
	oldMode := s.effectiveMode(s.prof)
	newMode := ov.mode
	if newMode == "" {
		newMode = s.prof.Mode
	}
	// A Helper that does not answer its status RPC is not a stopped core.
	running, known := s.autoRunStateLocked()
	reload := running && (newMode != oldMode || subnet || gateway || device)
	if reload {
		// Capture the person's picks while the old overlay still says
		// which live picks are the policy's, not theirs.
		s.captureSelection()
	}
	s.netOv = ov
	if ov.policy != old.policy {
		if ov.policy != "" {
			s.eventCode("network", note(api.EvNetPolicy, describeOverlay(ov, old, s.prof), "name", ov.policy))
		} else {
			s.event("network", "%s", describeOverlay(ov, old, s.prof))
		}
	}
	why := "network changed"
	if ov.policy != "" {
		why = "network policy " + ov.policy
	}
	if !known {
		// Neither a reload nor a live switch can be made now; the core may
		// still run with the previous network's mode and picks.
		if newMode != oldMode || subnet || gateway || device || !maps.Equal(old.sel, ov.sel) {
			s.markReloadPendingLocked(why, errHelperStatusUnknown(), old.sel)
		}
		return
	}
	if !running {
		return
	}
	if reload {
		if err := s.reloadLocked(why, false); err != nil {
			s.event("network", "reload failed: %v", err)
			if isHelperStateUnknown(err) {
				s.markReloadPendingLocked(why, err, old.sel)
			}
		}
		return
	}
	s.moveSelectionsLocked(old, ov)
}

// moveSelectionsLocked switches select groups live from overlay old to
// ov: groups ov no longer sets go back to the person's own pick.
func (s *Service) moveSelectionsLocked(old, ov netOverlay) {
	want := map[string]string{}
	for g := range old.sel {
		if _, still := ov.sel[g]; !still {
			if m := s.st.Selected[g]; m != "" {
				want[g] = m
			} else if m := s.wantSel[g]; m != "" {
				want[g] = m
			}
		}
	}
	for g, m := range ov.sel {
		if old.sel[g] != m {
			want[g] = m
		}
	}
	if name := s.prof.TailnetPolicy(); name != "" && (old.sel[name] != ov.sel[name]) {
		// The tailnet's exit node is not a group: the tailnet loop moves it.
		s.kickTailnet()
	}
	for g, m := range want {
		if g == s.prof.TailnetPolicy() {
			continue
		}
		if err := s.core.Select(g, m); err != nil {
			continue
		}
		s.closeConns(func(c core.Connection) bool { return through(g)(c) && !slices.Contains(c.Chain, m) })
	}
}

// reloadLocked restarts a running core with the current profile and
// overlay, keeping the lines picked by hand (captured first unless the
// caller already did).
func (s *Service) reloadLocked(summary string, capture bool) error {
	if capture {
		s.captureSelection()
	}
	_, _, cfg, err := s.build(s.prof)
	if err != nil {
		return s.failReloadLocked(summary, err)
	}
	if err := s.pickCore(s.prof); err != nil {
		return s.failReloadLocked(summary, err)
	}
	if err := s.startCore(cfg); err != nil {
		s.lastErr = err.Error()
		return err
	}
	s.reselect()
	s.speed.markDirty()
	s.event("reload", "%s; reloaded, so open connections restarted", summary)
	return nil
}

func describeOverlay(ov, old netOverlay, p *profile.Profile) string {
	if ov.policy == "" {
		return fmt.Sprintf("left the network of %q: back to your own settings", old.policy)
	}
	var parts []string
	if ov.mode != "" {
		parts = append(parts, "mode "+ov.mode)
	}
	gs := slices.Sorted(maps.Keys(ov.sel))
	for _, g := range gs {
		parts = append(parts, g+" → "+ov.sel[g])
	}
	return fmt.Sprintf("on the network of %q: %s", ov.policy, strings.Join(parts, ", "))
}

// NetworkInfo is GET /v1/network.
func (s *Service) NetworkInfo() api.Network {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, known := s.Network()
	out := api.Network{Network: n, Known: known, Policies: s.prof.NetworkPolicies, Policy: s.netOv.policy, Mode: s.netOv.mode, Select: s.netOv.sel}
	if out.Policies == nil {
		out.Policies = []profile.NetworkPolicy{}
	}
	return out
}

// SetNetworkPolicy adds or replaces a policy by name, or removes one.
// Here fills the match with the current network's router (its MAC, else
// the gateway's IP).
func (s *Service) SetNetworkPolicy(req api.NetworkPolicyRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if req.Remove != "" {
		i := slices.IndexFunc(p.NetworkPolicies, func(x profile.NetworkPolicy) bool { return x.Name == req.Remove })
		if i < 0 {
			return api.Change{}, errorf(api.CodeNotFound, "`linker network show` lists the policies", "no network policy %q", req.Remove)
		}
		p.NetworkPolicies = slices.Delete(p.NetworkPolicies, i, i+1)
		return s.apply(p, req.DryRun, sum(api.SumNetPolicyRemoved, "network policy %s removed", "name", req.Remove))
	}
	pol := req.Policy
	if req.Here {
		n, known := s.Network()
		switch {
		case !known || !n.Online():
			return api.Change{}, actFirst(errorf(api.CodeUnavailable, "connect to the network first, or pass the router or cidr yourself", "not on a network"))
		case n.RouterMAC != "":
			pol.Match.Router = append(pol.Match.Router, n.RouterMAC)
		case n.Gateway.IsValid():
			pol.Match.Gateway = append(pol.Match.Gateway, n.Gateway)
		default:
			return api.Change{}, actFirst(errorf(api.CodeUnavailable, "pass the router or cidr yourself", "this network's router could not be read"))
		}
	}
	i := slices.IndexFunc(p.NetworkPolicies, func(x profile.NetworkPolicy) bool { return x.Name == pol.Name })
	if i >= 0 {
		p.NetworkPolicies[i] = pol
	} else {
		p.NetworkPolicies = append(p.NetworkPolicies, pol)
	}
	return s.apply(p, req.DryRun, sum(api.SumNetPolicySet, "network policy %s set", "name", pol.Name))
}

// buildNetwork is the network for compile.Options.Network (SUBNET rules):
// nil until the network has been read. Called by build, under s.mu.
func (s *Service) buildNetwork() *netinfo.Snapshot {
	n, known := s.Network()
	if !known {
		return nil
	}
	return &n
}

// failReloadLocked handles a reload that failed before the core was
// replaced. When the Helper only did not answer (a slow probe after wake,
// say), its state is unknown rather than the configuration wrong: keep the
// running core as it is instead of suspending it and cutting traffic. An
// automatic reload whose state is kept is then retried
// (markReloadPendingLocked). A configuration that was rejected still fails
// closed for named DNS. Callers hold s.mu.
func (s *Service) failReloadLocked(summary string, err error) error {
	if isHelperStateUnknown(err) {
		s.lastErr = err.Error()
		s.event("reload", "%s; not applied because the Linker Helper did not answer, so the running core keeps its previous configuration: %s", summary, err)
		return err
	}
	return s.failDNSReload(err, len(s.prof.DNS.Servers) > 0)
}

// Automatic reloads (a network change, temporary rules that ended or were
// removed) change state that is already kept. When the Linker Helper that
// runs a named DNS or ipv6_allow_ula core does not answer, such a reload
// cannot be made, nor can the core be taken as stopped: the reload waits
// (pendingReload) and
// TempLoop retries it with a growing, bounded delay. A retry builds the
// state in force then (profile, network overlay, layers), never the state
// of the moment it was first asked for, so an edit that was refused or
// rolled back is not loaded. It never starts a core known to be stopped,
// and does not stop one either: there is no timeout after which traffic is
// cut. A rejected configuration or a failed replacement still fails closed
// as any reload does.

// pendingReload is an automatic reload waiting for the Linker Helper.
type pendingReload struct {
	summaries []string
	tries     int
	next      time.Time // when it may be tried again
	// errText is the lastErr it set: only that one is cleared with it.
	errText string
	// staleSel are network policy picks the running core may still carry
	// (the overlay before a change that was not loaded). captureSelection
	// must not take them for the person's own.
	staleSel map[string]string
}

const (
	reloadRetryFirst = 5 * time.Second
	reloadRetryMax   = 2 * time.Minute
	maxReloadReasons = 4
)

// reloadRetryDelay is the wait before retry number tries+1.
func reloadRetryDelay(tries int) time.Duration {
	d := reloadRetryFirst
	for i := 1; i < tries && d < reloadRetryMax; i++ {
		d *= 2
	}
	return min(d, reloadRetryMax)
}

// errHelperStatusUnknown: the Helper did not say whether its core runs.
func errHelperStatusUnknown() error {
	return &helperStateUnknown{errorf(api.CodeUnavailable, "check that the Linker Helper is running", "the Linker Helper did not answer whether its core runs")}
}

// protectedHelperLocked reports whether the running core is known to be a
// named DNS or ipv6_allow_ula core in the Linker Helper (a reload of either
// asks the Helper what it supports), as loaded by this daemon and not
// suspended, or one that a saved ipv6_allow_ula profile waits to replace. Only then is an unanswered status taken as unknown rather
// than stopped. Callers hold s.mu.
func (s *Service) protectedHelperLocked() bool {
	sw, ok := s.core.(switcher)
	ula := s.runULA || s.st.Running && s.allowULA(s.prof)
	return ok && sw.Remoted() && (s.runNamedDNS || ula) && !s.dnsReloadSuspended
}

// autoRunStateLocked reports whether the core runs, for automatic reloads.
// known is false only for a protected Helper core (protectedHelperLocked)
// whose status RPC failed; for any other core a failed status means "not
// running", as before. Callers hold s.mu.
func (s *Service) autoRunStateLocked() (running, known bool) {
	if !s.protectedHelperLocked() {
		return s.core.Running(), true
	}
	q, ok := s.core.(core.RunningQuerier)
	if !ok {
		return s.core.Running(), true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	running, err := q.RunningContext(ctx)
	if err != nil {
		return false, false
	}
	return running, true
}

// markReloadPendingLocked records that the automatic reload for summary
// waits for the Helper (see above), or pushes an existing one's next try
// back. It does nothing unless the core is a protected Helper core: other
// failures keep their behavior. staleSel are the overlay picks the running
// core may still carry. Callers hold s.mu.
func (s *Service) markReloadPendingLocked(summary string, cause error, staleSel map[string]string) {
	if !s.protectedHelperLocked() {
		return
	}
	p := s.reloadPending
	if p == nil {
		p = &pendingReload{}
		s.reloadPending = p
		s.event("reload", "%s; waiting for the Linker Helper to answer, then reloading", summary)
	}
	if !slices.Contains(p.summaries, summary) && len(p.summaries) < maxReloadReasons {
		p.summaries = append(p.summaries, summary)
	}
	for g, m := range staleSel {
		if p.staleSel == nil {
			p.staleSel = map[string]string{}
		}
		if _, seen := p.staleSel[g]; !seen {
			p.staleSel[g] = m
		}
	}
	p.tries++
	p.next = s.now().Add(reloadRetryDelay(p.tries))
	p.errText = fmt.Sprintf("%s: not applied yet; Linker reloads when the Linker Helper answers: %v", strings.Join(p.summaries, "; "), cause)
	s.lastErr = p.errText
}

// clearReloadPendingLocked forgets a waiting reload, and its own error.
// Callers hold s.mu.
func (s *Service) clearReloadPendingLocked() {
	p := s.reloadPending
	if p == nil {
		return
	}
	if s.lastErr == p.errText {
		s.lastErr = ""
	}
	s.reloadPending = nil
}

// retryPendingReload tries a waiting reload once its delay is over. Called
// from TempLoop's tick after expireTemp, which clears or postpones it when
// it reloads itself, so one tick never reloads twice.
func (s *Service) retryPendingReload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.reloadPending
	if p == nil || s.now().Before(p.next) {
		return
	}
	if !s.protectedHelperLocked() {
		// Stopped, suspended or moved out of the Helper since: a later
		// start builds the current state anyway.
		s.clearReloadPendingLocked()
		return
	}
	summary := strings.Join(p.summaries, "; ")
	running, known := s.autoRunStateLocked()
	switch {
	case !known:
		s.markReloadPendingLocked(summary, errHelperStatusUnknown(), nil)
	case !running:
		// Known to be stopped: never start the core from here.
		s.clearReloadPendingLocked()
	default:
		err := s.reloadLocked(summary, true)
		switch {
		case err == nil:
			// startCore cleared it.
		case isHelperStateUnknown(err):
			s.markReloadPendingLocked(summary, err, nil)
		default:
			// Rejected or not replaced: reloadLocked failed as any reload
			// does (closed for named DNS). Nothing is retried.
			s.reloadPending = nil
			s.lastErr = err.Error()
		}
	}
}

package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// The embedded tailnet (profile tailscale): the official sing-box
// Tailscale endpoint in Linker's own core. The daemon gives it a state
// folder and a Taildrop folder, the login key while it has none, keeps it
// on the exit node chosen (live, like a select group's member), and tells
// people when a file arrives or a login is needed.
//
// Files under <home>/tailscale/<name>/:
//
//	state/     the node's identity (machine and node keys): never in
//	           backups, exports or diagnostics
//	taildrop/  received files, unless the profile names another folder
//
// The login key is kept in the secret store (tailnetSecretName) until the
// node has an identity; then it is deleted (kept for ephemeral nodes,
// which need it at every start).

// tailnetRun is the daemon's side of the tailnet. Guarded by s.mu.
type tailnetRun struct {
	// key is the login key read from the secret store (or just given),
	// passed to the core while the node has no identity.
	key       string
	keyLoaded bool
	// reserved are ports of Linker's API (and web UI): peers can never
	// reach them.
	reserved []int
	// For events and the reconcile loop: the state last seen, whether a
	// login was announced, the exit-node problem last reported, the files
	// already announced.
	state    string
	loginAt  string
	exitErr  string
	exitCode string
	files    map[string]bool
	filesN   int
	// suffix is the tailnet's MagicDNS suffix, once it reported one (the
	// route explainer matches names in it).
	suffix   string
	kick     chan struct{}
	kickOnce sync.Once
}

// tailnetSlug is name as a folder and secret name: lower case, a-z 0-9 -
// (the Linker Helper names its copy alike).
func tailnetSlug(name string) string { return core.TailnetSlug(name) }

// tailnetSecretName is where the login key is kept (secretstore names are
// [a-z0-9-], at most 64).
func tailnetSecretName(policy string) string {
	return "tailscale-" + tailnetSlug(policy) + "-auth-key"
}

func (s *Service) tailnetHome(policy string) string {
	return filepath.Join(s.home, "tailscale", tailnetSlug(policy))
}

func (s *Service) tailnetStateDir(policy string) string {
	return filepath.Join(s.tailnetHome(policy), "state")
}

// tailnetTaildropDir is where received files go: the profile's folder,
// else one next to the state.
func (s *Service) tailnetTaildropDir(t *profile.Tailscale) string {
	if d := t.TaildropDir; d != "" {
		if rest, ok := strings.CutPrefix(d, "~/"); ok {
			if h, err := os.UserHomeDir(); err == nil {
				return filepath.Join(h, rest)
			}
		}
		return filepath.Clean(d)
	}
	return filepath.Join(s.tailnetHome(t.PolicyName()), "taildrop")
}

// tailnetJoined reports whether the node has logged in: its state names a
// current login profile. (The state file exists before that too, holding
// only the machine key.) Only the names of the entries are looked at.
func tailnetJoined(stateDir string) bool {
	b, err := os.ReadFile(filepath.Join(stateDir, "tailscaled.state"))
	if err != nil || len(b) > 4<<20 {
		return false
	}
	var st map[string]json.RawMessage
	if json.Unmarshal(b, &st) != nil {
		return false
	}
	v := st["_current-profile"]
	return len(v) > 0 && string(v) != `""` && string(v) != "null"
}

// tailnetOptions are the compile options for p's tailnet: its folders
// (made here, 0700, when mkdir: for the profile in force), the login key
// while the node has none, and Linker's own ports. The exit node is never
// compiled in: the reconcile loop sets it live, so a choice made later
// and a cleared one both hold after a restart. Callers hold s.mu.
func (s *Service) tailnetOptions(p *profile.Profile, mkdir bool) (compile.TailnetOptions, error) {
	t := p.Tailscale
	if t == nil || s.mobile() {
		if mkdir {
			s.tsync.configure("", "", "")
		}
		return compile.TailnetOptions{}, nil
	}
	none := ""
	opt := compile.TailnetOptions{StateDir: s.tailnetStateDir(t.PolicyName()), TaildropDir: s.tailnetTaildropDir(t),
		ExitNode: &none, ReservedPorts: slices.Clone(s.tn.reserved)}
	if !tailnetJoined(opt.StateDir) || t.Ephemeral {
		opt.AuthKey = s.tn.key
	}
	if !mkdir {
		return opt, nil
	}
	if err := os.MkdirAll(opt.StateDir, 0o700); err != nil {
		return compile.TailnetOptions{}, errorf(api.CodeInternal, "check that Linker's data folder is writable", "tailnet state folder: %v", err)
	}
	if err := os.MkdirAll(opt.TaildropDir, 0o700); err != nil {
		e := errorf(api.CodeInvalid, "choose another tailscale.taildrop_dir", "Taildrop folder %s: %v", opt.TaildropDir, err)
		e.ReasonCode, e.ReasonArgs = api.ReasonTailscaleTaildropDir, map[string]string{"value": opt.TaildropDir}
		return compile.TailnetOptions{}, e
	}
	s.tsync.configure(tailnetSlug(t.PolicyName()), s.tailnetHome(t.PolicyName()), opt.TaildropDir)
	return opt, nil
}

// maskTailnetKey hides the tailnet login key in a compiled config shown
// to people (GET /v1/profile/compiled): the key is write-only.
func maskTailnetKey(cfg []byte) []byte {
	if !bytes.Contains(cfg, []byte(`"auth_key"`)) {
		return cfg
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(cfg))
	dec.UseNumber() // numbers stay as written
	if dec.Decode(&doc) != nil {
		return cfg
	}
	eps, _ := doc["endpoints"].([]any)
	changed := false
	for _, e := range eps {
		if m, ok := e.(map[string]any); ok && m["type"] == "tailscale" {
			if _, ok := m["auth_key"]; ok {
				m["auth_key"] = "***"
				changed = true
			}
		}
	}
	if !changed {
		return cfg
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return cfg
	}
	return out
}

// tailscaleReasons name the reason of each refused tailscale setting.
var tailscaleReasons = map[string]string{
	profile.TailscaleNameInvalid: api.ReasonTailscaleNameInvalid, profile.TailscaleExternalMode: api.ReasonTailscaleExternalMode,
	profile.TailscaleControlURL: api.ReasonTailscaleControlURL, profile.TailscaleHostname: api.ReasonTailscaleHostname,
	profile.TailscaleExitConflict: api.ReasonTailscaleExitConflict, profile.TailscaleRoute: api.ReasonTailscaleRoute,
	profile.TailscaleDefaultRoute: api.ReasonTailscaleDefaultRoute, profile.TailscaleTag: api.ReasonTailscaleTag,
	profile.TailscalePort: api.ReasonTailscalePort, profile.TailscalePortReserved: api.ReasonTailscalePortReserved,
	profile.TailscaleTaildropDir: api.ReasonTailscaleTaildropDir,
}

// tailscaleProfileReason gives e the reason of the first refused
// tailscale setting in err, if there is one.
func tailscaleProfileReason(e *api.Error, err error) {
	var te *profile.TailscaleError
	if errors.As(err, &te) {
		if code, ok := tailscaleReasons[te.Code]; ok {
			e.ReasonCode, e.ReasonArgs = code, te.Args
		}
	}
}

// tailnetNotBuilt says this build lacks Tailscale (a check of a config with
// the endpoint failed for that).
func tailnetNotBuilt(e *api.Error, err error) {
	if strings.Contains(err.Error(), "Tailscale is not included in this build") {
		e.ReasonCode = api.ReasonTailscaleNotBuilt
		e.Suggestion = "build Linker with the with_tailscale tag (make build does)"
	}
}

// tailnetRanges are the addresses a Tailscale client gives its interface.
var tailnetRanges = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// externalTailnet is the interface of a Tailscale client running on this
// computer ("" for none): one with a tailnet address. The embedded tailnet
// has no interface, so it is never its own. A variable for tests.
var externalTailnet = func() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			for _, r := range tailnetRanges {
				if r.Contains(ip) {
					return i.Name
				}
			}
		}
	}
	return ""
}

// tailnetExternalCheck refuses enhanced mode while a Tailscale app is
// connected (its interface has a tailnet address; quitting the app's window
// or menu bar item leaves the VPN up on macOS and Windows)
// (two tailnet stacks would fight over the routes and DNS, D2) and warns
// in normal mode, where the embedded tailnet only serves Linker's ports.
func tailnetExternalCheck(p *profile.Profile, remote bool, warnings *[]string) error {
	if p.Tailscale == nil {
		return nil
	}
	iface := externalTailnet()
	if iface == "" {
		return nil
	}
	if remote {
		e := errorf(api.CodeUnavailable, "disconnect the Tailscale app (Disconnect in its menu; quitting the app leaves its VPN connected), or use normal mode; to keep the app instead, remove the tailscale block and turn on tun_preserve_tailscale",
			"the Tailscale app is connected on this computer (%s): enhanced mode cannot run Linker's own tailnet beside it", iface)
		e.ReasonCode, e.ReasonArgs = api.ReasonTailscaleExternalClient, map[string]string{"iface": iface}
		return actFirst(e)
	}
	*warnings = append(*warnings, fmt.Sprintf("tailscale: the Tailscale app also runs on this computer (%s); apps that do not use Linker's ports reach the tailnet through it, not through Linker", iface))
	return nil
}

// loadTailnetKey reads the saved login key once, outside s.mu (the
// keychain tool can be slow).
func (s *Service) loadTailnetKey() {
	s.mu.Lock()
	t := s.prof.Tailscale
	done := s.tn.keyLoaded
	s.mu.Unlock()
	if t == nil || done || s.mobile() {
		return
	}
	key, _, err := s.secretsStore().Get(tailnetSecretName(t.PolicyName()))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.tn.key, s.tn.keyLoaded = key, true
		s.rememberSecretLocked(key)
	}
}

// setReservedPorts records the API's (and web UI's) listening addresses.
func (s *Service) setReservedPorts(addrs ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tn.reserved = nil
	for _, a := range addrs {
		if ap, err := netip.ParseAddrPort(a); err == nil {
			s.tn.reserved = append(s.tn.reserved, int(ap.Port()))
		} else if _, port, err := net.SplitHostPort(a); err == nil {
			var n int
			if _, err := fmt.Sscan(port, &n); err == nil && n > 0 {
				s.tn.reserved = append(s.tn.reserved, n)
			}
		}
	}
}

// tailnetWant is the exit node Linker keeps the tailnet on, and where the
// choice comes from: a network policy, a live choice, the profile.
// Callers hold s.mu.
func (s *Service) tailnetWant(p *profile.Profile) (want, from string) {
	name := p.TailnetPolicy()
	if name == "" {
		return "", ""
	}
	if v, ok := s.netOv.sel[name]; ok {
		return v, "network_policy"
	}
	if v, ok := s.st.Selected[name]; ok {
		return v, "chosen"
	}
	return p.Tailscale.ExitNode, "profile"
}

// tailnetSupported reports whether this daemon can run the tailnet: a
// desktop, and a core built with it.
func (s *Service) tailnetSupported() bool {
	c, ok := s.core.(core.TailnetCapability)
	return !s.mobile() && ok && c.SupportsTailnet()
}

func (s *Service) tailnetCore() (core.Tailnet, bool) {
	t, ok := s.core.(core.Tailnet)
	return t, ok
}

// tailnetAPIError is err from the core as an API error.
func tailnetAPIError(err error) *api.Error {
	var pe *core.PeerError
	switch {
	case errors.As(err, &pe):
		e := errorf(api.CodeNotFound, "`linker tailscale status` lists the tailnet's devices", "%v", err)
		switch pe.Code {
		case "peer_ambiguous":
			e.Code = api.CodeInvalid
			return reason(e, api.ReasonTailscalePeerAmbiguous, "peer", pe.Peer)
		case "not_exit_node":
			e.Code = api.CodeInvalid
			e.Suggestion = "pick a device that offers to be an exit node (exit_node_option in `linker tailscale status`)"
			return reason(e, api.ReasonTailscaleNotExitNode, "peer", pe.Peer)
		}
		return reason(e, api.ReasonTailscalePeerUnknown, "peer", pe.Peer)
	case errors.Is(err, core.ErrNotRunning), errors.Is(err, core.ErrNoTailnet):
		return actFirst(reason(errorf(api.CodeUnavailable, "turn Linker on (`linker core start`)", "the tailnet is not running: %v", err), api.ReasonTailscaleNotRunning))
	case errors.Is(err, core.ErrTailnetUnsupported):
		return actFirst(reason(errorf(api.CodeUnsupported, "update the Linker Helper (the app offers to), or use normal mode", "%v", err), api.ReasonTailscaleUnsupported))
	}
	return errorf(api.CodeUnavailable, "", "tailnet: %v", err)
}

// notConfigured is the error for a tailnet operation without a tailscale
// block in the profile.
func tailnetNotConfigured() *api.Error {
	return actFirst(reason(errorf(api.CodeInvalid, "add a tailscale block to the profile (docs/profile.md, Tailnet)", "no tailnet is set up"), api.ReasonTailscaleNotConfigured))
}

// Tailscale is GET /v1/tailscale.
func (s *Service) Tailscale(ctx context.Context) api.TailscaleStatus {
	s.mu.Lock()
	p := s.prof
	out := api.TailscaleStatus{Configured: p.Tailscale != nil, ProfileRevision: s.rev}
	if p.Tailscale == nil {
		s.mu.Unlock()
		return out
	}
	t := p.Tailscale
	out.Policy = t.PolicyName()
	out.Config = cloneTailscale(t)
	out.ProfileRevision = s.rev
	out.ExitNodeWant, out.ExitNodeFrom = s.tailnetWant(p)
	out.ExitNodeError, out.ExitNodeErrorCode = s.tn.exitErr, s.tn.exitCode
	out.KeySaved = s.tn.key != ""
	out.Joined = tailnetJoined(s.tailnetStateDir(out.Policy))
	out.TaildropDir = s.tailnetTaildropDir(t)
	if e := s.tsync.dropError(); e != nil {
		out.TaildropError, out.TaildropErrorCode = e.Message, e.ReasonCode
	}
	running := s.core.Running()
	s.mu.Unlock()
	out.ExternalClient = externalTailnet()
	tc, ok := s.tailnetCore()
	if !running || !ok {
		return out
	}
	st, err := tc.TailnetStatus(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Running = true
	out.State, out.AuthURL, out.Tailnet, out.MagicDNSSuffix = st.State, st.AuthURL, st.Tailnet, st.MagicDNSSuffix
	out.Self, out.Peers, out.ExitNode = st.Self, st.Peers, st.ExitNode
	return out
}

// TailscaleLogin is POST /v1/tailscale/login: with a key, save it and
// restart the tailnet with it; without, return the login page.
func (s *Service) TailscaleLogin(ctx context.Context, req api.TailscaleLogin) (api.TailscaleLoginResult, error) {
	s.mu.Lock()
	t := s.prof.Tailscale
	running := s.core.Running()
	rev := s.rev
	s.mu.Unlock()
	if t == nil {
		return api.TailscaleLoginResult{}, tailnetNotConfigured()
	}
	if s.mobile() {
		return api.TailscaleLoginResult{}, errorf(api.CodeUnsupported, "", "the tailnet runs on desktops only")
	}
	req.AuthKey = strings.TrimSpace(req.AuthKey)
	if req.AuthKey != "" && !t.Ephemeral && tailnetJoined(s.tailnetStateDir(t.PolicyName())) {
		// The tailnet uses a key only to create a node: with one already
		// here, the key would be saved and never used.
		return api.TailscaleLoginResult{}, actFirst(errorf(api.CodeInvalid,
			"log out first (`linker tailscale logout`), then log in with the key; or log in again without a key, at the login page",
			"this computer already has a node in the tailnet, so a login key is not used"))
	}
	m := sum(api.SumTailscaleLogin, "logging in to the tailnet")
	if req.DryRun {
		ch := m.change(api.Change{DryRun: true, Revision: rev, Changed: true})
		return api.TailscaleLoginResult{Change: ch}, nil
	}
	name := t.PolicyName()
	if req.AuthKey != "" {
		// Outside s.mu: the keychain tool can be slow.
		if err := s.secretsStore().Set(tailnetSecretName(name), req.AuthKey); err != nil {
			return api.TailscaleLoginResult{}, errorf(api.CodeInternal, "", "save the login key: %v", err)
		}
		s.mu.Lock()
		s.tn.key, s.tn.keyLoaded = req.AuthKey, true
		s.rememberSecretLocked(req.AuthKey)
		s.tn.state, s.tn.loginAt = "", ""
		var err error
		if running && s.core.Running() {
			// The key is part of the config: start the tailnet again with it.
			err = s.reloadLocked("tailnet login", true)
		}
		s.mu.Unlock()
		if err != nil {
			return api.TailscaleLoginResult{}, err
		}
	}
	ch := m.change(api.Change{Applied: true, Revision: rev, Changed: true})
	out := api.TailscaleLoginResult{Change: ch}
	tc, ok := s.tailnetCore()
	if !running || !ok {
		if req.AuthKey == "" {
			return out, tailnetAPIError(core.ErrNotRunning)
		}
		out.State = "Stopped" // the key is used when Linker starts
		return out, nil
	}
	// Wait a little for the outcome: logged in, or a page to log in at.
	deadline := time.Now().Add(15 * time.Second)
	for {
		st, err := tc.TailnetStatus(ctx)
		if err != nil {
			return out, tailnetAPIError(err)
		}
		out.State, out.AuthURL = st.State, st.AuthURL
		if st.State == core.TailnetRunning || st.AuthURL != "" || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return out, nil
		case <-time.After(300 * time.Millisecond):
		}
	}
	s.kickTailnet()
	return out, nil
}

// TailscaleLogout is POST /v1/tailscale/logout: log the node out, then
// stop, delete its identity and saved key, and start again, waiting for a
// new login. (The tailnet restarts its own backend on logout, so the
// state is deleted only once the core is stopped.)
func (s *Service) TailscaleLogout(ctx context.Context, req api.TailscaleLogout) (api.Change, error) {
	s.mu.Lock()
	t := s.prof.Tailscale
	running := s.core.Running()
	rev := s.rev
	s.mu.Unlock()
	if t == nil {
		return api.Change{}, tailnetNotConfigured()
	}
	m := sum(api.SumTailscaleLogout, "this computer left the tailnet")
	name := t.PolicyName()
	state := s.tailnetStateDir(name)
	if req.DryRun {
		return m.change(api.Change{DryRun: true, Revision: rev, Changed: tailnetJoined(state)}), nil
	}
	var warnings []string
	if tc, ok := s.tailnetCore(); running && ok {
		lctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		if err := tc.TailnetLogout(lctx); err != nil {
			// Still forget the identity here: the control server drops an
			// unused node in time, or it can be removed there.
			warnings = append(warnings, "the control server was not told (remove the device there if it stays listed): "+err.Error())
		}
		cancel()
	}
	if err := s.secretsStore().Delete(tailnetSecretName(name)); err != nil {
		warnings = append(warnings, "saved login key: "+err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tn.key, s.tn.state, s.tn.loginAt, s.tn.exitErr, s.tn.exitCode = "", "", "", "", ""
	wasRunning := s.core.Running()
	if wasRunning {
		s.captureSelection()
		if err := s.core.Stop(); err != nil {
			return api.Change{}, errorf(api.CodeInternal, "", "stop: %v", err)
		}
	}
	if err := os.RemoveAll(state); err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "delete the tailnet identity: %v", err)
	}
	ch := m.change(api.Change{Applied: true, Revision: rev, Changed: true, Warnings: warnings})
	s.event("tailscale", "logged out of the tailnet; its identity on this computer was deleted")
	if wasRunning {
		if err := s.reloadLocked("tailnet logout", false); err != nil {
			return ch, errorf(api.CodeUnavailable, "run `linker core start`", "logged out, but Linker did not start again: %v", err)
		}
		ch.Reloaded = true
	}
	return ch, nil
}

// cloneTailscale copies a tailscale block, lists included.
func cloneTailscale(t *profile.Tailscale) *profile.Tailscale {
	if t == nil {
		return nil
	}
	c := *t
	c.AdvertiseRoutes = slices.Clone(t.AdvertiseRoutes)
	c.AdvertiseTags = slices.Clone(t.AdvertiseTags)
	c.AllowLocalPorts = slices.Clone(t.AllowLocalPorts)
	return &c
}

// SetTailscale is PUT /v1/tailscale: replace the profile's tailscale block
// with Config, or remove it with Off (the node's identity and a saved key
// stay until a logout). The name of an existing block cannot change here:
// the identity folder and every rule naming it follow the name.
func (s *Service) SetTailscale(req api.TailscaleSet) (api.Change, error) {
	if (req.Config == nil) == !req.Off {
		return api.Change{}, errorf(api.CodeBadRequest, "send config (the whole block) or off: true, exactly one of them", "nothing to change")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.ProfileRevision != "" && req.ProfileRevision != s.rev {
		return api.Change{}, reason(actFirst(errorf(api.CodeConflict, "read the tailnet again and reapply your edit", "profile changed: revision is %s, you sent %s", s.rev, req.ProfileRevision)), api.ReasonProfileConflict)
	}
	p := s.prof.Clone()
	var m summary
	if req.Off {
		if p.Tailscale == nil && req.PreserveExternal == nil {
			return api.Change{}, tailnetNotConfigured()
		}
		p.Tailscale = nil
		m = sum(api.SumTailscaleOff, "removed the built-in tailnet from the profile; this computer's node identity stays until you log out")
	} else {
		if cur := p.Tailscale; cur != nil && req.Config.PolicyName() != cur.PolicyName() {
			return api.Change{}, errorf(api.CodeInvalid, "rename it in the profile: another name is another node, and rules naming the old one would stop matching", "the tailnet's name cannot be changed here")
		}
		p.Tailscale = cloneTailscale(req.Config)
		m = sum(api.SumTailscaleSettings, "saved the tailnet's settings")
	}
	if req.PreserveExternal != nil {
		p.TUNPreserveTailscale = *req.PreserveExternal
		if !req.Off {
			var warnings []string
			if err := tailnetExternalCheck(p, p.TUN, &warnings); err != nil {
				return api.Change{}, err
			}
		}
	}
	return s.apply(p, req.DryRun, m)
}

// SetTailscaleExitNode is PUT /v1/tailscale/exit-node: a live choice,
// kept with the select groups' (so backups and network policies carry
// it), and kept on the tailnet after every start.
// tailnetCallTimeout bounds a call to the core's tailnet made while
// holding s.mu. A variable for tests.
var tailnetCallTimeout = 10 * time.Second

func (s *Service) SetTailscaleExitNode(ctx context.Context, req api.TailscaleExitNode) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.prof.Tailscale
	if t == nil {
		return api.Change{}, tailnetNotConfigured()
	}
	name := t.PolicyName()
	peer := strings.TrimSpace(req.Peer)
	if peer != "" && t.AdvertiseExitNode {
		e := errorf(api.CodeInvalid, "turn off tailscale.advertise_exit_node first", "this computer offers to be an exit node, so it cannot use one")
		e.ReasonCode = api.ReasonTailscaleExitConflict
		return api.Change{}, actFirst(e)
	}
	prev, _ := s.tailnetWant(s.prof)
	m := sum(api.SumTailscaleExitNode, "the tailnet exits through %s", "peer", peer)
	if peer == "" {
		m = sum(api.SumTailscaleExitNodeOff, "the tailnet uses no exit node")
	}
	tc, ok := s.tailnetCore()
	running := ok && s.core.Running()
	// s.mu is held: a core that just started (or a stuck Helper) must not
	// hold up every other call.
	ctx, cancel := context.WithTimeout(ctx, tailnetCallTimeout)
	defer cancel()
	if running {
		// Check the name against the tailnet now, also for a dry run.
		if st, err := tc.TailnetStatus(ctx); err == nil && st.State == core.TailnetRunning && peer != "" {
			p, err := core.FindPeer(st.Peers, peer)
			if err != nil {
				return api.Change{}, tailnetAPIError(err)
			}
			if !p.ExitNodeOption {
				return api.Change{}, tailnetAPIError(&core.PeerError{Peer: peer, Code: "not_exit_node"})
			}
		}
	}
	if req.DryRun {
		return m.change(api.Change{DryRun: true, Revision: s.rev, Changed: prev != peer}), nil
	}
	if running {
		if err := tc.TailnetSetExitNode(ctx, peer); err != nil && !errors.Is(err, core.ErrNoTailnet) {
			var pe *core.PeerError
			if errors.As(err, &pe) || !strings.Contains(err.Error(), "not ready") {
				return api.Change{}, tailnetAPIError(err)
			}
			// Not logged in yet: the choice is applied once it is.
		}
	}
	if _, ok := s.netOv.sel[name]; ok {
		// Chosen by hand: it wins over the network policy until the
		// network changes, as for groups.
		sel := make(map[string]string, len(s.netOv.sel))
		for k, v := range s.netOv.sel {
			if k != name {
				sel[k] = v
			}
		}
		s.netOv.sel = sel
	}
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	s.st.Selected[name] = peer
	s.tn.exitErr, s.tn.exitCode = "", ""
	s.saveState()
	if peer == "" {
		s.event("tailscale", "the tailnet uses no exit node (chosen by hand)")
	} else {
		s.event("tailscale", "the tailnet exits through %s (chosen by hand)", peer)
	}
	s.kickTailnet()
	return m.change(api.Change{Applied: true, Revision: s.rev, Changed: prev != peer}), nil
}

func (s *Service) kickTailnet() {
	s.tn.kickOnce.Do(func() { s.tn.kick = make(chan struct{}, 1) })
	select {
	case s.tn.kick <- struct{}{}:
	default:
	}
}

// TailnetLoop keeps the running tailnet as Linker wants it: on the exit
// node chosen (also after a restart, a login or a network change), the
// login key deleted once used, and people told when a login is needed or
// a file arrives.
func (s *Service) TailnetLoop(ctx context.Context) {
	s.tn.kickOnce.Do(func() { s.tn.kick = make(chan struct{}, 1) })
	s.loadTailnetKey()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.tn.kick:
		}
		s.reconcileTailnet(ctx)
	}
}

func (s *Service) reconcileTailnet(ctx context.Context) {
	s.mu.Lock()
	p := s.prof
	running := s.core.Running()
	if p.Tailscale == nil || !running {
		s.tn.state = ""
		s.mu.Unlock()
		return
	}
	name := p.TailnetPolicy()
	want, _ := s.tailnetWant(p)
	ephemeral := p.Tailscale.Ephemeral
	key := s.tn.key
	s.mu.Unlock()
	tc, ok := s.tailnetCore()
	if !ok {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	st, err := tc.TailnetStatus(cctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	prevState := s.tn.state
	s.tn.state = st.State
	if st.MagicDNSSuffix != "" {
		s.tn.suffix = st.MagicDNSSuffix
	}
	if st.State == core.TailnetNeedsLogin && st.AuthURL != "" && s.tn.loginAt != st.AuthURL {
		s.tn.loginAt = st.AuthURL
		s.eventCode("tailscale", note(api.EvTailnetLogin, "the tailnet waits for a login: open the login page (linker tailscale status) or log in with a key"))
	}
	if st.State == core.TailnetRunning && prevState != core.TailnetRunning {
		s.tn.loginAt = ""
		s.event("tailscale", "the tailnet is up as %s", selfName(st))
	}
	s.mu.Unlock()
	helper := s.helperRemote()
	_, separate := helper.(helperState)
	if separate {
		// Enhanced mode: move what arrived, and take the identity back
		// when it may have changed (a login, a logout) or now and then.
		s.tsync.sync(cctx, helper, st.State != prevState)
		s.announceMoved()
	}
	if st.State != core.TailnetRunning {
		return
	}
	// The key did its work: the identity is saved now.
	if key != "" && !ephemeral && tailnetJoined(s.tailnetStateDir(name)) {
		if err := s.secretsStore().Delete(tailnetSecretName(name)); err == nil {
			s.mu.Lock()
			if s.tn.key == key {
				s.tn.key = ""
			}
			s.mu.Unlock()
		}
	}
	s.reconcileExitNode(cctx, tc, st, want)
	if !separate {
		s.announceTaildrop(cctx, st)
	}
}

// announceMoved tells people about files moved out of the Linker Helper.
func (s *Service) announceMoved() {
	files := s.tsync.drain()
	if len(files) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range files {
		sender := f.Sender
		if sender == "" {
			sender = "a tailnet device"
		}
		s.eventCode("taildrop", note(api.EvTaildropReceived, fmt.Sprintf("%s sent %s over the tailnet", sender, f.Name), "name", f.Name, "sender", sender))
	}
}

func selfName(st core.TailnetStatus) string {
	if st.Self == nil {
		return "this computer"
	}
	n := st.Self.DNSName
	if len(st.Self.IPs) > 0 {
		n += " (" + st.Self.IPs[0] + ")"
	}
	return n
}

// reconcileExitNode puts the tailnet on want ("" for none) if it is not.
// A peer that cannot be used now (offline, unknown) is said once and
// tried again on later rounds.
func (s *Service) reconcileExitNode(ctx context.Context, tc core.Tailnet, st core.TailnetStatus, want string) {
	cur := ""
	if st.ExitNode != nil {
		cur = st.ExitNode.ID
	}
	target := ""
	var problem error
	if want != "" {
		p, err := core.FindPeer(st.Peers, want)
		switch {
		case err != nil:
			problem = err
		case !p.ExitNodeOption:
			problem = &core.PeerError{Peer: want, Code: "not_exit_node"}
		default:
			target = p.ID
		}
	}
	if problem == nil && target != cur {
		if err := tc.TailnetSetExitNode(ctx, want); err != nil {
			problem = err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if problem == nil {
		if s.tn.exitErr != "" {
			s.event("tailscale", "the tailnet exits through %s again", want)
		}
		s.tn.exitErr, s.tn.exitCode = "", ""
		return
	}
	e := tailnetAPIError(problem)
	if s.tn.exitErr != e.Message {
		s.event("tailscale", "exit node %s cannot be used now: %s", want, e.Message)
	}
	s.tn.exitErr, s.tn.exitCode = e.Message, e.ReasonCode
}

// announceTaildrop tells people about files that arrived since the last
// round (a core in this process writes them straight to the folder).
func (s *Service) announceTaildrop(ctx context.Context, st core.TailnetStatus) {
	td, ok := s.core.(core.Taildrop)
	if !ok {
		return
	}
	s.mu.Lock()
	same := s.tn.files != nil && st.WaitingFiles == s.tn.filesN
	s.mu.Unlock()
	if same {
		return
	}
	in, err := td.TaildropInbox(ctx)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	first := s.tn.files == nil
	seen := map[string]bool{}
	for _, f := range in.Files {
		seen[f.Name] = true
		if !first && !s.tn.files[f.Name] {
			sender := f.Sender
			if sender == "" {
				sender = "a tailnet device"
			}
			s.eventCode("taildrop", note(api.EvTaildropReceived, fmt.Sprintf("%s sent %s over the tailnet", sender, f.Name), "name", f.Name, "sender", sender))
		}
	}
	s.tn.files, s.tn.filesN = seen, st.WaitingFiles
}

// Taildrop is GET /v1/taildrop.
func (s *Service) Taildrop(ctx context.Context) (api.TaildropList, error) {
	td, dir, err := s.taildrop()
	if err != nil {
		return api.TaildropList{}, err
	}
	in, err := td.TaildropInbox(ctx)
	if err != nil {
		return api.TaildropList{}, tailnetAPIError(err)
	}
	if s.tsync.helperRuns() {
		// Enhanced mode: the files are where the daemon moved them.
		in.Files = listTaildropDir(dir, s.tsync.sender)
	}
	return api.TaildropList{Dir: dir, TaildropInbox: in}, nil
}

func (s *Service) taildrop() (core.Taildrop, string, error) {
	s.mu.Lock()
	t := s.prof.Tailscale
	running := s.core.Running()
	s.mu.Unlock()
	if t == nil {
		return nil, "", tailnetNotConfigured()
	}
	td, ok := s.core.(core.Taildrop)
	if !ok {
		return nil, "", tailnetAPIError(core.ErrTailnetUnsupported)
	}
	if !running {
		return nil, "", tailnetAPIError(core.ErrNotRunning)
	}
	return td, s.tailnetTaildropDir(t), nil
}

// TaildropSend sends size bytes of r as name to peer (a device of the
// same Tailscale user).
func (s *Service) TaildropSend(ctx context.Context, peer, name string, size int64, r io.Reader, dry bool) (api.Change, error) {
	td, _, err := s.taildrop()
	if err != nil {
		return api.Change{}, err
	}
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		return api.Change{}, errorf(api.CodeInvalid, "", "the file needs a name")
	}
	tc, _ := s.tailnetCore()
	st, err := tc.TailnetStatus(ctx)
	if err != nil {
		return api.Change{}, tailnetAPIError(err)
	}
	if st.State != core.TailnetRunning {
		return api.Change{}, actFirst(reason(errorf(api.CodeUnavailable, "log in first (`linker tailscale login`)", "the tailnet is %s", st.State), api.ReasonTailscaleNeedsLogin))
	}
	p, err := core.FindPeer(st.Peers, peer)
	if err != nil {
		return api.Change{}, tailnetAPIError(err)
	}
	m := sum(api.SumTaildropSent, "sent %s to %s", "name", name, "peer", peer)
	if !p.Online {
		// The control server's online flag is a hint, not a verdict: a peer
		// that polls on a long interval, or a coordination server with a
		// short window, reports a live device as offline. Like
		// `tailscale file cp`, try anyway and say so; a real failure is
		// reported below as it always was.
		m = m.warn(fmt.Sprintf("%s is reportedly offline; trying anyway", peer))
	}
	if dry {
		return m.change(api.Change{DryRun: true, Changed: true}), nil
	}
	if err := td.TaildropSend(ctx, p.ID, name, size, r, nil); err != nil {
		return api.Change{}, errorf(api.CodeUnavailable, "the device must belong to the same Tailscale user and accept files", "send %s: %v", name, err)
	}
	s.event("taildrop", "sent %s (%d bytes) to %s", name, size, peer)
	return m.change(api.Change{Applied: true, Changed: true}), nil
}

// TaildropDelete deletes a received file.
func (s *Service) TaildropDelete(ctx context.Context, req api.TaildropFileRequest) (api.Change, error) {
	td, dir, err := s.taildrop()
	if err != nil {
		return api.Change{}, err
	}
	in, err := td.TaildropInbox(ctx)
	if err != nil {
		return api.Change{}, tailnetAPIError(err)
	}
	moved := s.tsync.helperRuns()
	if moved {
		in.Files = listTaildropDir(dir, s.tsync.sender)
	}
	if !slices.ContainsFunc(in.Files, func(f core.TaildropFile) bool { return f.Name == req.Name }) {
		return api.Change{}, reason(errorf(api.CodeNotFound, "`linker taildrop list` lists the files", "no received file %q", req.Name), api.ReasonTaildropNotFound, "name", req.Name)
	}
	m := sum(api.SumTaildropDeleted, "deleted %s", "name", req.Name)
	if req.DryRun {
		return m.change(api.Change{DryRun: true, Changed: true}), nil
	}
	if moved {
		// Listed above, so a plain name in the folder.
		err = os.Remove(filepath.Join(dir, filepath.Base(req.Name)))
	} else {
		err = td.TaildropDelete(req.Name)
	}
	if err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "delete %s: %v", req.Name, err)
	}
	return m.change(api.Change{Applied: true, Changed: true}), nil
}

// TaildropCancel stops receiving a file.
func (s *Service) TaildropCancel(ctx context.Context, req api.TaildropFileRequest) (api.Change, error) {
	td, _, err := s.taildrop()
	if err != nil {
		return api.Change{}, err
	}
	in, err := td.TaildropInbox(ctx)
	if err != nil {
		return api.Change{}, tailnetAPIError(err)
	}
	if !slices.ContainsFunc(in.Receiving, func(f core.TaildropReceiving) bool {
		return f.Name == req.Name && (req.Sender == "" || f.SenderID == req.Sender)
	}) {
		return api.Change{}, reason(errorf(api.CodeNotFound, "`linker taildrop list` lists the files being received", "no file %q being received", req.Name), api.ReasonTaildropNotFound, "name", req.Name)
	}
	m := sum(api.SumTaildropCancelled, "stopped receiving %s", "name", req.Name)
	if req.DryRun {
		return m.change(api.Change{DryRun: true, Changed: true}), nil
	}
	sender := req.Sender
	if sender == "" {
		for _, f := range in.Receiving {
			if f.Name == req.Name {
				sender = f.SenderID
				break
			}
		}
	}
	if err := td.TaildropCancel(sender, req.Name); err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "cancel %s: %v", req.Name, err)
	}
	return m.change(api.Change{Applied: true, Changed: true}), nil
}

// diagTailnet is the tailnet in a diagnostics report: counts and states.
func (s *Service) diagTailnet(clean func(string) string) *api.DiagTailnet {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st := s.Tailscale(ctx)
	if !st.Configured {
		return nil
	}
	s.mu.Lock()
	t := s.prof.Tailscale
	d := &api.DiagTailnet{Control: "tailscale", State: st.State, Joined: st.Joined, KeySaved: st.KeySaved,
		Peers: len(st.Peers), ExitNode: st.ExitNodeWant != "", ExitNodeFrom: st.ExitNodeFrom, ExitNodeInUse: st.ExitNode != nil,
		ExitNodeErrorCode: st.ExitNodeErrorCode, ExternalClient: st.ExternalClient != ""}
	if t != nil {
		if t.ControlURL != "" {
			d.Control = "custom"
		}
		d.AcceptRoutes, d.AdvertiseRoutes, d.AdvertiseExitNode, d.AllowLocalPorts = t.AcceptRoutes, len(t.AdvertiseRoutes), t.AdvertiseExitNode, len(t.AllowLocalPorts)
	}
	s.mu.Unlock()
	for _, p := range st.Peers {
		if p.Online {
			d.PeersOnline++
		}
	}
	if st.Error != "" {
		d.Error = clean(st.Error)
	}
	return d
}

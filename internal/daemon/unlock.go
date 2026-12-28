package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/unlock"
)

// DefaultUnlockListURL is where `linker unlock update` gets the list of
// services by default: this repository's own list on main.
const DefaultUnlockListURL = "https://raw.githubusercontent.com/chenhg5/linker/main/internal/unlock/targets.yaml"

// maxUnlockLines is how many lines one check may cover.
const maxUnlockLines = 100

// unlockRunLimit is how long one check may run in all: what it has not
// checked by then is canceled (and not kept).
const unlockRunLimit = 10 * time.Minute

// unlockState is the service checks' state (unlock.go).
type unlockState struct {
	mu   sync.Mutex // guards list, raw and cancel
	list *unlock.List
	raw  []byte // the list's text, to tell whether an update changes it
	// cache holds the results and where the list in use came from.
	cache *unlock.Cache
	// running is held by the check under way: one at a time, so two runs
	// do not double the pace services see.
	running sync.Mutex
	// cancel stops the check under way (nil: none runs).
	cancel context.CancelFunc
	// engine paces the requests; tests set its clock. limit is the run
	// time limit (0: unlockRunLimit), shorter in tests.
	engine unlock.Engine
	limit  time.Duration
}

func (s *Service) unlockListPath() string { return filepath.Join(s.home, "unlock-targets.yaml") }

// loadUnlock reads the cache and the list in use: the downloaded one when
// it is there and passes the loader, else the built-in one.
func (s *Service) loadUnlock() {
	u := &s.unlock
	u.cache = unlock.OpenCache(filepath.Join(s.home, "unlock.json"))
	u.list, _ = unlock.Builtin()
	u.raw = unlock.BuiltinYAML()
	if u.cache.Source() == nil {
		return
	}
	if b, err := os.ReadFile(s.unlockListPath()); err == nil {
		if l, err := unlock.Parse(b); err == nil {
			u.list, u.raw = l, b
			return
		}
	}
	u.cache.SetSource(nil) // missing or unreadable: the built-in list is in use
}

// unlockList is the list in use and what to say about it.
func (s *Service) unlockList() (*unlock.List, []byte, api.UnlockList) {
	u := &s.unlock
	u.mu.Lock()
	defer u.mu.Unlock()
	info := api.UnlockList{Source: "builtin"}
	if src := u.cache.Source(); src != nil {
		info = api.UnlockList{Source: listAddress(src.URL), Updated: src.Updated}
	}
	return u.list, u.raw, info
}

// listAddress shows where a list came from: Linker's own address as it
// is, any other down to its host (a path or query may hold a token).
func listAddress(u string) string {
	if u == DefaultUnlockListURL {
		return u
	}
	return MaskURL(u)
}

func (s *Service) unlockSupported() error {
	if s.mobile() {
		return errorf(api.CodeUnsupported, "check services in Linker on a computer", "service checks are not available in the phone app")
	}
	return nil
}

// Unlock is GET /v1/unlock: the services, the list in use, the cached
// results by line (without lines that are gone or now go elsewhere) and
// whether a check runs.
func (s *Service) Unlock() (api.UnlockState, error) {
	if err := s.unlockSupported(); err != nil {
		return api.UnlockState{}, err
	}
	if _, fps, err := s.unlockLines(api.UnlockCheckRequest{}); err == nil && s.unlock.cache.Sync(fps) {
		_ = s.unlock.cache.Save(nil)
	}
	l, _, info := s.unlockList()
	s.unlock.mu.Lock()
	running := s.unlock.cancel != nil
	s.unlock.mu.Unlock()
	return api.UnlockState{Targets: l.Info(), List: info, Results: s.unlock.cache.Results(), Running: running}, nil
}

// stopUnlockRun stops a running service check, if any. Callers may hold
// s.mu: unlock.mu is never held while taking s.mu.
func (s *Service) stopUnlockRun() {
	s.unlock.mu.Lock()
	defer s.unlock.mu.Unlock()
	if s.unlock.cancel != nil {
		s.unlock.cancel()
	}
}

// CancelUnlock is POST /v1/unlock/cancel: it stops the check under way.
// What it has not checked yet is canceled and not kept.
func (s *Service) CancelUnlock() (api.UnlockCancel, error) {
	if err := s.unlockSupported(); err != nil {
		return api.UnlockCancel{}, err
	}
	s.unlock.mu.Lock()
	defer s.unlock.mu.Unlock()
	if s.unlock.cancel == nil {
		return api.UnlockCancel{}, nil
	}
	s.unlock.cancel()
	return api.UnlockCancel{Canceled: true}, nil
}

// CheckUnlock is POST /v1/unlock/check: it asks each chosen service
// through each chosen line whether it works there (design section 5 for
// the pacing and reuse), and returns those lines' results. The check
// runs on its own, within unlockRunLimit: if the caller goes away it
// goes on and keeps its results (GET /v1/unlock reads them);
// CancelUnlock stops it. A dry run says what would be asked and what
// comes from the cache, asking nothing.
func (s *Service) CheckUnlock(ctx context.Context, req api.UnlockCheckRequest) (api.UnlockCheck, error) {
	var out api.UnlockCheck
	if err := s.unlockSupported(); err != nil {
		return out, err
	}
	p, ok := s.core.(core.Prober)
	if !ok {
		return out, errorf(api.CodeUnsupported, "", "this core cannot check services")
	}
	if !s.core.Running() {
		return out, actFirst(errorf(api.CodeUnavailable, "turn Linker on first", "Linker is off"))
	}
	l, _, _ := s.unlockList()
	var targets []*unlock.Target
	for _, id := range req.Targets {
		t := l.Target(id)
		if t == nil {
			return out, errorf(api.CodeNotFound, "`linker unlock list` shows the services", "no service %q", id)
		}
		if !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		targets = l.Targets
	}
	lines, fps, err := s.unlockLines(req)
	if err != nil {
		return out, err
	}
	if len(lines) > maxUnlockLines {
		return out, actFirst(errorf(api.CodeInvalid, fmt.Sprintf("check at most %d at a time: pick --node or a --group", maxUnlockLines),
			"%d lines is more than one check covers (%d)", len(lines), maxUnlockLines))
	}
	if !req.DryRun && !s.unlock.running.TryLock() {
		return out, errorf(api.CodeUnavailable, "wait for it to finish (or `linker unlock cancel`), then try again", "a service check is already running")
	}

	cache := s.unlock.cache
	if cache.Sync(fps) && req.DryRun {
		_ = cache.Save(nil)
	}
	now := s.now()
	var checks []unlock.Check
	for _, line := range lines {
		for _, t := range targets {
			r, ok := cache.Get(line, t.ID)
			if !unlock.Due(r, ok, now, req.Force) {
				out.Skipped = appendTo(out.Skipped, line, t.ID)
				continue
			}
			checks = append(checks, unlock.Check{Line: line, Target: t})
		}
	}
	if req.DryRun {
		out.DryRun = true
		for _, c := range checks {
			out.Pending = appendTo(out.Pending, c.Line, c.Target.ID)
		}
		out.Results = unlockResults(cache, lines, targets)
		return out, nil
	}

	e := s.unlock.engine
	e.Prober = p
	limit := s.unlock.limit
	if limit <= 0 {
		limit = unlockRunLimit
	}
	// The run outlives the request but not the daemon: it is tracked
	// background work, so Shutdown stops it and waits for it before
	// returning, and nothing is written into the home folder afterwards.
	runCtx, cancel := context.WithTimeout(context.Background(), limit)
	s.unlock.mu.Lock()
	s.unlock.cancel = cancel
	s.unlock.mu.Unlock()
	done := make(chan api.UnlockCheck, 1)
	s.goBackground(runCtx, func(bctx context.Context) {
		res := out
		var failures unlockFailures
		res.RateLimited = e.Run(bctx, checks, func(c unlock.Check, r api.UnlockResult) {
			// Once the run is stopped (cancel, its time limit, Shutdown,
			// the core stopping), an answer that comes back is not about
			// the service: keep nothing from it.
			if r.Error == api.UnlockCanceled || bctx.Err() != nil {
				return
			}
			r.CheckedAt = s.now().UTC() // the service's clock (the engine paces on its own)
			cache.Put(c.Line, c.Target.ID, r)
			failures.add(r)
		})
		failures.log(len(checks))
		res.Checked = len(checks)
		cache.Sync(fps)
		_ = cache.Save(nil)
		res.Results = unlockResults(cache, lines, targets)
		res.Canceled = bctx.Err() != nil
		// Done before the answer goes out, so a caller that has it can
		// start the next check at once.
		s.unlock.mu.Lock()
		s.unlock.cancel = nil
		s.unlock.mu.Unlock()
		cancel()
		s.unlock.running.Unlock()
		done <- res
	})
	select {
	case res := <-done:
		return res, nil
	case <-ctx.Done():
		return out, errorf(api.CodeUnavailable, "the check goes on: `linker unlock list` shows the results kept so far", "the request ended before the check did")
	}
}

// unlockFailures counts a run's failed checks by kind and cause, for one
// log line: words from api.Unlock* only, never a line, an address or an
// error's text.
type unlockFailures struct {
	mu     sync.Mutex
	counts map[string]int
	total  int
}

func (f *unlockFailures) add(r api.UnlockResult) {
	if r.Status != api.UnlockError {
		return
	}
	k := r.Error
	if r.Cause != "" {
		k += "/" + r.Cause
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.counts == nil {
		f.counts = map[string]int{}
	}
	f.counts[k]++
	f.total++
}

// log writes the counts ("service check: 3 of 12 failed: failed/tls 2,
// timeout 1"); nothing when every check got an answer. Linker's own log
// reads a line with "failed" in it as a warning.
func (f *unlockFailures) log(checked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.total == 0 {
		return
	}
	keys := make([]string, 0, len(f.counts))
	for k := range f.counts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, f.counts[k])
	}
	log.Printf("linkerd: service check: %d of %d failed: %s", f.total, checked, strings.Join(parts, ", "))
}

func appendTo(m map[string][]string, k, v string) map[string][]string {
	if m == nil {
		m = map[string][]string{}
	}
	m[k] = append(m[k], v)
	return m
}

// unlockResults are the cached results of lines and services.
func unlockResults(cache *unlock.Cache, lines []string, targets []*unlock.Target) map[string]map[string]api.UnlockResult {
	out := map[string]map[string]api.UnlockResult{}
	for _, line := range lines {
		for _, t := range targets {
			if r, ok := cache.Get(line, t.ID); ok {
				if out[line] == nil {
					out[line] = map[string]api.UnlockResult{}
				}
				out[line][t.ID] = r
			}
		}
	}
	return out
}

// unlockLines are the lines a check covers: the named nodes, a group's
// members (nested groups followed, DIRECT and REJECT left out), or every
// line; and the fingerprint (unlock.Fingerprint) of every line that
// exists, by name. Only nodes are lines: DIRECT is never checked.
func (s *Service) unlockLines(req api.UnlockCheckRequest) ([]string, map[string]string, error) {
	if len(req.Nodes) > 0 && req.Group != "" {
		return nil, nil, errorf(api.CodeBadRequest, "pass nodes or a group, not both", "both nodes and a group given")
	}
	s.mu.Lock()
	r, err := s.resolve(s.prof)
	s.mu.Unlock()
	if err != nil {
		return nil, nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	fps := map[string]string{}
	var every []string
	for _, n := range r.Nodes {
		fps[n.Name] = unlock.Fingerprint(n.Type, n.Server, n.Port, r.Chains[n.Name])
		every = append(every, n.Name)
	}
	exists := func(n string) bool { _, ok := fps[n]; return ok }
	switch {
	case len(req.Nodes) > 0:
		var out []string
		for _, n := range req.Nodes {
			if !exists(n) {
				return nil, nil, errorf(api.CodeNotFound, "`linker node list` shows the lines", "no line %q", n)
			}
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		return out, fps, nil
	case req.Group != "":
		groups := map[string][]string{}
		for _, g := range r.Groups {
			groups[g.Name] = g.Members
		}
		if _, ok := groups[req.Group]; !ok {
			return nil, nil, errorf(api.CodeNotFound, "`linker group list` shows the groups", "no group %q", req.Group)
		}
		var out []string
		seen := map[string]bool{}
		var walk func(string)
		walk = func(g string) {
			if seen[g] {
				return
			}
			seen[g] = true
			for _, m := range groups[g] {
				switch {
				case exists(m) && !slices.Contains(out, m):
					out = append(out, m)
				case groups[m] != nil:
					walk(m)
				}
			}
		}
		walk(req.Group)
		return out, fps, nil
	}
	return every, fps, nil
}

// UpdateUnlockList is POST /v1/unlock/update: download a list of
// services and switch to it, unless the loader refuses it (the list in
// use stays then, and the error says why).
func (s *Service) UpdateUnlockList(ctx context.Context, req api.UnlockUpdateRequest) (api.UnlockUpdate, error) {
	var out api.UnlockUpdate
	if err := s.unlockSupported(); err != nil {
		return out, err
	}
	raw := req.URL
	if raw == "" {
		raw = DefaultUnlockListURL
		if src := s.unlock.cache.Source(); src != nil {
			raw = src.URL
		}
	}
	if u, err := url.Parse(raw); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return out, errorf(api.CodeBadRequest, "the list's address starts with https://", "not an https address")
	}
	body, err := s.fetchUnlockList(ctx, raw)
	if errors.Is(err, errListTooBig) {
		return out, actFirst(errorf(api.CodeInvalid, "the list in use stays; fix the list or use another address", "the list was refused: %v", err))
	}
	if err != nil {
		return out, errorf(api.CodeUnavailable, "check the address, or try again later", "could not download the list: %s", subError(err, raw))
	}
	l, err := unlock.Parse(body)
	if err != nil {
		return out, actFirst(errorf(api.CodeInvalid, "the list in use stays; fix the list or use another address", "the list was refused: %v", err))
	}
	_, cur, _ := s.unlockList()
	out = api.UnlockUpdate{DryRun: req.DryRun, Changed: !bytes.Equal(cur, body), Targets: l.Info(),
		List: api.UnlockList{Source: listAddress(raw), Updated: s.now().UTC()}}
	if req.DryRun {
		return out, nil
	}
	u := &s.unlock
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := unlock.WriteFile(s.unlockListPath(), body); err != nil {
		return api.UnlockUpdate{}, errorf(api.CodeInternal, "", "could not save the list: %v", err)
	}
	u.list, u.raw = l, body
	u.cache.SetSource(&unlock.ListSource{URL: raw, Updated: out.List.Updated})
	_ = u.cache.Save(nil)
	return out, nil
}

var errListTooBig = fmt.Errorf("the list is larger than %d KB", unlock.MaxListBytes>>10)

// fetchUnlockList downloads a list as rule lists are: directly, then
// through Linker's own proxy; https only, redirects too, at most
// unlock.MaxListBytes.
func (s *Service) fetchUnlockList(ctx context.Context, raw string) ([]byte, error) {
	get := func(c *http.Client) ([]byte, error) {
		client := *c
		client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" {
				return errors.New("redirected to an address that is not https")
			}
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", subscriptionUA)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, httpStatusError{resp.StatusCode, resp.Status}
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, unlock.MaxListBytes+1))
		if err == nil && len(b) > unlock.MaxListBytes {
			return nil, errListTooBig
		}
		return b, err
	}
	body, err := get(s.http)
	if via := s.viaLinker(); err != nil && !errors.Is(err, errListTooBig) && via != nil {
		body, err = get(via)
	}
	return body, err
}

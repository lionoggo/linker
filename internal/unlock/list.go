// Package unlock checks whether services (Netflix, ChatGPT, ...) work
// through a line, and in which region: the list of services and how to
// read their answers (targets.yaml, or a downloaded copy), the strict
// loader that holds any list to what a check needs, the engine that runs
// the checks through a core.Prober without getting lines blocked, and the
// cache of results. Design: docs/design-service-unlock.md.
package unlock

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

//go:embed targets.yaml
var builtinYAML []byte

// Limits on what a list may make Linker do (design section 4).
const (
	Version        = 1
	MaxListBytes   = 256 << 10
	MaxTargets     = 30
	MaxSteps       = 8
	MaxRules       = 16 // per step
	MaxLookups     = 3  // region lookups per service
	MaxPattern     = 512
	MaxRepeat      = 100  // {n,m} bounds
	MaxProgram     = 120  // compiled instructions per expression (built-in ones: at most 42)
	MaxListProgram = 2000 // compiled instructions across a list (built-in: about 860)
	MaxRegionList  = 300
	MaxHeaderValue = 512
	MaxStatuses    = 16
)

// Results a rule may give: the statuses, and rate_limited ("slow down":
// the service is not asked again in this run).
const resultRateLimited = "rate_limited"

var (
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	regionRe = regexp.MustCompile(`^[A-Z]{2}$`)
)

// List is a list of services to check.
type List struct {
	Version int       `yaml:"version"`
	Targets []*Target `yaml:"targets"`
}

// Target is one service: steps tried in order, then region lookups when
// no rule found the region, then the region lists.
type Target struct {
	ID       string `yaml:"id"`
	Name     string `yaml:"name"`
	Category string `yaml:"category"` // streaming, ai or other
	Steps    []Step `yaml:"steps"`
	// Region lookups, tried in order when a step's rule gave no region.
	Region []Lookup `yaml:"region,omitempty"`
	// SupportedRegions: a region outside the list is blocked.
	// BlockedRegions: a region in the list is blocked. A service with
	// either and no region found is unknown. At most one of the two.
	SupportedRegions []string `yaml:"supported_regions,omitempty"`
	BlockedRegions   []string `yaml:"blocked_regions,omitempty"`
}

// Request is one request a check makes.
type Request struct {
	Method          string            `yaml:"method,omitempty"` // GET (default) or HEAD
	URL             string            `yaml:"url"`
	Header          map[string]string `yaml:"header,omitempty"`
	FollowRedirects bool              `yaml:"follow_redirects,omitempty"`
	MaxBody         int64             `yaml:"max_body,omitempty"` // bytes; default 64 KB, at most 1 MB
}

// Step is a request and the rules that read its answer. The first rule
// that matches decides; none matching is unknown.
type Step struct {
	Request Request `yaml:"request"`
	Rules   []Rule  `yaml:"rules"`
}

// Rule matches an answer when every condition it gives holds, and then
// gives a Result (with a Region captured from the answer) or says Next
// (go on to the next step).
type Rule struct {
	Status   []int        `yaml:"status,omitempty"`
	Body     string       `yaml:"body,omitempty"`
	Header   *HeaderMatch `yaml:"header,omitempty"`
	Location string       `yaml:"location,omitempty"`
	FinalURL string       `yaml:"final_url,omitempty"`
	// Complete: only when the whole body was read (not cut at max_body),
	// so a rule after one that looks for a marker can trust its absence.
	Complete bool     `yaml:"complete,omitempty"`
	Result   string   `yaml:"result,omitempty"`
	Region   *Capture `yaml:"region,omitempty"`
	Next     bool     `yaml:"next,omitempty"`

	body, location, finalURL *regexp.Regexp
}

// HeaderMatch is a response header and an expression its value matches.
type HeaderMatch struct {
	Name    string `yaml:"name"`
	Pattern string `yaml:"pattern"`
	re      *regexp.Regexp
}

// Capture takes a region from an answer: the first non-empty group of
// Pattern matched against From (body, final_url, location or header,
// with Name the header).
type Capture struct {
	From    string `yaml:"from"`
	Name    string `yaml:"name,omitempty"`
	Pattern string `yaml:"pattern"`
	re      *regexp.Regexp
}

// Lookup is a region lookup: a request and what to capture from it.
type Lookup struct {
	Request Request `yaml:"request"`
	From    string  `yaml:"from"`
	Name    string  `yaml:"name,omitempty"`
	Pattern string  `yaml:"pattern"`
	re      *regexp.Regexp
}

// Info is the list's services as the API shows them.
func (l *List) Info() []api.UnlockTarget {
	out := make([]api.UnlockTarget, 0, len(l.Targets))
	for _, t := range l.Targets {
		out = append(out, api.UnlockTarget{ID: t.ID, Name: t.Name, Category: t.Category})
	}
	return out
}

// Target returns the service with this id, or nil.
func (l *List) Target(id string) *Target {
	for _, t := range l.Targets {
		if t.ID == id {
			return t
		}
	}
	return nil
}

var (
	builtinOnce sync.Once
	builtinList *List
	builtinErr  error
)

// Builtin is the list embedded in Linker.
func Builtin() (*List, error) {
	builtinOnce.Do(func() { builtinList, builtinErr = Parse(builtinYAML) })
	return builtinList, builtinErr
}

// BuiltinYAML is the embedded list's text.
func BuiltinYAML() []byte { return bytes.Clone(builtinYAML) }

// Parse reads a list strictly: unknown keys, another version, an invalid
// expression or anything the limits do not allow, and the whole list is
// refused. Built-in and downloaded lists go through it alike.
func Parse(b []byte) (*List, error) {
	if len(b) > MaxListBytes {
		return nil, fmt.Errorf("the list is larger than %d KB", MaxListBytes>>10)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var l List
	if err := dec.Decode(&l); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the list is empty")
		}
		return nil, fmt.Errorf("the list cannot be read: %s", firstLine(err.Error()))
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("the list has more than one document")
	}
	if err := l.validate(); err != nil {
		return nil, err
	}
	// Matching costs about page size × program size, so the whole list
	// has a budget too: a hostile list cannot keep the daemon busy for
	// long, however its expressions are spread.
	if n := l.programSize(); n > MaxListProgram {
		return nil, fmt.Errorf("the list's expressions are too large to run (%d steps, at most %d)", n, MaxListProgram)
	}
	return &l, nil
}

// programSize adds up the compiled size of every expression in l.
func (l *List) programSize() int {
	n := 0
	add := func(p string) { n += progSize(p) }
	for _, t := range l.Targets {
		for _, st := range t.Steps {
			for _, r := range st.Rules {
				add(r.Body)
				add(r.Location)
				add(r.FinalURL)
				if r.Header != nil {
					add(r.Header.Pattern)
				}
				if r.Region != nil {
					add(r.Region.Pattern)
				}
			}
		}
		for _, lk := range t.Region {
			add(lk.Pattern)
		}
	}
	return n
}

// progSize is the compiled size of an expression that already compiled.
func progSize(p string) int {
	if p == "" {
		return 0
	}
	tree, err := syntax.Parse(p, syntax.Perl)
	if err != nil {
		return 0
	}
	prog, err := syntax.Compile(tree.Simplify())
	if err != nil {
		return 0
	}
	return len(prog.Inst)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

func (l *List) validate() error {
	if l.Version != Version {
		return fmt.Errorf("the list is version %d; this Linker reads version %d", l.Version, Version)
	}
	if len(l.Targets) == 0 || len(l.Targets) > MaxTargets {
		return fmt.Errorf("a list has 1 to %d services", MaxTargets)
	}
	seen := map[string]bool{}
	for i, t := range l.Targets {
		if t == nil {
			return fmt.Errorf("service %d is empty", i+1)
		}
		if !idRe.MatchString(t.ID) {
			return fmt.Errorf("service %d: id %q is not lowercase letters, digits and dashes", i+1, t.ID)
		}
		if seen[t.ID] {
			return fmt.Errorf("service %s appears twice", t.ID)
		}
		seen[t.ID] = true
		if err := t.validate(); err != nil {
			return fmt.Errorf("service %s: %w", t.ID, err)
		}
	}
	return nil
}

func (t *Target) validate() error {
	if t.Name == "" || len(t.Name) > 40 {
		return errors.New("a name of 1 to 40 characters")
	}
	switch t.Category {
	case "streaming", "ai", "other":
	default:
		return fmt.Errorf("category %q is not streaming, ai or other", t.Category)
	}
	if len(t.Steps) == 0 || len(t.Steps) > MaxSteps {
		return fmt.Errorf("1 to %d steps", MaxSteps)
	}
	for i := range t.Steps {
		s := &t.Steps[i]
		if err := s.Request.validate(); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
		if len(s.Rules) == 0 || len(s.Rules) > MaxRules {
			return fmt.Errorf("step %d: 1 to %d rules", i+1, MaxRules)
		}
		for j := range s.Rules {
			if err := s.Rules[j].compile(); err != nil {
				return fmt.Errorf("step %d, rule %d: %w", i+1, j+1, err)
			}
		}
	}
	if len(t.Region) > MaxLookups {
		return fmt.Errorf("at most %d region lookups", MaxLookups)
	}
	for i := range t.Region {
		lk := &t.Region[i]
		if err := lk.Request.validate(); err != nil {
			return fmt.Errorf("region lookup %d: %w", i+1, err)
		}
		re, err := captureRe(lk.From, lk.Name, lk.Pattern)
		if err != nil {
			return fmt.Errorf("region lookup %d: %w", i+1, err)
		}
		lk.re = re
	}
	if len(t.SupportedRegions) > 0 && len(t.BlockedRegions) > 0 {
		return errors.New("supported_regions or blocked_regions, not both")
	}
	for _, list := range [][]string{t.SupportedRegions, t.BlockedRegions} {
		if len(list) > MaxRegionList {
			return fmt.Errorf("at most %d regions in a list", MaxRegionList)
		}
		for _, r := range list {
			if !regionRe.MatchString(r) {
				return fmt.Errorf("region %q is not a two-letter code in capitals", r)
			}
		}
	}
	return nil
}

func (r *Request) validate() error {
	if r.Method == "" {
		r.Method = "GET"
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		return fmt.Errorf("method %q: GET or HEAD only", r.Method)
	}
	if err := core.ValidateProbeURL(r.URL); err != nil {
		return fmt.Errorf("url: %s", strings.TrimPrefix(err.Error(), "probe: "))
	}
	if r.MaxBody < 0 || r.MaxBody > core.MaxProbeBody {
		return fmt.Errorf("max_body: 0 to %d bytes", core.MaxProbeBody)
	}
	h := map[string]string{}
	for k, v := range r.Header {
		name := core.ProbeHeader(k)
		if name == "" {
			return fmt.Errorf("header %q is not allowed (only %s)", k, strings.Join(core.ProbeHeaders, ", "))
		}
		if len(v) > MaxHeaderValue || strings.ContainsAny(v, "\r\n\x00") {
			return fmt.Errorf("header %s: a value of at most %d bytes on one line", name, MaxHeaderValue)
		}
		h[name] = v
	}
	r.Header = h
	return nil
}

func (r *Rule) compile() error {
	if len(r.Status) == 0 && r.Body == "" && r.Header == nil && r.Location == "" && r.FinalURL == "" {
		return errors.New("no condition (status, body, header, location or final_url)")
	}
	if len(r.Status) > MaxStatuses {
		return fmt.Errorf("at most %d status codes", MaxStatuses)
	}
	for _, s := range r.Status {
		if s < 100 || s > 599 {
			return fmt.Errorf("status %d is not an HTTP status", s)
		}
	}
	if r.Next == (r.Result != "") {
		return errors.New("a result or next, one of them")
	}
	switch r.Result {
	case "", api.UnlockAvailable, api.UnlockPartial, api.UnlockBlocked, api.UnlockUnknown, resultRateLimited:
	default:
		return fmt.Errorf("result %q is not available, partial, blocked, unknown or rate_limited", r.Result)
	}
	var err error
	if r.body, err = pattern(r.Body); err != nil {
		return fmt.Errorf("body: %w", err)
	}
	if r.location, err = pattern(r.Location); err != nil {
		return fmt.Errorf("location: %w", err)
	}
	if r.finalURL, err = pattern(r.FinalURL); err != nil {
		return fmt.Errorf("final_url: %w", err)
	}
	if h := r.Header; h != nil {
		if h.Name == "" || h.Pattern == "" {
			return errors.New("header: a name and a pattern")
		}
		if h.re, err = pattern(h.Pattern); err != nil {
			return fmt.Errorf("header: %w", err)
		}
	}
	if c := r.Region; c != nil {
		switch r.Result {
		case api.UnlockAvailable, api.UnlockPartial, api.UnlockBlocked:
		default:
			return errors.New("region goes with available, partial or blocked")
		}
		if c.re, err = captureRe(c.From, c.Name, c.Pattern); err != nil {
			return fmt.Errorf("region: %w", err)
		}
	}
	return nil
}

// pattern compiles an expression ("" is none).
func pattern(p string) (*regexp.Regexp, error) {
	if p == "" {
		return nil, nil
	}
	if len(p) > MaxPattern {
		return nil, fmt.Errorf("an expression of at most %d bytes", MaxPattern)
	}
	// Size the compiled program, not only the text: a short expression
	// like `[a-z]{999}` repeated expands to a program that takes minutes
	// on a 1 MB page (matching costs about input × program size).
	tree, err := syntax.Parse(p, syntax.Perl)
	if err != nil {
		return nil, fmt.Errorf("invalid expression: %s", firstLine(err.Error()))
	}
	if n := maxRepeat(tree); n > MaxRepeat {
		return nil, fmt.Errorf("an expression repeating at most %d times, not %d", MaxRepeat, n)
	}
	prog, err := syntax.Compile(tree.Simplify())
	if err != nil {
		return nil, fmt.Errorf("invalid expression: %s", firstLine(err.Error()))
	}
	if len(prog.Inst) > MaxProgram {
		return nil, fmt.Errorf("an expression too large to run (%d steps, at most %d)", len(prog.Inst), MaxProgram)
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, fmt.Errorf("invalid expression: %s", firstLine(err.Error()))
	}
	return re, nil
}

// maxRepeat is the largest {n,m} bound in an expression.
func maxRepeat(re *syntax.Regexp) int {
	n := 0
	if re.Op == syntax.OpRepeat {
		n = max(re.Min, re.Max)
	}
	for _, sub := range re.Sub {
		n = max(n, maxRepeat(sub))
	}
	return n
}

func captureRe(from, name, p string) (*regexp.Regexp, error) {
	switch from {
	case "body", "final_url", "location":
		if name != "" {
			return nil, errors.New("name goes with from: header")
		}
	case "header":
		if name == "" {
			return nil, errors.New("from: header needs the header's name")
		}
	default:
		return nil, fmt.Errorf("from %q is not body, final_url, location or header", from)
	}
	if p == "" {
		return nil, errors.New("no pattern")
	}
	re, err := pattern(p)
	if err != nil {
		return nil, err
	}
	if re.NumSubexp() == 0 {
		return nil, errors.New("the pattern captures nothing: put the region in ( )")
	}
	return re, nil
}

package daemon

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/rulematch"
	"github.com/chenhg5/linker/internal/ruleset"
)

// A rule list's address may answer with something else than the list: a web
// page, an error text, a file cut short. ruleset.Convert accepts anything
// with one line it can read, so a downloaded list is also checked here
// before it replaces a copy: every update goes through fetchRuleSet.
// Only the lists people subscribe to are compared with their copy: IP-ASN
// and geo data have stricter format checks of their own.

// ruleListCompareMin is the size from which a list is expected to keep half
// of its rules: a shorter one may well be rewritten.
const ruleListCompareMin = 10

// Why an update of a rule list was held back (ruleListMeta.Held).
const (
	heldWebPage = "web_page" // the address returned a web page
	heldEmpty   = "empty"    // no rule that can match anything
	heldShrunk  = "shrunk"   // less than half of the rules from before are left
	heldIPASN   = "ip_asn"   // IP ranges gave way to IP-ASN rules, which a list cannot use
)

// ruleListHeld is a download that was read but does not look like the rule
// list it should be, so it is not used. Its whole text is the result
// (ruleListError): shortError would cut it.
type ruleListHeld struct{ code, msg string }

func (e *ruleListHeld) Error() string { return e.msg }

var utf8BOM = []byte("\xef\xbb\xbf")

// bigListMu lets one rule list be converted, compiled or compared at a
// time. Each lowers the GC target for a large list and restores it after:
// two at once could restore the lowered one for good, and would add their
// peaks. Nothing takes s.mu while holding it.
var bigListMu sync.Mutex

// convertRuleList is ruleset.Convert refusing a web page. The address u may
// hold a token: the error does not name it.
func convertRuleList(u string, body []byte) (*ruleset.List, error) {
	if b := bytes.TrimSpace(bytes.TrimPrefix(body, utf8BOM)); len(b) > 0 && b[0] == '<' {
		msg := "the address returned a web page, not a rule list"
		if pu, err := url.Parse(u); err == nil && strings.Contains(pu.Path, "/blob/") &&
			slices.Contains([]string{"github.com", "www.github.com"}, strings.ToLower(pu.Hostname())) {
			msg += "; it is GitHub's page about the file: use the file's Raw address"
		}
		return nil, &ruleListHeld{heldWebPage, msg}
	}
	bigListMu.Lock()
	defer bigListMu.Unlock()
	return ruleset.Convert(body)
}

// checkRuleListUpdate says whether l, read from the download body, may
// replace the copy of t. l is in the form copies are stored in
// (compactRuleList), so both sides are written alike. A copy that came from
// another address is not compared: a new source may well differ. Callers do
// not hold s.mu: a large list takes a while.
func (s *Service) checkRuleListUpdate(t ruleSetTarget, body []byte, l *ruleset.List) error {
	m := s.ruleListMeta(t.key)
	var old []byte
	if m.Format != "" && (m.Source == "" || m.Source == ruleListSource(t.url)) {
		var err error
		if old, err = os.ReadFile(ruleListFile(s.ruleListBase(t.key), m.Format)); err != nil {
			logUncompared(t.name, err)
		}
	}
	if m.Format == l.Format && bytes.Equal(old, l.Data) {
		return nil // nothing new
	}
	return checkRuleList(t.name, old, m.Format, body, l)
}

// checkRuleList checks l, read from the download body, against the copy old
// of the list name (empty: there is none to compare with).
func checkRuleList(name string, old []byte, oldFormat string, body []byte, l *ruleset.List) error {
	if l.Format == ruleset.FormatBinary && rulematch.ReadBinary == nil {
		return nil // built without the reader (some tests)
	}
	bigListMu.Lock()
	defer bigListMu.Unlock()
	if len(old)+len(l.Data) > 1<<20 {
		// As in ruleset.Convert: reading large sets is mostly short-lived
		// garbage.
		defer debug.SetGCPercent(debug.SetGCPercent(10))
		defer debug.FreeOSMemory()
	}
	now, err := rulematch.Read(l.Data, l.Format)
	if err != nil {
		return fmt.Errorf("not a readable rule set: %w", err) // the core could not load it either
	}
	var was []rulematch.Rule
	if len(old) > 0 {
		if was, err = rulematch.Read(old, oldFormat); err != nil {
			logUncompared(name, err)
		}
	}
	d := rulematch.Compare(was, now)
	if d.New == 0 && !d.Other {
		return &ruleListHeld{heldEmpty, "the list has no rule that can match anything"}
	}
	if d.Old >= ruleListCompareMin && d.Kept*2 < d.Old {
		return &ruleListHeld{heldShrunk, fmt.Sprintf("the update keeps only %d of the %d rules from before, so the previous copy is kept", d.Kept, d.Old)}
	}
	if d.LostIP > 0 {
		if n := asnLines(body); n > 0 {
			return &ruleListHeld{heldIPASN, fmt.Sprintf("the update drops %d IP range(s) and has %d IP-ASN rule(s), which Linker cannot use in a list, so the previous copy is kept", d.LostIP, n)}
		}
	}
	return nil
}

// logUncompared notes an update that is let through without a comparison: a
// damaged copy must not keep its list from ever updating.
func logUncompared(name string, err error) {
	log.Printf("linkerd: rule list %s: the previous copy cannot be read, so the update is not compared with it: %v", name, err)
}

// asnLines counts the IP-ASN rules in a downloaded list, as plain lines or
// as items of a Clash payload (- 'IP-ASN,64500').
func asnLines(body []byte) int {
	n := 0
	for line := range bytes.Lines(bytes.TrimPrefix(body, utf8BOM)) {
		typ, _, ok := bytes.Cut(bytes.TrimLeft(line, " \t-'\""), []byte(","))
		if ok && bytes.EqualFold(bytes.TrimSpace(typ), []byte("IP-ASN")) {
			n++
		}
	}
	return n
}

// ruleListSource stands for a list's address in its metadata: a digest, as
// the address may hold a token.
func ruleListSource(u string) string {
	h := sha256.Sum256([]byte(u))
	return hex.EncodeToString(h[:8])
}

// noteRuleListSource records the address key's copy came from, for a rule
// list. Callers hold s.mu, so the list is not removed meanwhile.
func (s *Service) noteRuleListSource(key, u string) {
	if profile.IsASNRuleSet(key) || profile.IsGeoRuleSet(key) {
		return
	}
	m := s.ruleListMeta(key)
	if src := ruleListSource(u); m.Format != "" && m.Source != src {
		m.Source = src
		s.saveRuleListMeta(key, m)
	}
}

// noteRuleListStored is noteRuleListSource for a download of t that was just
// stored.
func (s *Service) noteRuleListStored(t ruleSetTarget) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteRuleListSource(t.key, t.url)
}

// noteStoredRuleListSources records the address of the copies an earlier
// Linker stored without one: the one the profile has now. It runs at start,
// after compactStoredRuleSets.
func (s *Service) noteStoredRuleListSources(p *profile.Profile) {
	for _, rs := range p.RuleSets {
		if s.ruleListMeta(rs.Name).Source == "" {
			s.noteRuleListSource(rs.Name, rs.URL)
		}
	}
}

// noteRuleListFailure records why updating t failed and returns the text to
// show. The copy and its time of update stay as they are.
func (s *Service) noteRuleListFailure(t ruleSetTarget, err error) string {
	msg := scrubURLs(ruleListError(err), t.url)
	m := s.ruleListMeta(t.key)
	m.Error, m.TriedAt, m.Held = msg, time.Now().UTC(), ""
	var held *ruleListHeld
	if t.kind == "list" && errors.As(err, &held) {
		m.Held = held.code
	}
	s.saveRuleListMeta(t.key, m)
	return msg
}

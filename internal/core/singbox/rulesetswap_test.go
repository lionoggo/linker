package singbox

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/ruleset"
)

// put stages data for rule set i and returns the staged file, and the
// rename that puts it in place.
func (r *ruleSetRig) put(t testing.TB, i int, data []byte) (staged string, commit func() error) {
	t.Helper()
	f, err := os.CreateTemp(r.stage, "new-*")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name(), func() error {
		var err error
		// Windows does not replace a file the core is still reading.
		for range 50 {
			if err = os.Rename(f.Name(), r.paths[i]); err == nil || runtime.GOOS != "windows" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		return err
	}
}

// swap gives rule set i new contents and waits for the core.
func (r *ruleSetRig) swap(t testing.TB, i int, data []byte) error {
	t.Helper()
	staged, commit := r.put(t, i, data)
	defer os.Remove(staged)
	wait, err := r.c.SwapRuleSet(fmt.Sprintf("set-%d", i), ruleset.FormatBinary, r.paths[i], staged, commit)
	if err != nil {
		return err
	}
	return wait()
}

// wantCode checks that err is a RuleSetError with code.
func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var re *core.RuleSetError
	if !errors.As(err, &re) || re.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

// wifiSet is a rule set that matches a Wi-Fi network, which Linker's own
// lists never do.
func wifiSet(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := srs.Write(&b, option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: C.RuleTypeDefault,
		DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"new.test"}, WIFISSID: []string{"home"}}}}}, C.RuleSetVersion2); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// When a swap reports success the new rules match, and the old ones do not.
func TestSwapRuleSet(t *testing.T) {
	r := startRuleSets(t, 3, nil)
	if err := r.swap(t, 1, domainSet(t, "new.test")); err != nil {
		t.Fatal(err)
	}
	if r.matches(t, 1, "old.test") || !r.matches(t, 1, "new.test") {
		t.Fatal("the core confirmed contents it does not match with")
	}
	if !r.matches(t, 0, "old.test") || !r.matches(t, 2, "old.test") {
		t.Fatal("another rule set changed")
	}
}

// What the core would refuse to load is refused before the file is
// replaced, so a later start of the core finds the good one.
func TestSwapRuleSetRefusesDamagedFiles(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	before, err := os.ReadFile(r.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	whole := domainSet(t, "new.test", "b.test", "c.test")
	for name, data := range map[string][]byte{"not a rule set": []byte("<html>"), "cut short": whole[:len(whole)/2], "empty": nil} {
		wantCode(t, r.swap(t, 0, data), core.RuleSetRefused)
		if now, err := os.ReadFile(r.paths[0]); err != nil || !bytes.Equal(now, before) {
			t.Fatalf("%s: the file was replaced (%v)", name, err)
		}
		if !r.matches(t, 0, "old.test") {
			t.Fatalf("%s: the old rules are gone", name)
		}
	}
}

// A DNS rule fixes how the core reads its rule sets: IP ranges in one that
// had none are refused in place, and taken by a core that starts with them.
func TestSwapRuleSetRefusesIPRangesInADNSRule(t *testing.T) {
	r := startRuleSets(t, 1, func(cfg map[string]any) {
		cfg["dns"] = map[string]any{
			"servers": []any{map[string]any{"type": "udp", "tag": "d", "server": "192.0.2.1"}},
			"rules":   []any{map[string]any{"rule_set": "set-0", "action": "route", "server": "d"}},
			"final":   "d",
		}
		cfg["route"].(map[string]any)["default_domain_resolver"] = "d"
	})
	if err := r.swap(t, 0, domainSet(t, "first.test")); err != nil {
		t.Fatalf("domains only: %v", err)
	}
	mixed := binarySet(t, ruleset.SetRule{Domain: []string{"new.test"}}, ruleset.SetRule{IPCIDR: []string{"192.0.2.0/24"}})
	wantCode(t, r.swap(t, 0, mixed), core.RuleSetRefused)
	if !r.matches(t, 0, "first.test") {
		t.Fatal("the rules in force are gone")
	}
	if err := os.WriteFile(r.paths[0], mixed, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.c.Start(r.cfg); err != nil {
		t.Fatal(err)
	}
	if !r.matches(t, 0, "new.test") {
		t.Fatal("a fresh start did not take the contents")
	}
}

// The core follows the Wi-Fi network only when a rule asked for it at its
// start.
func TestSwapRuleSetRefusesTheFirstWiFiRule(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	wantCode(t, r.swap(t, 0, wifiSet(t)), core.RuleSetRefused)
	if err := os.WriteFile(r.paths[0], wifiSet(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.c.Start(r.cfg); err != nil {
		t.Fatal(err)
	}
	if err := r.swap(t, 0, wifiSet(t)); err != nil {
		t.Fatalf("the core follows the Wi-Fi network by now: %v", err)
	}
}

// A set a named DNS policy uses is read once, at the start.
func TestSwapRuleSetRefusesPinnedSets(t *testing.T) {
	r := startRuleSets(t, 2, func(cfg map[string]any) {
		cfg["dns"] = map[string]any{"servers": []any{map[string]any{"type": "udp", "tag": core.TagDNSResolver + "1", "server": "192.0.2.1"}}, "final": core.TagDNSResolver + "1"}
		route := cfg["route"].(map[string]any)
		route["default_domain_resolver"] = core.TagDNSResolver + "1"
		route["rules"] = append([]any{
			map[string]any{"rule_set": "set-0", "action": "resolve", "server": core.TagDNSResolver + "1"},
			map[string]any{"action": "sniff"},
			map[string]any{"protocol": "dns", "action": "hijack-dns"},
		}, route["rules"].([]any)...)
	})
	wantCode(t, r.swap(t, 0, domainSet(t, "new.test")), core.RuleSetFixed)
	if err := r.swap(t, 1, domainSet(t, "new.test")); err != nil {
		t.Fatalf("a set no DNS policy uses: %v", err)
	}
}

func TestSwapRuleSetUnknownOrStopped(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	staged, commit := r.put(t, 0, domainSet(t, "new.test"))
	_, err := r.c.SwapRuleSet("set-9", ruleset.FormatBinary, r.paths[0], staged, commit)
	wantCode(t, err, core.RuleSetUnknown)
	if err := r.c.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := r.swap(t, 0, domainSet(t, "new.test")); !errors.Is(err, core.ErrNotRunning) {
		t.Fatalf("got %v, want ErrNotRunning", err)
	}
}

// deafen makes the core miss changes of rule set i: its folder moves away,
// and the watcher with it.
func (r *ruleSetRig) deafen(t *testing.T, i int) {
	t.Helper()
	dir := filepath.Dir(r.paths[i])
	if err := os.Rename(dir, dir+"-gone"); err != nil {
		t.Skipf("cannot move a watched folder here: %v", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * ruleSetReloadDelay)
}

// A core that does not notice the new file is not reported as updated.
func TestSwapRuleSetReportsAMissedChange(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	r.deafen(t, 0)
	start := time.Now()
	wantCode(t, r.swap(t, 0, domainSet(t, "new.test")), core.RuleSetUnconfirmed)
	if took := time.Since(start); took < ruleSetConfirmTimeout || took > ruleSetConfirmTimeout+2*time.Second {
		t.Fatalf("gave up after %v", took)
	}
}

// Updates of one set right after each other are each confirmed by their
// own reload.
func TestSwapRuleSetTwiceInARow(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	for n := range 10 {
		name := fmt.Sprintf("v%d.test", n)
		if err := r.swap(t, 0, domainSet(t, name)); err != nil {
			t.Fatalf("update %d: %v", n, err)
		}
		if !r.matches(t, 0, name) {
			t.Fatalf("update %d was confirmed by another one's reload", n)
		}
	}
}

// Stopping the core ends the wait at once.
func TestSwapRuleSetEndsWithTheCore(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	r.deafen(t, 0)
	staged, commit := r.put(t, 0, domainSet(t, "new.test"))
	wait, err := r.c.SwapRuleSet("set-0", ruleset.FormatBinary, r.paths[0], staged, commit)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- wait() }()
	if err := r.c.Stop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, core.ErrNotRunning) {
			t.Fatalf("got %v, want ErrNotRunning", err)
		}
	case <-time.After(time.Second):
		t.Fatal("still waiting for a stopped core")
	}
}

// SwapRuleSet takes a reload sooner than ruleSetReloadDelay for an earlier
// change's. When this fails after a sing-box upgrade, the delay changed.
func TestRuleSetReloadDelay(t *testing.T) {
	r := startRuleSets(t, 1, nil)
	b, err := r.c.running()
	if err != nil {
		t.Fatal(err)
	}
	rs, _ := b.Router().RuleSet("set-0")
	reloads := make(chan time.Time, 10)
	el := rs.RegisterCallback(func(adapter.RuleSet) { reloads <- time.Now() })
	defer rs.UnregisterCallback(el)
	least := time.Hour // of several: a busy machine only adds to it
	for n := range 5 {
		_, commit := r.put(t, 0, domainSet(t, fmt.Sprintf("v%d.test", n)))
		start := time.Now()
		if err := commit(); err != nil {
			t.Fatal(err)
		}
		select {
		case at := <-reloads:
			least = min(least, at.Sub(start))
		case <-time.After(10 * time.Second):
			t.Fatal("no reload")
		}
	}
	if least < ruleSetReloadDelay*95/100 || least > 2*ruleSetReloadDelay {
		t.Fatalf("sing-box reloads a changed file after %v, want about %v", least, ruleSetReloadDelay)
	}
}

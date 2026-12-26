package singbox

import (
	"testing"

	"github.com/sagernet/sing-box/adapter"

	"github.com/chenhg5/linker/internal/compile"
)

type matchAll struct{ adapter.Rule }

func (matchAll) Match(*adapter.InboundContext) bool { return true }

func TestOwnerOutsideUser(t *testing.T) {
	const self = 1010123 // user 10's app
	r := &ownerOutsideRule{Rule: matchAll{}, inbounds: []string{compile.TagTUNIn}, on: true, self: self}
	for _, tc := range []struct {
		name    string
		inbound string
		owner   *adapter.ConnectionOwner
		refuse  bool
	}{
		{"an app of this user", compile.TagTUNIn, &adapter.ConnectionOwner{UserId: 1010456}, false},
		{"this app", compile.TagTUNIn, &adapter.ConnectionOwner{UserId: self}, false},
		{"a work profile's app", compile.TagTUNIn, &adapter.ConnectionOwner{UserId: 1110456}, true},
		{"the main user's app", compile.TagTUNIn, &adapter.ConnectionOwner{UserId: 10456}, true},
		{"no uid", compile.TagTUNIn, &adapter.ConnectionOwner{UserId: -1}, true},
		{"unknown", compile.TagTUNIn, nil, true},
		{"another inbound", "dns-in", nil, false},
	} {
		if got := r.Match(&adapter.InboundContext{Inbound: tc.inbound, ProcessInfo: tc.owner}); got != tc.refuse {
			t.Errorf("%s: refused %v, want %v", tc.name, got, tc.refuse)
		}
	}
	r.on = false
	if r.Match(&adapter.InboundContext{Inbound: compile.TagTUNIn}) {
		t.Error("without owner lookups, an unknown app was refused")
	}
}

// Without owner lookups (Android 9) no rule may refuse for want of an app.
func TestOwnerRulesOffWithoutLookups(t *testing.T) {
	ctx := New().baseContext()
	cfg := compileProfile(t, "mode: rule\nandroid: {per_app: include, apps: [org.telegram.messenger]}\n", compile.Options{Platform: compile.PlatformAndroid, SelfUID: 10123})
	opts, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	marker, include := ownerRules(opts)
	if len(marker) != 1 || len(include) != 1 {
		t.Fatalf("owner rules %v, %v in\n%s", marker, include, cfg)
	}
	rules := make([]adapter.Rule, len(opts.Route.Rules))
	for i := range rules {
		rules[i] = matchAll{}
	}
	bindOwnerRules(rules, opts, false, 10123)
	md := &adapter.InboundContext{Inbound: compile.TagTUNIn}
	for _, i := range append(marker, include...) {
		if rules[i].Match(md) {
			t.Errorf("rule %d refuses an unknown app without owner lookups", i)
		}
	}
}

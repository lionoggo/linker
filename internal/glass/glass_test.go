package glass

import "testing"

func TestPlan(t *testing.T) {
	mac26 := System{Supported: true}
	for _, c := range []struct {
		name string
		want bool
		sys  System
		out  State
	}{
		{"off", false, mac26, State{Available: true}},
		{"on", true, mac26, State{Available: true, Clear: true}},
		{"old macOS", true, System{}, State{}},
		{"old macOS with a setting on", true, System{ReduceTransparency: true}, State{}},
		{"reduce transparency", true, System{Supported: true, ReduceTransparency: true}, State{Available: true, Held: HeldTransparency}},
		{"increase contrast", true, System{Supported: true, IncreaseContrast: true}, State{Available: true, Held: HeldContrast}},
		{"both", false, System{Supported: true, ReduceTransparency: true, IncreaseContrast: true}, State{Available: true, Held: HeldTransparency}},
	} {
		if got := Plan(c.want, c.sys); got != c.out {
			t.Errorf("%s: Plan = %+v, want %+v", c.name, got, c.out)
		}
	}
	if got := Failed(); got.Clear || !got.Available || got.Held != HeldUnavailable {
		t.Errorf("Failed = %+v", got)
	}
}

func TestParse(t *testing.T) {
	for message, want := range map[string]struct {
		on    bool
		theme string
		ok    bool
	}{
		"linker-glass:1:dark":   {true, "dark", true},
		"linker-glass:0:light":  {false, "light", true},
		"linker-glass:1:system": {true, "system", true},
		"linker-glass:1:other":  {true, "system", true},
		"linker-glass:2:dark":   {},
		"linker-glass:1":        {},
		"something else":        {},
	} {
		on, theme, ok := Parse(message)
		if on != want.on || theme != want.theme || ok != want.ok {
			t.Errorf("Parse(%q) = %v, %q, %v", message, on, theme, ok)
		}
	}
}

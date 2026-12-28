package power

import "testing"

func TestSleepDisabledParsing(t *testing.T) {
	for s, want := range map[string]bool{"System-wide power settings:\nCurrently in use:\n sleep 1": false, "System-wide power settings:\n SleepDisabled 0": false, "System-wide power settings:\n SleepDisabled 1": true} {
		got, err := parseSleepDisabled(s)
		if err != nil || got != want {
			t.Errorf("%q: %v %v", s, got, err)
		}
	}
	for _, s := range []string{"", "permission denied", "System-wide power settings:\n SleepDisabled maybe"} {
		if _, err := parseSleepDisabled(s); err == nil {
			t.Fatal("accepted malformed output")
		}
	}
}

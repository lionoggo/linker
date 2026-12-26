package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// featuredHelperCore runs in a Linker Helper that reports features, and
// keeps the last config it was started with.
type featuredHelperCore struct {
	fakeCore
	features []string
	last     *[]byte
}

func (featuredHelperCore) UseRemote(bool) error             { return nil }
func (featuredHelperCore) Remoted() bool                    { return true }
func (featuredHelperCore) HelperReady(context.Context) bool { return true }
func (featuredHelperCore) HelperRevision() string           { return "some-other-revision" }
func (c featuredHelperCore) HelperFeatures() []string       { return c.features }
func (c featuredHelperCore) Start(b []byte) error {
	*c.last = append([]byte(nil), b...)
	return c.fakeCore.Start(b)
}

// In enhanced mode a Helper that does not report the limits feature gets
// the config without them, and Linker warns; one that does gets them,
// whatever its revision. The start is never refused.
func TestLimitsFollowHelperFeature(t *testing.T) {
	for _, c := range []struct {
		name     string
		features []string
		want     bool
	}{
		{"older Helper", nil, false},
		{"Helper of another revision with the feature", []string{core.FeatureLimits}, true},
	} {
		home := t.TempDir()
		prof := groupProfile + "tun: true\nlisteners:\n  - {name: dl, type: mixed, listen: 127.0.0.1:27996, limit: {down: 20}}\n"
		if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
			t.Fatal(err)
		}
		on := true
		var last []byte
		hc := featuredHelperCore{fakeCore: fakeCore{on: &on}, features: c.features, last: &last}
		s, err := New(Config{Home: home, Core: hc, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if _, err := s.Start(api.StartRequest{}); err != nil {
			t.Fatalf("%s: start refused: %v", c.name, err)
		}
		var cfg map[string]json.RawMessage
		if err := json.Unmarshal(last, &cfg); err != nil {
			t.Fatalf("%s: %v (%s)", c.name, err, last)
		}
		_, has := cfg[core.KeyLimits]
		warned := strings.Contains(strings.Join(s.Status().Warnings, "\n"), "speed limit not applied")
		if has != c.want || warned == c.want {
			t.Errorf("%s: limits in config %v, warned %v", c.name, has, warned)
		}
	}
}

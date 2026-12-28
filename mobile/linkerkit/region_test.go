package linkerkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetSystemRegion(t *testing.T) {
	defer func() { systemRegion.id = "" }()
	for _, c := range []struct{ country, langs, want string }{
		{"RU", "en-US", "GEOSITE,category-ru,DIRECT"},
		{"", "fa-IR,en-US", "GEOSITE,category-ir,DIRECT"},
		{"US", "en-US", "GEOSITE,cn,DIRECT"},
	} {
		SetSystemRegion(c.country, c.langs)
		dir := t.TempDir()
		m, err := newManagerWithCore(dir, nil, platformName(), newVPNCore(dir, nil))
		if err != nil {
			t.Fatal(err)
		}
		m.Close()
		b, err := os.ReadFile(filepath.Join(dir, HomeDir, "profile.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), c.want) {
			t.Errorf("%s %s: no %s in\n%s", c.country, c.langs, c.want, b)
		}
	}
}

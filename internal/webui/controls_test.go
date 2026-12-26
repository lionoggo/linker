package webui

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Checkboxes and radio buttons are the Checkbox and Radio of
// components/ui.tsx, and drop-downs have the "field" class: a bare one
// looks like the system's and stands out (docs/design/ui-standard.md).
func TestNoBareFormControls(t *testing.T) {
	src := filepath.Join("..", "..", "web", "src")
	bare := regexp.MustCompile(`type="(checkbox|radio|range)"`)
	sel := regexp.MustCompile(`<select\b[^=]*(?:=[^=]*?)??className=(?:"|\{` + "`" + `)field\b`)
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tsx") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if m := bare.Find(b); m != nil && filepath.Base(p) != "ui.tsx" {
			t.Errorf("%s: %s: use Checkbox or Radio from components/ui.tsx", p, m)
		}
		if n, ok := strings.Count(string(b), "<select"), len(sel.FindAll(b, -1)); n != ok {
			t.Errorf("%s: %d of %d <select> lack className=\"field …\"", p, n-ok, n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

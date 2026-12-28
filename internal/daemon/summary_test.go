package daemon

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// TestSummaryCallsMatchCodes reads the daemon's source: every sum and
// reason call names a code from api.Summaries or api.Reasons with exactly
// that code's values, the format has one verb per value, and every code
// is used somewhere. Translations rely on the values being there.
func TestSummaryCallsMatchCodes(t *testing.T) {
	consts := apiConsts(t)
	files, _ := filepath.Glob("*.go")
	// The assistant's reason codes are set in its own package.
	more, _ := filepath.Glob(filepath.Join("..", "assistant", "*.go"))
	files = append(files, more...)
	fset := token.NewFileSet()
	used := map[string]bool{}
	verb := regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			// Any mention of a code counts as a use (some are set
			// directly, e.g. fetch errors and status).
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "api" {
					if v, ok := consts[sel.Sel.Name]; ok {
						used[v] = true
					}
				}
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok || (fn.Name != "sum" && fn.Name != "reason" && fn.Name != "note") {
				return true
			}
			pos := fset.Position(call.Pos())
			codeAt, table := 0, summariesAndEvents
			if fn.Name == "reason" {
				codeAt, table = 1, api.Reasons
			}
			sel, ok := call.Args[codeAt].(*ast.SelectorExpr)
			if !ok {
				if id, isIdent := call.Args[codeAt].(*ast.Ident); isIdent && id.Name == "code" && f == "summary.go" {
					return true // note's own call: its caller is checked
				}
				t.Errorf("%s: %s's code is not an api constant", pos, fn.Name)
				return true
			}
			code := consts[sel.Sel.Name]
			want, ok := table[code]
			if !ok {
				t.Errorf("%s: %s (%q) is not in the table", pos, sel.Sel.Name, code)
				return true
			}
			kvAt := codeAt + 1
			if fn.Name == "sum" || fn.Name == "note" {
				kvAt = 2
			}
			var names []string
			for i := kvAt; i < len(call.Args); i += 2 {
				lit, ok := call.Args[i].(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: value name %d is not a literal", pos, (i-kvAt)/2)
					continue
				}
				s, _ := strconv.Unquote(lit.Value)
				names = append(names, s)
			}
			if !sameSet(names, want) {
				t.Errorf("%s: %s values %v, the table says %v", pos, code, names, want)
			}
			if fn.Name == "sum" {
				if lit, ok := call.Args[1].(*ast.BasicLit); ok {
					format, _ := strconv.Unquote(lit.Value)
					if n := len(verb.FindAllString(strings.ReplaceAll(format, "%%", ""), -1)); n != len(names) {
						t.Errorf("%s: %q has %d verbs for %d values", pos, format, n, len(names))
					}
				}
			}
			return true
		})
	}
	for _, table := range []map[string][]string{api.Summaries, api.Reasons, api.Events} {
		for code := range table {
			if !used[code] {
				t.Errorf("code %q is never used", code)
			}
		}
	}
}

// summariesAndEvents: sum makes both Change summaries and coded events.
var summariesAndEvents = func() map[string][]string {
	m := maps.Clone(api.Summaries)
	maps.Copy(m, api.Events)
	return m
}()

// apiConsts maps the names of the Sum*, Reason* and Ev* constants to their
// values.
func apiConsts(t *testing.T) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, f := range []string{"summary.go", "notify.go"} {
		src, err := os.ReadFile(filepath.Join("..", "api", f))
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range regexp.MustCompile(`(?m)^\t((?:Sum|Reason|Ev)\w+)\s*=\s*("[^"]*")`).FindAllStringSubmatch(string(src), -1) {
			m[x[1]], _ = strconv.Unquote(x[2])
		}
	}
	if n := len(api.Summaries) + len(api.Reasons) + len(api.Events); len(m) < n {
		t.Fatalf("read %d constants, the tables have %d codes", len(m), n)
	}
	return m
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

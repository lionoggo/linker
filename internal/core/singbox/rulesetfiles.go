package singbox

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service/filemanager"
)

// fileStamp is a file as it was when a box read it. The same config with
// other rule-set contents is another box: the config names the files only.
type fileStamp struct {
	path string
	size int64 // -1: not there
	mod  time.Time
}

func stampFile(path string) fileStamp {
	st, err := os.Stat(path)
	if err != nil {
		return fileStamp{path: path, size: -1}
	}
	return fileStamp{path: path, size: st.Size(), mod: st.ModTime()}
}

// unchanged reports whether every file is still as it was.
func unchanged(files []fileStamp) bool {
	return !slices.ContainsFunc(files, func(f fileStamp) bool {
		now := stampFile(f.path)
		return now.size != f.size || !now.mod.Equal(f.mod)
	})
}

// localRuleSets are the indexes of the rule sets read from files.
func localRuleSets(opts option.Options) []int {
	if opts.Route == nil {
		return nil
	}
	var at []int
	for i, rs := range opts.Route.RuleSet {
		if rs.Type == C.RuleSetTypeLocal {
			at = append(at, i)
		}
	}
	return at
}

// stampRuleSet stamps the files of a local rule set, found as sing-box
// finds them (route/rule NewLocalRuleSet).
func stampRuleSet(ctx context.Context, rs option.RuleSet) []fileStamp {
	var out []fileStamp
	for _, tag := range rs.Tag {
		p := filemanager.BasePath(ctx, strings.ReplaceAll(rs.LocalOptions.Path, C.RuleSetTagPlaceholder, tag))
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		out = append(out, stampFile(p))
	}
	return out
}

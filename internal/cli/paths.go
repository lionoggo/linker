package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/chenhg5/linker/internal/api"
)

// credentialDirs are folders under the home directory that hold keys and
// tokens. Linker writes no export or backup there: a mistyped or
// suggested path must not drop a file next to (or over) someone's keys.
var credentialDirs = []string{".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", filepath.Join(".config", "gcloud")}

// checkOutputPath refuses a file inside a credential folder of the home
// directory, following symbolic links in the folder part.
func checkOutputPath(path string) error {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	dir, home := resolved(filepath.Dir(abs)), resolved(home)
	if runtime.GOOS == "windows" {
		dir, home = strings.ToLower(dir), strings.ToLower(home)
	}
	for _, d := range credentialDirs {
		root := filepath.Join(home, d)
		if runtime.GOOS == "windows" {
			root = strings.ToLower(root)
		}
		if dir == root || strings.HasPrefix(dir, root+string(filepath.Separator)) {
			return &api.Error{Code: api.CodeBadRequest, Message: "will not write into " + filepath.Join("~", d),
				Suggestion: "that folder holds keys and tokens; write the file somewhere else"}
		}
	}
	return nil
}

// resolved follows symbolic links (and, on Windows, short 8.3 names) in
// the longest part of p that exists, keeping the rest as written.
func resolved(p string) string {
	rest := ""
	for cur := p; ; {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// Package revgen computes the Linker Helper's revision (internal/helperrev)
// from the source tree: the files of every package of this module the
// Helper is built from, on every platform it runs on, the versions of the
// other modules it uses, and the Go release (go.mod's go and toolchain
// lines). Tests and generated files do not count.
package revgen

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Roots are the packages the Helper process runs: the Helper itself and
// the embedded core it starts (`linker helper run`).
var Roots = []string{"./internal/helper", "./internal/core/singbox"}

// Tags are the build tags releases use (the Makefile's TAGS): they decide
// which sing-box features, and so which modules, are in the Helper.
const Tags = "with_gvisor,with_quic,with_utls,with_wireguard,with_clash_api,with_dhcp,with_tailscale,with_xhttp"

// GOOS are the systems a Helper (or the elevated app's in-process core)
// runs on.
var GOOS = []string{"darwin", "linux", "windows"}

// self is left out: it holds the revision, not Helper code.
const self = "internal/helperrev"

// Compute is the revision of the module rooted at dir.
func Compute(dir string) (string, error) {
	mod, err := goList(dir, nil, "list", "-m", "-f", "{{.Path}}")
	if err != nil {
		return "", err
	}
	module := strings.TrimSpace(mod)
	pkgs, mods := map[string]bool{}, map[string]bool{}
	for _, goos := range GOOS {
		out, err := goList(dir, []string{"GOOS=" + goos}, append([]string{"list", "-deps", "-tags", Tags, "-f",
			"{{if .Module}}{{.Module.Path}}\t{{.Module.Version}}\t{{with .Module.Replace}}{{.Path}}@{{.Version}}{{end}}\t{{.ImportPath}}{{end}}"}, Roots...)...)
		if err != nil {
			return "", err
		}
		sc := bufio.NewScanner(strings.NewReader(out))
		for sc.Scan() {
			f := strings.Split(sc.Text(), "\t")
			if len(f) != 4 {
				continue
			}
			if f[0] == module {
				rel := strings.TrimPrefix(strings.TrimPrefix(f[3], module), "/")
				if rel != self {
					pkgs[rel] = true
				}
				continue
			}
			m := f[0] + "@" + f[1]
			if f[2] != "" {
				m += "=>" + f[2]
			}
			mods[m] = true
		}
	}
	toolchain, err := GoLines(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", err
	}
	return Hash(dir, slices.Sorted(maps.Keys(pkgs)), append(toolchain, slices.Sorted(maps.Keys(mods))...))
}

// GoLines are go.mod's go and toolchain lines: the Go release the Helper
// is built with (its runtime runs in the Helper too, and a Go upgrade can
// fix it, as 1.26.12 did a Windows crash).
func GoLines(gomod string) ([]string, error) {
	b, err := os.ReadFile(gomod)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		l = strings.TrimSpace(l)
		if f := strings.Fields(l); len(f) == 2 && (f[0] == "go" || f[0] == "toolchain") {
			out = append(out, f[0]+" "+f[1])
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no go line", gomod)
	}
	return out, nil
}

// Hash fingerprints the package directories pkgs (relative to dir, with
// slashes) and the module versions and go.mod go/toolchain lines in mods. Every regular file directly in a
// package directory counts except tests; line endings are normalized, so
// a Windows checkout gives the same revision.
func Hash(dir string, pkgs, mods []string) (string, error) {
	h := sha256.New()
	for _, m := range mods {
		fmt.Fprintf(h, "mod %s\n", m)
	}
	for _, p := range pkgs {
		entries, err := os.ReadDir(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			return "", err
		}
		for _, e := range entries {
			if !e.Type().IsRegular() || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p), e.Name()))
			if err != nil {
				return "", err
			}
			b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
			sum := sha256.Sum256(b)
			fmt.Fprintf(h, "file %s/%s %x\n", p, e.Name(), sum)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func goList(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go %s: %v: %s", strings.Join(args[:2], " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// FindRoot walks up from dir to the directory holding go.mod.
func FindRoot(dir string) (string, error) {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", fmt.Errorf("no go.mod above %s", dir)
		}
		dir = up
	}
}

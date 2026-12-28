// Package appblock keeps marked apps off the network unless Linker carries
// their traffic ("Block when Linker is off", docs/app-block.md).
//
// A marked app may always reach loopback and the local network. Everything
// else is blocked by the operating system, also before Linker starts and
// after it quits or crashes, except through Linker's TUN while enhanced mode
// is up. On Windows the block is a set of persistent WFP filters per
// executable, and the TUN exception a filter in a dynamic WFP session that
// Windows removes when the process ends (firewall_windows.go). Other
// systems are not supported yet (Supported).
//
// This file is the part that needs no operating system: which executables
// an app's block covers.
package appblock

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
)

// MaxExes bounds the executables one app's block covers: an install folder
// with more is not an app folder (a whole drive, Program Files).
const MaxExes = 200

// maxDepth is how deep under the install folder executables are looked for
// (Chrome keeps helpers in Application\<version>\).
const maxDepth = 4

// ErrTooBroad: the folder holds more executables than an app does.
var ErrTooBroad = errors.New("the app's folder holds too many programs to be one app")

// versioned matches a folder named after a version, which updaters replace
// with each release: app-1.0.9 (Squirrel: Discord, Slack), 1.2.3, v2.0.1.
var versioned = regexp.MustCompile(`(?i)^(app-|v)?\d+(\.\d+)+$`)

// split cuts a path at either separator, so this works on any OS for
// Windows paths (tests and the compiler run everywhere).
func split(p string) (dir, base string) {
	i := strings.LastIndexAny(p, `\/`)
	if i < 0 {
		return "", p
	}
	return p[:i], p[i+1:]
}

// Folder is the install folder that the block for exe covers: the folder
// the executable is in or, when that folder is named after a version, the
// one above it, so that an update into a new version folder stays covered.
func Folder(exe string) string {
	dir, _ := split(exe)
	if _, base := split(dir); versioned.MatchString(base) {
		if up, _ := split(dir); up != "" {
			return up
		}
	}
	return dir
}

// PathPattern is a case-insensitive regular expression for every path
// under folder (sing-box process_path_regex).
func PathPattern(folder string) string {
	return `(?i)^` + regexp.QuoteMeta(strings.TrimRight(folder, `\/`)) + `[\\/]`
}

// Scan lists the executables (.exe) under folder, at most maxDepth levels
// down, sorted. More than MaxExes is ErrTooBroad.
func Scan(fsys fs.FS, folder string) ([]string, error) {
	var out []string
	root := strings.TrimRight(folder, `\/`)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			return nil // an unreadable subfolder: skip it
		}
		if d.IsDir() {
			if p != "." && strings.Count(p, "/") >= maxDepth-1 {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(pathExt(p), ".exe") || !d.Type().IsRegular() {
			return nil
		}
		out = append(out, root+`\`+strings.ReplaceAll(p, "/", `\`))
		if len(out) > MaxExes {
			return ErrTooBroad
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func pathExt(p string) string {
	_, base := split(p)
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		return base[i:]
	}
	return ""
}

// ScanDir is Scan on the real file system.
func ScanDir(folder string) ([]string, error) {
	return Scan(os.DirFS(folder), folder)
}

// App is one marked app, as the profile keeps it.
type App struct {
	Name string // display name
	Path string // the executable that was marked
}

// Target is one executable to block and the app it belongs to.
type Target struct {
	App string `json:"app"`
	Exe string `json:"exe"`
}

// Targets lists the executables the apps' blocks cover: every .exe under
// each app's Folder, and always the marked executable itself (also when
// its folder cannot be read). scan is ScanDir outside tests. Executables
// that equal self (Linker) are left out. Problems are per app, by name.
func Targets(apps []App, self string, scan func(folder string) ([]string, error)) ([]Target, map[string]error) {
	var out []Target
	problems := map[string]error{}
	seen := map[string]bool{}
	add := func(app, exe string) {
		k := strings.ToLower(exe)
		if seen[k] || (self != "" && strings.EqualFold(exe, self)) {
			return
		}
		seen[k] = true
		out = append(out, Target{App: app, Exe: exe})
	}
	for _, a := range apps {
		add(a.Name, a.Path)
		exes, err := scan(Folder(a.Path))
		if err != nil {
			problems[a.Name] = err
			continue
		}
		for _, e := range exes {
			add(a.Name, e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Exe) < strings.ToLower(out[j].Exe)
	})
	if len(problems) == 0 {
		problems = nil
	}
	return out, problems
}

// Exes are the targets' executables.
func Exes(ts []Target) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Exe
	}
	return out
}

// SameExes reports whether a and b name the same executables, ignoring
// order and case.
func SameExes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, x := range a {
		m[strings.ToLower(x)]++
	}
	for _, x := range b {
		k := strings.ToLower(x)
		if m[k] == 0 {
			return false
		}
		m[k]--
	}
	return true
}

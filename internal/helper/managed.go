package helper

// The managed Helper (macOS 13+): the app registers it with SMAppService
// from a launchd plist inside the app bundle, so it updates with the app
// and asks for no password. Its plist is the same for every user, so it
// cannot name the owner: the Helper works the owner out itself
// (resolveOwner), takes over from a Helper installed the old way
// (migrateLegacy), and can be asked to restart into a new build
// (/restart, at most once a minute).

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DaemonLabel is the launchd label of the managed Helper with label: the
// old install's service (system/<label>) can still be loaded while the
// managed one starts and removes it.
func DaemonLabel(label string) string { return label + ".daemon" }

// OwnerFile, in the Helper's folder, holds the owner's uid. Only root
// writes it (the folder is root's, 0700).
const OwnerFile = "owner"

// errNoConsoleUser: nobody is logged in at the screen yet, so the first
// owner cannot be claimed (the Helper starts at boot).
var errNoConsoleUser = errors.New("no user is logged in at the screen")

// ownerSources is where resolveOwner looks.
type ownerSources struct {
	dir string
	// legacyPlist is the old install's launchd plist, whose arguments
	// name the owner (--owner-uid).
	legacyPlist string
	// console is the uid of the user logged in at the screen (0: nobody).
	console func() (int, error)
	logf    func(string, ...any)
}

// resolveOwner is the managed Helper's owner. An old install's
// --owner-uid wins over everything (it is migrated); then the owner file;
// else the user at the screen claims it once (logged). The result is kept
// in the owner file.
func resolveOwner(s ownerSources) (int, error) {
	if uid, ok, err := legacyOwner(s.legacyPlist); err != nil {
		return -1, err
	} else if ok {
		if prev, had, _ := readOwnerFile(s.dir); !had || prev != uid {
			if err := writeOwnerFile(s.dir, uid); err != nil {
				return -1, err
			}
			s.logf("linker helper: owner uid %d, from the Linker Helper installed before", uid)
		}
		return uid, nil
	}
	if uid, ok, err := readOwnerFile(s.dir); err != nil {
		return -1, err
	} else if ok {
		return uid, nil
	}
	uid, err := s.console()
	if err != nil {
		return -1, err
	}
	if uid <= 0 {
		return -1, errNoConsoleUser
	}
	if err := writeOwnerFile(s.dir, uid); err != nil {
		return -1, err
	}
	s.logf("linker helper: owner uid %d claimed: the user logged in at the screen when the Helper first started (change it with `sudo linker helper set-owner`)", uid)
	return uid, nil
}

var ownerArg = regexp.MustCompile(`<string>--owner-uid</string>\s*<string>(\d+)</string>`)

// legacyOwner is the --owner-uid an old install's plist names.
func legacyOwner(plist string) (int, bool, error) {
	if plist == "" {
		return 0, false, nil
	}
	b, err := os.ReadFile(plist)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}
	m := ownerArg.FindSubmatch(b)
	if m == nil {
		return 0, false, nil
	}
	uid, err := strconv.Atoi(string(m[1]))
	if err != nil || uid <= 0 {
		return 0, false, nil
	}
	return uid, true, nil
}

func readOwnerFile(dir string) (int, bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, OwnerFile))
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, err
	}
	uid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || uid <= 0 {
		return 0, false, fmt.Errorf("%s: not a user id", filepath.Join(dir, OwnerFile))
	}
	return uid, true, nil
}

// writeOwnerFile keeps uid as the owner (0600, replaced atomically).
func writeOwnerFile(dir string, uid int) error {
	if uid <= 0 {
		return errors.New("owner uid must be a user's")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dir, OwnerFile+".tmp")
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(uid)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, OwnerFile))
}

// legacyInstall is a Helper installed the old way (copied binary and a
// launchd plist in /Library, `linker helper install`).
type legacyInstall struct {
	label         string
	plist, binary string
	loaded        func(target string) bool
	bootout       func(target string) error
	logf          func(string, ...any)
}

// migrateLegacy removes an old install so the managed Helper takes its
// place: its service is stopped (it puts DNS and forwarding back as it
// stops) and its plist and binary are removed. The Helper's folder stays:
// recovery records left there are the managed Helper's to finish.
func migrateLegacy(l legacyInstall) error {
	_, perr := os.Stat(l.plist)
	target := "system/" + l.label
	if errors.Is(perr, os.ErrNotExist) && !l.loaded(target) {
		return nil
	}
	if l.loaded(target) {
		if err := l.bootout(target); err != nil {
			return fmt.Errorf("stopping the Linker Helper installed before: %w", err)
		}
		for i := 0; i < 100 && l.loaded(target); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if l.loaded(target) {
			return errors.New("the Linker Helper installed before did not stop")
		}
	}
	for _, f := range []string{l.plist, l.binary} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	l.logf("linker helper: replaced the Linker Helper installed before (%s)", l.label)
	return nil
}

// RestartInterval is how often the owner may restart a managed Helper:
// each restart drops every connection, so it must not become a way to
// keep the network down.
const RestartInterval = time.Minute

const restartFile = "restarted-at"

// restartGate allows a restart at most once per RestartInterval, across
// Helper processes (a restart ends the process, so the time is kept in
// the Helper's folder).
type restartGate struct {
	dir string
	now func() time.Time
	mu  sync.Mutex
}

func (g *restartGate) allow() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	p := filepath.Join(g.dir, restartFile)
	if b, err := os.ReadFile(p); err == nil {
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(b))); err == nil {
			if wait := RestartInterval - now.Sub(t); wait > 0 && !t.After(now) {
				return fmt.Errorf("the Linker Helper restarted %s ago; try again in %s", now.Sub(t).Round(time.Second), wait.Round(time.Second))
			}
		}
	}
	return os.WriteFile(p, []byte(now.UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
}

// restartHandler serves POST /restart: answered first, then restart runs
// (the Helper stops its core, putting the network back, and exits; launchd
// starts the build now in the app bundle).
func restartHandler(g *restartGate, restart func()) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := g.allow(); err != nil {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, err.Error())
			return
		}
		_, _ = w.Write([]byte("{}"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		go func() {
			time.Sleep(200 * time.Millisecond)
			restart()
		}()
	}
}

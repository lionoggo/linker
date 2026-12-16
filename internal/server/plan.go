package server

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// System is what plans read and steps change. RealSystem is the machine.
type System interface {
	Root() bool
	Systemd() bool
	UserExists(name string) bool
	Exists(path string) bool
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, mode os.FileMode) error
	// InstallBinary copies src to dst (0755), replacing it atomically.
	InstallBinary(src, dst string) error
	// MakeHome creates dir (0700) and gives it, and all in it, to user.
	MakeHome(dir, user string) error
	SetWebPassword(home, password string) error
	Remove(path string) error
	RemoveAll(path string) error
	// Run runs a command and returns its output.
	Run(name string, args ...string) (string, error)
}

// Step is one change a plan makes.
type Step struct {
	Do     string `json:"do"`
	Detail string `json:"detail,omitempty"`
	run    func(System) error
}

// Plan is what install or uninstall does, in order.
type Plan struct {
	Config Config `json:"config"`
	// Upgrade: a service Linker installed is there and is replaced.
	Upgrade bool `json:"upgrade,omitempty"`
	// PasswordSet says whether the web UI has a password after the plan.
	PasswordSet bool     `json:"password_set"`
	Steps       []Step   `json:"steps"`
	Unit        string   `json:"unit,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// InstallRequest is what `linker server install` was asked: empty fields
// keep an installed service's setting, or take the default.
type InstallRequest struct {
	Config
	// Exe is the binary being installed (the one running).
	Exe string
	// Password, when not empty, becomes the web password.
	Password string
}

// ErrNoSystemd: the machine does not run systemd, so there is nothing to
// install the service into.
var ErrNoSystemd = errors.New("this system does not run systemd; start `linker --home <dir> daemon run --web-addr <address:port>` with your init system instead (docs/linux-server.md)")

// NeedSystemd is nil when sys runs systemd.
func NeedSystemd(sys System) error {
	if !sys.Systemd() {
		return ErrNoSystemd
	}
	return nil
}

// Installed reads the unit Linker wrote, if any.
func Installed(sys System) (Config, bool) {
	b, err := sys.ReadFile(UnitPath)
	if err != nil {
		return Config{}, false
	}
	return ParseUnit(string(b))
}

// PlanInstall plans an installation, or an upgrade in place of the service
// Linker installed before.
func PlanInstall(sys System, req InstallRequest) (Plan, error) {
	if b, err := sys.ReadFile(UnitPath); err == nil {
		if _, ok := ParseUnit(string(b)); !ok {
			return Plan{}, fmt.Errorf("%s exists and was not written by Linker; remove or rename it first", UnitPath)
		}
	}
	old, upgrade := Installed(sys)
	base := Default()
	if upgrade {
		base = old
	}
	c := req.Config.withDefaults(base)
	if err := c.Validate(); err != nil {
		return Plan{}, err
	}
	p := Plan{Config: c, Upgrade: upgrade, Unit: Unit(c)}
	add := func(do, detail string, run func(System) error) {
		p.Steps = append(p.Steps, Step{Do: do, Detail: detail, run: run})
	}

	if !sys.UserExists(c.User) {
		shell := nologin(sys)
		add("create user", c.User+" (system user, no login)", func(s System) error {
			_, err := s.Run("useradd", "--system", "--user-group", "--home-dir", c.Home, "--no-create-home", "--shell", shell, c.User)
			return err
		})
	}
	add("prepare home", c.Home+" (0700, owned by "+c.User+")", func(s System) error { return s.MakeHome(c.Home, c.User) })
	if req.Exe != c.Bin {
		add("install binary", req.Exe+" → "+c.Bin, func(s System) error { return s.InstallBinary(req.Exe, c.Bin) })
	}

	had := sys.Exists(c.Home + "/web-password")
	p.PasswordSet = had || req.Password != ""
	if !p.PasswordSet && !Loopback(c.WebAddr) {
		return p, ErrPasswordRequired
	}
	if req.Password != "" {
		pw := req.Password
		add("set web password", c.Home+"/web-password", func(s System) error {
			if err := s.SetWebPassword(c.Home, pw); err != nil {
				return err
			}
			return s.MakeHome(c.Home, c.User) // the file was written by root
		})
	}
	add("write unit", UnitPath, func(s System) error { return s.WriteFile(UnitPath, []byte(p.Unit), 0o644) })
	add("reload systemd", "systemctl daemon-reload", func(s System) error {
		_, err := s.Run("systemctl", "daemon-reload")
		return err
	})
	add("enable", "systemctl enable "+UnitName, func(s System) error {
		_, err := s.Run("systemctl", "enable", UnitName)
		return err
	})
	verb := "start"
	if upgrade {
		verb = "restart"
	}
	add(verb, "systemctl restart "+UnitName, func(s System) error {
		_, err := s.Run("systemctl", "restart", UnitName)
		return err
	})
	if !Loopback(c.WebAddr) {
		p.Warnings = append(p.Warnings, "the web UI is plain HTTP on "+c.WebAddr+": keep it on a trusted network. For a server on the internet, use --web-addr 127.0.0.1:9099 and an SSH tunnel or an HTTPS reverse proxy (docs/linux-server.md)")
	}
	return p, nil
}

// UninstallRequest is what `linker server uninstall` was asked.
type UninstallRequest struct {
	// Purge also removes the home (profile, subscriptions, password) and the user.
	Purge bool
}

// PlanUninstall plans removing the service Linker installed.
func PlanUninstall(sys System, req UninstallRequest) (Plan, error) {
	c, ok := Installed(sys)
	if !ok {
		if sys.Exists(UnitPath) {
			return Plan{}, fmt.Errorf("%s was not written by Linker; it is left alone", UnitPath)
		}
		return Plan{}, fmt.Errorf("no Linker service is installed (%s)", UnitPath)
	}
	p := Plan{Config: c}
	add := func(do, detail string, run func(System) error) {
		p.Steps = append(p.Steps, Step{Do: do, Detail: detail, run: run})
	}
	add("stop and disable", "systemctl disable --now "+UnitName, func(s System) error {
		_, err := s.Run("systemctl", "disable", "--now", UnitName)
		return err
	})
	add("remove unit", UnitPath, func(s System) error { return s.Remove(UnitPath) })
	add("reload systemd", "systemctl daemon-reload", func(s System) error {
		_, err := s.Run("systemctl", "daemon-reload")
		return err
	})
	if c.Bin == DefaultBin && sys.Exists(c.Bin) {
		add("remove binary", c.Bin, func(s System) error { return s.Remove(c.Bin) })
	}
	if req.Purge {
		if !isSystemDir(c.Home) {
			add("remove home", c.Home+" (profile, subscriptions, web password)", func(s System) error { return s.RemoveAll(c.Home) })
		}
		if sys.UserExists(c.User) && c.User != "root" {
			add("remove user", c.User, func(s System) error {
				_, err := s.Run("userdel", c.User)
				return err
			})
		}
	} else {
		p.Warnings = append(p.Warnings, "kept "+c.Home+" (profile, subscriptions, web password) and the user "+c.User+"; --purge removes them")
	}
	return p, nil
}

// Execute runs the steps in order and stops at the first that fails.
func Execute(sys System, p Plan) error {
	for _, st := range p.Steps {
		if err := st.run(sys); err != nil {
			return fmt.Errorf("%s (%s): %w", st.Do, st.Detail, err)
		}
	}
	return nil
}

// Status is what `linker server status` reports.
type Status struct {
	Installed bool `json:"installed"`
	*Config
	// Active and Enabled are systemctl's words (active, inactive, failed, ...).
	Active  string `json:"active,omitempty"`
	Enabled string `json:"enabled,omitempty"`
	// PasswordSet is nil when this user cannot read the home.
	PasswordSet *bool `json:"password_set,omitempty"`
	// Version is the installed binary's version.
	Version string `json:"version,omitempty"`
}

// GetStatus reads the installed service's state.
func GetStatus(sys System) Status {
	c, ok := Installed(sys)
	if !ok {
		return Status{}
	}
	st := Status{Installed: true, Config: &c}
	out, _ := sys.Run("systemctl", "is-active", UnitName)
	st.Active = strings.TrimSpace(out)
	out, _ = sys.Run("systemctl", "is-enabled", UnitName)
	st.Enabled = strings.TrimSpace(out)
	if sys.Exists(c.Home) {
		set := sys.Exists(c.Home + "/web-password")
		if set || sys.Root() {
			st.PasswordSet = &set
		}
	}
	if out, err := sys.Run(c.Bin, "version"); err == nil {
		st.Version = parseVersion(out)
	}
	return st
}

func parseVersion(out string) string {
	out = strings.TrimSpace(out)
	if i := strings.Index(out, `"version":`); i >= 0 {
		v := strings.TrimSpace(out[i+len(`"version":`):])
		v = strings.TrimLeft(v, `"`)
		if j := strings.IndexAny(v, `"}`); j >= 0 {
			v = v[:j]
		}
		return v
	}
	return out
}

func nologin(sys System) string {
	for _, p := range []string{"/usr/sbin/nologin", "/sbin/nologin"} {
		if sys.Exists(p) {
			return p
		}
	}
	return "/bin/false"
}

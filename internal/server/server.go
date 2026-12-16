// Package server installs Linker as a service on a Linux server without a
// desktop: a systemd unit that runs `linker daemon run` as its own user,
// with the web UI on --web-addr behind `linker web password`
// (docs/linux-server.md).
//
// Plans are pure: they read the system through System and list the steps,
// so --dry-run and the tests need no root. Execute runs a plan's steps.
package server

import (
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"strings"
)

const (
	DefaultBin     = "/usr/local/bin/linker"
	DefaultHome    = "/var/lib/linker"
	DefaultUser    = "linker"
	DefaultWebAddr = "0.0.0.0:9099"
	UnitName       = "linker.service"
	UnitPath       = "/etc/systemd/system/" + UnitName

	// marker starts every unit Linker writes; uninstall removes only those.
	marker = "# Written by `linker server install`; `linker server uninstall` removes it."
)

// Config is what the service runs.
type Config struct {
	Bin     string `json:"bin"`
	Home    string `json:"home"`
	User    string `json:"user"`
	WebAddr string `json:"web_addr"`
}

// withDefaults fills what is empty from d.
func (c Config) withDefaults(d Config) Config {
	if c.Bin == "" {
		c.Bin = d.Bin
	}
	if c.Home == "" {
		c.Home = d.Home
	}
	if c.User == "" {
		c.User = d.User
	}
	if c.WebAddr == "" {
		c.WebAddr = d.WebAddr
	}
	return c
}

// Default is a new installation's configuration.
func Default() Config {
	return Config{Bin: DefaultBin, Home: DefaultHome, User: DefaultUser, WebAddr: DefaultWebAddr}
}

var (
	userRE = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	safeRE = regexp.MustCompile(`^[A-Za-z0-9._/:\[\]%-]+$`)
)

// Validate refuses what the unit file could not carry safely.
func (c Config) Validate() error {
	for _, p := range []struct{ name, v string }{{"bin", c.Bin}, {"home", c.Home}} {
		if !path.IsAbs(p.v) || path.Clean(p.v) != p.v || !safeRE.MatchString(p.v) {
			return fmt.Errorf("--%s must be a clean absolute path without spaces or quotes: %q", p.name, p.v)
		}
	}
	if isSystemDir(c.Home) {
		return fmt.Errorf("--home %s is a system folder; use a folder of its own, such as %s", c.Home, DefaultHome)
	}
	if !userRE.MatchString(c.User) || c.User == "root" {
		return fmt.Errorf("--user must be a system user name other than root: %q", c.User)
	}
	if !safeRE.MatchString(c.WebAddr) {
		return fmt.Errorf("--web-addr must be address:port or interface:port: %q", c.WebAddr)
	}
	if _, port, err := net.SplitHostPort(c.WebAddr); err != nil || port == "" {
		return fmt.Errorf("--web-addr must be address:port or interface:port: %q", c.WebAddr)
	}
	return nil
}

func isSystemDir(p string) bool {
	switch p {
	case "/", "/bin", "/boot", "/dev", "/etc", "/home", "/lib", "/lib64", "/opt", "/proc", "/root", "/run", "/sbin", "/srv", "/sys", "/tmp", "/usr", "/usr/local", "/var", "/var/lib":
		return true
	}
	return false
}

// Loopback says whether the web UI address is reachable only from this
// machine (no password needed to keep strangers out; an SSH tunnel or a
// reverse proxy reaches it).
func Loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Unit is the systemd unit for c.
func Unit(c Config) string {
	return marker + `
[Unit]
Description=Linker proxy (web UI on ` + c.WebAddr + `)
Documentation=https://github.com/chenhg5/linker/blob/main/docs/linux-server.md
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=` + c.User + `
Group=` + c.User + `
ExecStart=` + c.Bin + ` --home ` + c.Home + ` daemon run --web-addr ` + c.WebAddr + ` --server
Restart=on-failure
RestartSec=5
UMask=0077
Environment=HOME=` + c.Home + `
WorkingDirectory=` + c.Home + `

# Hardening: the daemon needs its home, the network and nothing else.
NoNewPrivileges=yes
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ReadWritePaths=` + c.Home + `
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service

[Install]
WantedBy=multi-user.target
`
}

// ParseUnit reads the configuration back from a unit Linker wrote; ok is
// false for any other file.
func ParseUnit(text string) (c Config, ok bool) {
	if !strings.HasPrefix(text, marker) {
		return Config{}, false
	}
	for _, line := range strings.Split(text, "\n") {
		k, v, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found {
			continue
		}
		switch k {
		case "User":
			c.User = v
		case "ExecStart":
			f := strings.Fields(v)
			if len(f) > 0 {
				c.Bin = f[0]
			}
			for i := 0; i+1 < len(f); i++ {
				switch f[i] {
				case "--home":
					c.Home = f[i+1]
				case "--web-addr":
					c.WebAddr = f[i+1]
				}
			}
		}
	}
	return c, c.Bin != "" && c.Home != "" && c.User != "" && c.WebAddr != ""
}

// ErrPasswordRequired: the web UI would listen beyond this machine with no
// password set.
var ErrPasswordRequired = errors.New("the web UI listens beyond this machine, so it needs a password")

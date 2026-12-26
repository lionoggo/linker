package sysproxy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// On Linux the desktop environment owns the proxy setting: GNOME and the
// desktops built on its settings (Unity, Budgie, Cinnamon, MATE, Pantheon)
// keep it in GSettings (org.gnome.system.proxy), KDE Plasma in kioslaverc.
// Apps that follow the desktop (browsers, most GTK and Qt apps) pick it up;
// command-line tools read http_proxy instead and are not affected.

// runner runs a command and returns its standard output; tests replace it.
var runner = func(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("%s %s: %v", name, strings.Join(args, " "), err)
	}
	return string(out), nil
}

// lookPath finds a program; tests replace it.
var lookPath = exec.LookPath

type backend interface {
	enable(host string, port int) error
	disable() error
	get() (Status, error)
}

// desktop returns the lower-cased names in XDG_CURRENT_DESKTOP (it may hold
// several, e.g. "ubuntu:GNOME").
func desktop() []string {
	v := os.Getenv("XDG_CURRENT_DESKTOP")
	if v == "" {
		v = os.Getenv("DESKTOP_SESSION")
	}
	var out []string
	for _, d := range strings.Split(v, ":") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			out = append(out, d)
		}
	}
	return out
}

var gnomeFamily = []string{"gnome", "unity", "budgie", "budgie-desktop", "x-cinnamon", "cinnamon", "mate", "pantheon", "ubuntu", "pop", "cosmic"}

// backends picks what to change for this session: KDE first when running
// Plasma (GTK apps there still read GSettings, so that is set too when
// available), GSettings for GNOME-family desktops.
func backends() ([]backend, error) {
	ds := desktop()
	has := func(names ...string) bool {
		for _, d := range ds {
			for _, n := range names {
				if d == n {
					return true
				}
			}
		}
		return false
	}
	var out []backend
	if has("kde", "plasma") {
		if k, ok := newKDE(); ok {
			out = append(out, k)
		}
	}
	if g, ok := newGNOME(); ok && (len(out) > 0 || has(gnomeFamily...)) {
		out = append(out, g)
	}
	if len(out) == 0 {
		name := strings.Join(ds, ":")
		if name == "" {
			name = "none detected"
		}
		return nil, fmt.Errorf("%w (desktop: %s; Linker sets it on GNOME and KDE Plasma): set the proxy in your desktop's network settings to 127.0.0.1 and Linker's port, or turn on enhanced mode, which needs no proxy setting", ErrUnsupported, name)
	}
	return out, nil
}

func enable(host string, port int) error {
	bs, err := backends()
	if err != nil {
		return err
	}
	for _, b := range bs {
		if err := b.enable(host, port); err != nil {
			return err
		}
	}
	return nil
}

func disable() error {
	bs, err := backends()
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range bs {
		errs = append(errs, b.disable())
	}
	return errors.Join(errs...)
}

func get() (Status, error) {
	bs, err := backends()
	if err != nil {
		return Status{}, err
	}
	return bs[0].get()
}

// GNOME: gsettings org.gnome.system.proxy.

type gnome struct{ gsettings string }

const gnomeSchema = "org.gnome.system.proxy"

func newGNOME() (backend, bool) {
	p, err := lookPath("gsettings")
	if err != nil {
		return nil, false
	}
	out, err := runner(p, "list-schemas")
	if err != nil || !containsLine(out, gnomeSchema) {
		return nil, false
	}
	return gnome{p}, true
}

func containsLine(out, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) == want {
			return true
		}
	}
	return false
}

func (g gnome) set(schema, key, value string) error {
	_, err := runner(g.gsettings, "set", schema, key, value)
	return err
}

func (g gnome) read(schema, key string) (string, error) {
	out, err := runner(g.gsettings, "get", schema, key)
	return strings.TrimSpace(out), err
}

// gvString quotes s as a GVariant string.
func gvString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

func (g gnome) enable(host string, port int) error {
	var ignore []string
	for _, b := range Bypass {
		if b == "<local>" {
			continue
		}
		ignore = append(ignore, gvString(b))
	}
	for _, kind := range []string{"http", "https", "socks"} {
		schema := gnomeSchema + "." + kind
		if err := g.set(schema, "host", gvString(host)); err != nil {
			return err
		}
		if err := g.set(schema, "port", strconv.Itoa(port)); err != nil {
			return err
		}
	}
	if err := g.set(gnomeSchema, "ignore-hosts", "["+strings.Join(ignore, ", ")+"]"); err != nil {
		return err
	}
	return g.set(gnomeSchema, "mode", "'manual'")
}

func (g gnome) disable() error { return g.set(gnomeSchema, "mode", "'none'") }

func (g gnome) get() (Status, error) {
	mode, err := g.read(gnomeSchema, "mode")
	if err != nil {
		return Status{}, err
	}
	if mode != "'manual'" {
		return Status{}, nil
	}
	host, err := g.read(gnomeSchema+".http", "host")
	if err != nil {
		return Status{}, err
	}
	port, err := g.read(gnomeSchema+".http", "port")
	if err != nil {
		return Status{}, err
	}
	host = strings.Trim(host, "'")
	if host == "" {
		return Status{}, nil
	}
	return Status{Enabled: true, Server: host + ":" + port}, nil
}

// KDE Plasma: [Proxy Settings] in kioslaverc, then a D-Bus signal so
// running apps re-read it.

type kde struct{ write, read string }

func newKDE() (backend, bool) {
	for _, v := range []string{"6", "5"} {
		w, err1 := lookPath("kwriteconfig" + v)
		r, err2 := lookPath("kreadconfig" + v)
		if err1 == nil && err2 == nil {
			return kde{w, r}, true
		}
	}
	return nil, false
}

func (k kde) set(key, value string) error {
	_, err := runner(k.write, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key, value)
	return err
}

func (k kde) value(key string) (string, error) {
	out, err := runner(k.read, "--file", "kioslaverc", "--group", "Proxy Settings", "--key", key)
	return strings.TrimSpace(out), err
}

// notify asks KIO to re-read the settings; without a session bus (or with
// no KDE app running) there is nobody to tell, which is fine.
func (kde) notify() {
	if p, err := lookPath("dbus-send"); err == nil {
		_, _ = runner(p, "--type=signal", "/KIO/Scheduler", "org.kde.KIO.Scheduler.reparseSlaveConfiguration", "string:")
	}
}

func (k kde) enable(host string, port int) error {
	addr := fmt.Sprintf("%s %d", host, port) // KIO's "host port" form
	var noProxy []string
	for _, b := range Bypass {
		if b != "<local>" {
			noProxy = append(noProxy, b)
		}
	}
	for key, v := range map[string]string{
		"httpProxy":  "http://" + addr,
		"httpsProxy": "http://" + addr,
		"socksProxy": "socks://" + addr,
		"NoProxyFor": strings.Join(noProxy, ","),
	} {
		if err := k.set(key, v); err != nil {
			return err
		}
	}
	if err := k.set("ProxyType", "1"); err != nil { // 1: manual
		return err
	}
	k.notify()
	return nil
}

func (k kde) disable() error {
	if err := k.set("ProxyType", "0"); err != nil { // 0: none
		return err
	}
	k.notify()
	return nil
}

func (k kde) get() (Status, error) {
	t, err := k.value("ProxyType")
	if err != nil {
		return Status{}, err
	}
	if t != "1" {
		return Status{}, nil
	}
	v, err := k.value("httpProxy")
	if err != nil {
		return Status{}, err
	}
	if _, rest, ok := strings.Cut(v, "://"); ok {
		v = rest
	}
	if i := strings.LastIndexAny(v, " :"); i > 0 {
		v = v[:i] + ":" + v[i+1:]
	}
	if v == "" {
		return Status{}, nil
	}
	return Status{Enabled: true, Server: v}, nil
}

func effective() (Proxies, error) {
	st, err := get()
	return fromStatus(st), err
}

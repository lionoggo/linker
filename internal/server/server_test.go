package server

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// fakeSystem is a machine in memory; it records what was done.
type fakeSystem struct {
	root, systemd bool
	users         map[string]bool
	files         map[string]string
	ran           []string
	passwords     map[string]string
	failOn        string
}

func newFake() *fakeSystem {
	return &fakeSystem{root: true, systemd: true, users: map[string]bool{}, files: map[string]string{"/usr/sbin/nologin": ""}, passwords: map[string]string{}}
}

func (f *fakeSystem) Root() bool                  { return f.root }
func (f *fakeSystem) Systemd() bool               { return f.systemd }
func (f *fakeSystem) UserExists(name string) bool { return f.users[name] }
func (f *fakeSystem) Exists(p string) bool {
	if _, ok := f.files[p]; ok {
		return true
	}
	for k := range f.files {
		if strings.HasPrefix(k, p+"/") {
			return true
		}
	}
	return false
}
func (f *fakeSystem) ReadFile(p string) ([]byte, error) {
	if v, ok := f.files[p]; ok {
		return []byte(v), nil
	}
	return nil, os.ErrNotExist
}
func (f *fakeSystem) do(s string) error {
	f.ran = append(f.ran, s)
	if f.failOn != "" && strings.HasPrefix(s, f.failOn) {
		return errors.New("failed")
	}
	return nil
}
func (f *fakeSystem) WriteFile(p string, data []byte, _ os.FileMode) error {
	f.files[p] = string(data)
	return f.do("write " + p)
}
func (f *fakeSystem) InstallBinary(src, dst string) error {
	f.files[dst] = "bin"
	return f.do("install " + src + " " + dst)
}
func (f *fakeSystem) MakeHome(dir, user string) error {
	f.files[dir+"/.keep"] = ""
	return f.do("home " + dir + " " + user)
}
func (f *fakeSystem) SetWebPassword(home, pw string) error {
	f.files[home+"/web-password"] = "hash"
	f.passwords[home] = pw
	return f.do("password " + home)
}
func (f *fakeSystem) Remove(p string) error {
	delete(f.files, p)
	return f.do("rm " + p)
}
func (f *fakeSystem) RemoveAll(p string) error {
	for k := range f.files {
		if k == p || strings.HasPrefix(k, p+"/") {
			delete(f.files, k)
		}
	}
	return f.do("rm -r " + p)
}
func (f *fakeSystem) Run(name string, args ...string) (string, error) {
	cmd := strings.Join(append([]string{name}, args...), " ")
	if name == "useradd" {
		f.users[args[len(args)-1]] = true
	}
	if name == "userdel" {
		delete(f.users, args[0])
	}
	return "", f.do(cmd)
}

func dos(p Plan) []string {
	var out []string
	for _, s := range p.Steps {
		out = append(out, s.Do)
	}
	return out
}

func TestUnit(t *testing.T) {
	u := Unit(Default())
	for _, want := range []string{
		"User=linker\n",
		"ExecStart=/usr/local/bin/linker --home /var/lib/linker daemon run --web-addr 0.0.0.0:9099 --server\n",
		"Restart=on-failure\n",
		"NoNewPrivileges=yes\n",
		"ProtectSystem=strict\n",
		"ReadWritePaths=/var/lib/linker\n",
		"CapabilityBoundingSet=\n",
		"UMask=0077\n",
		"WantedBy=multi-user.target\n",
	} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q", want)
		}
	}
	c, ok := ParseUnit(u)
	if !ok || c != Default() {
		t.Fatalf("parse back: %+v %v", c, ok)
	}
	if _, ok := ParseUnit("[Unit]\nDescription=someone else's\n"); ok {
		t.Fatal("a foreign unit parsed as Linker's")
	}
}

func TestValidate(t *testing.T) {
	bad := []Config{
		{Bin: "linker", Home: DefaultHome, User: "linker", WebAddr: DefaultWebAddr},
		{Bin: DefaultBin, Home: "/var/lib/my linker", User: "linker", WebAddr: DefaultWebAddr},
		{Bin: DefaultBin, Home: "/etc", User: "linker", WebAddr: DefaultWebAddr},
		{Bin: DefaultBin, Home: DefaultHome, User: "root", WebAddr: DefaultWebAddr},
		{Bin: DefaultBin, Home: DefaultHome, User: "Bad User", WebAddr: DefaultWebAddr},
		{Bin: DefaultBin, Home: DefaultHome, User: "linker", WebAddr: "9099"},
		{Bin: DefaultBin, Home: DefaultHome, User: "linker", WebAddr: "0.0.0.0:9099 --evil"},
	}
	for _, c := range bad {
		if c.Validate() == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	for _, c := range []Config{Default(), {Bin: "/opt/linker/linker", Home: "/srv/linker", User: "proxy", WebAddr: "eth0:9099"}, {Bin: DefaultBin, Home: DefaultHome, User: "linker", WebAddr: "[::1]:9099"}} {
		if err := c.Validate(); err != nil {
			t.Errorf("refused %+v: %v", c, err)
		}
	}
}

func TestLoopback(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:9099": true, "localhost:9099": true, "[::1]:9099": true, "0.0.0.0:9099": false, "192.168.1.2:9099": false, "eth0:9099": false, "[::]:9099": false} {
		if Loopback(addr) != want {
			t.Errorf("Loopback(%s) = %v", addr, !want)
		}
	}
}

func TestInstallNeedsPasswordBeyondLoopback(t *testing.T) {
	sys := newFake()
	if _, err := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker"}); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("no password on 0.0.0.0: %v", err)
	}
	// Loopback needs none, and warns of nothing.
	p, err := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Config: Config{WebAddr: "127.0.0.1:9099"}})
	if err != nil || len(p.Warnings) != 0 || p.PasswordSet {
		t.Fatalf("loopback: %v %+v", err, p)
	}
	// A password set before is enough.
	sys.files[DefaultHome+"/web-password"] = "hash"
	if p, err = PlanInstall(sys, InstallRequest{Exe: "/tmp/linker"}); err != nil || !p.PasswordSet {
		t.Fatalf("existing password: %v", err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "plain HTTP") {
		t.Fatalf("no plain-HTTP warning: %v", p.Warnings)
	}
}

func TestFreshInstall(t *testing.T) {
	sys := newFake()
	p, err := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Password: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"create user", "prepare home", "install binary", "set web password", "write unit", "reload systemd", "enable", "start"}
	if strings.Join(dos(p), ",") != strings.Join(want, ",") || p.Upgrade {
		t.Fatalf("steps %v", dos(p))
	}
	if len(sys.ran) != 0 {
		t.Fatalf("planning changed the system: %v", sys.ran)
	}
	if err := Execute(sys, p); err != nil {
		t.Fatal(err)
	}
	if !sys.users["linker"] || sys.passwords[DefaultHome] != "s3cret" || sys.files[UnitPath] != Unit(Default()) {
		t.Fatalf("not installed: %v", sys.ran)
	}
	for _, s := range sys.ran {
		if strings.Contains(s, "s3cret") {
			t.Fatal("the password reached a command line")
		}
	}
	if sys.ran[0] != "useradd --system --user-group --home-dir /var/lib/linker --no-create-home --shell /usr/sbin/nologin linker" {
		t.Fatalf("useradd: %s", sys.ran[0])
	}
	if got := sys.ran[len(sys.ran)-1]; got != "systemctl restart linker.service" {
		t.Fatalf("last: %s", got)
	}
}

// Reinstalling upgrades in place and keeps the settings not given again.
func TestUpgradeKeepsSettings(t *testing.T) {
	sys := newFake()
	custom := Config{Home: "/srv/linker", User: "proxy", WebAddr: "127.0.0.1:9100"}
	p, err := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Config: custom})
	if err != nil {
		t.Fatal(err)
	}
	if err := Execute(sys, p); err != nil {
		t.Fatal(err)
	}
	sys.ran = nil
	p, err = PlanInstall(sys, InstallRequest{Exe: "/tmp/new/linker"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Upgrade || p.Config.Home != "/srv/linker" || p.Config.User != "proxy" || p.Config.WebAddr != "127.0.0.1:9100" {
		t.Fatalf("upgrade lost settings: %+v", p)
	}
	if strings.Join(dos(p), ",") != "prepare home,install binary,write unit,reload systemd,enable,restart" {
		t.Fatalf("upgrade steps %v", dos(p))
	}
	// A flag given again wins.
	p, _ = PlanInstall(sys, InstallRequest{Exe: "/tmp/new/linker", Config: Config{WebAddr: "127.0.0.1:9200"}})
	if p.Config.WebAddr != "127.0.0.1:9200" || p.Config.Home != "/srv/linker" {
		t.Fatalf("flag: %+v", p.Config)
	}
	// Running the installed binary copies nothing.
	p, _ = PlanInstall(sys, InstallRequest{Exe: DefaultBin})
	for _, d := range dos(p) {
		if d == "install binary" {
			t.Fatal("copied the binary onto itself")
		}
	}
}

func TestInstallRefusals(t *testing.T) {
	sys := newFake()
	sys.systemd = false
	if !errors.Is(NeedSystemd(sys), ErrNoSystemd) {
		t.Fatal("no systemd not noticed")
	}
	sys = newFake()
	sys.files[UnitPath] = "[Unit]\nDescription=mine\n"
	if _, err := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Password: "x"}); err == nil {
		t.Fatal("replaced a foreign unit")
	}
}

func TestExecuteStopsAtFailure(t *testing.T) {
	sys := newFake()
	p, _ := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Password: "x"})
	sys.failOn = "systemctl daemon-reload"
	err := Execute(sys, p)
	if err == nil || !strings.Contains(err.Error(), "reload systemd") {
		t.Fatalf("err %v", err)
	}
	for _, s := range sys.ran {
		if strings.HasPrefix(s, "systemctl enable") {
			t.Fatal("went on after a failure")
		}
	}
}

func TestUninstall(t *testing.T) {
	sys := newFake()
	if _, err := PlanUninstall(sys, UninstallRequest{}); err == nil {
		t.Fatal("uninstalled nothing")
	}
	sys.files[UnitPath] = "[Unit]\n"
	if _, err := PlanUninstall(sys, UninstallRequest{}); err == nil {
		t.Fatal("removed a foreign unit")
	}

	sys = newFake()
	p, _ := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Password: "x"})
	_ = Execute(sys, p)
	p, err := PlanUninstall(sys, UninstallRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(dos(p), ",") != "stop and disable,remove unit,reload systemd,remove binary" || len(p.Warnings) != 1 {
		t.Fatalf("keep: %v %v", dos(p), p.Warnings)
	}
	p, _ = PlanUninstall(sys, UninstallRequest{Purge: true})
	if strings.Join(dos(p), ",") != "stop and disable,remove unit,reload systemd,remove binary,remove home,remove user" {
		t.Fatalf("purge: %v", dos(p))
	}
	if err := Execute(sys, p); err != nil {
		t.Fatal(err)
	}
	if sys.Exists(UnitPath) || sys.Exists(DefaultHome) || sys.users["linker"] || sys.Exists(DefaultBin) {
		t.Fatalf("left behind: %v %v", sys.files, sys.users)
	}
}

func TestStatus(t *testing.T) {
	sys := newFake()
	if GetStatus(sys).Installed {
		t.Fatal("installed before install")
	}
	p, _ := PlanInstall(sys, InstallRequest{Exe: "/tmp/linker", Password: "x"})
	_ = Execute(sys, p)
	st := GetStatus(sys)
	if !st.Installed || st.WebAddr != DefaultWebAddr || st.PasswordSet == nil || !*st.PasswordSet {
		t.Fatalf("%+v", st)
	}
	if v := parseVersion(`{"version": "v0.3.14"}`); v != "v0.3.14" {
		t.Fatalf("version %q", v)
	}
}

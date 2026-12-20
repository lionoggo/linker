package daemon

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// spyProxy records where the system proxy was pointed.
type spyProxy struct{ ports *[]int }

func (p spyProxy) Enable(_ string, port int) error { *p.ports = append(*p.ports, port); return nil }
func (spyProxy) Disable() error                    { return nil }
func (spyProxy) Get() (sysproxy.Status, error)     { return sysproxy.Status{}, nil }

func portsService(t *testing.T) (*Service, *[]int) {
	t.Helper()
	var ports []int
	on := true
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: spyProxy{&ports}})
	if err != nil {
		t.Fatal(err)
	}
	return s, &ports
}

// The SOCKS and HTTP ports: set by PATCH, kept by a PUT that leaves them
// out (an older client), turned off by "", refused when they clash or
// are not an address; a dry run changes nothing; the system proxy stays
// on the main port and follows it when it moves.
func TestExtraPortsSettings(t *testing.T) {
	s, ports := portsService(t)
	if _, _, err := net.SplitHostPort(s.Settings().Listen); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.st.SystemProxy = true
	s.mu.Unlock()
	if len(*ports) != 0 {
		t.Fatalf("system proxy applied before any listen change: %v", *ports)
	}
	socks, httpL := "127.0.0.1:17892", "127.0.0.1:17893"
	if _, err := s.PatchSettings(api.SettingsPatch{SOCKSListen: &socks, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if got := s.Settings().SOCKSListen; got == nil || *got != "" {
		t.Fatalf("a dry run saved: %v", got)
	}
	if _, err := s.PatchSettings(api.SettingsPatch{SOCKSListen: &socks, HTTPListen: &httpL}); err != nil {
		t.Fatal(err)
	}
	if st := s.Settings(); *st.SOCKSListen != socks || *st.HTTPListen != httpL {
		t.Fatalf("settings %v %v", *st.SOCKSListen, *st.HTTPListen)
	}
	if len(*ports) != 0 {
		t.Fatalf("changing SOCKS/HTTP ports reapplied the system proxy: %v", *ports)
	}
	// An older client's PUT, without the new fields, keeps them.
	old := s.Settings()
	old.SOCKSListen, old.HTTPListen = nil, nil
	old.TestURL = "https://example.com/generate_204"
	if _, err := s.SetSettings(old); err != nil {
		t.Fatal(err)
	}
	if st := s.Settings(); *st.SOCKSListen != socks || *st.HTTPListen != httpL {
		t.Fatal("a PUT without them cleared them")
	}
	if len(*ports) != 0 {
		t.Fatalf("an unchanged listen reapplied the system proxy: %v", *ports)
	}
	// Refused: a clash with another of Linker's ports, or a bad address.
	for _, c := range []struct {
		p    api.SettingsPatch
		code string
	}{
		{api.SettingsPatch{HTTPListen: &socks}, api.ReasonListenConflict},
		{api.SettingsPatch{SOCKSListen: ptrTo("0.0.0.0:" + strings.Split(s.Settings().Listen, ":")[1])}, api.ReasonListenConflict},
		{api.SettingsPatch{SOCKSListen: ptrTo("7892")}, api.ReasonListenInvalid},
		{api.SettingsPatch{HTTPListen: ptrTo("example.com:80")}, api.ReasonListenInvalid},
	} {
		_, err := s.PatchSettings(c.p)
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeBadRequest || ae.ReasonCode != c.code {
			t.Errorf("%+v: %v", c.p, err)
		}
	}
	// An empty host is the loopback address; a name is refused; with LAN
	// access off, an address off this computer is refused.
	if _, err := s.PatchSettings(api.SettingsPatch{HTTPListen: ptrTo(":17894")}); err != nil {
		t.Fatal(err)
	}
	if got := *s.Settings().HTTPListen; got != "127.0.0.1:17894" {
		t.Fatalf("empty host: %q", got)
	}
	for _, c := range []struct {
		p    api.SettingsPatch
		code string
	}{
		{api.SettingsPatch{HTTPListen: ptrTo("localhost:17895")}, api.ReasonListenInvalid},
		{api.SettingsPatch{HTTPListen: ptrTo("0.0.0.0:17895")}, api.ReasonListenNotLocal},
		{api.SettingsPatch{SOCKSListen: ptrTo("192.168.1.5:17895")}, api.ReasonListenNotLocal},
	} {
		_, err := s.PatchSettings(c.p)
		var ae *api.Error
		if !errors.As(err, &ae) || ae.ReasonCode != c.code {
			t.Errorf("%+v: %v", c.p, err)
		}
	}
	// With LAN access on, any address is accepted (it listens on every
	// interface anyway); turning LAN access off then is refused while one
	// is off loopback.
	on := true
	if _, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &on, HTTPListen: ptrTo("0.0.0.0:17895")}); err != nil {
		t.Fatal(err)
	}
	if len(*ports) != 0 {
		t.Fatalf("turning LAN access on reapplied the system proxy: %v", *ports)
	}
	off := false
	if _, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &off}); err == nil {
		t.Fatal("LAN access turned off with 0.0.0.0 still set")
	}
	if _, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &off, HTTPListen: ptrTo("127.0.0.1:17893")}); err != nil {
		t.Fatal(err)
	}
	// The main port moves: the system proxy follows it.
	if _, err := s.PatchSettings(api.SettingsPatch{Listen: ptrTo("127.0.0.1:17899")}); err != nil {
		t.Fatal(err)
	}
	if len(*ports) != 1 || (*ports)[0] != 17899 {
		t.Fatalf("system proxy: %v", *ports)
	}
	// "" turns one off.
	if _, err := s.PatchSettings(api.SettingsPatch{SOCKSListen: ptrTo("")}); err != nil {
		t.Fatal(err)
	}
	if st := s.Settings(); *st.SOCKSListen != "" || *st.HTTPListen != httpL {
		t.Fatal("not turned off")
	}
}

// A start failing on a busy SOCKS port names that setting and a free
// port that is not another of Linker's.
func TestBusySOCKSPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	addr := busy.Addr().String()
	on := false
	s, err := New(Config{Home: t.TempDir(), Core: busyCore{fakeCore: fakeCore{on: &on}, addr: addr}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.SOCKSListen = addr
	_, port, _ := net.SplitHostPort(addr)
	// The next port is the HTTP one: the free port skips it.
	next := net.JoinHostPort("127.0.0.1", fmtPort(port, 1))
	s.prof.HTTPListen = next
	_, err = s.Start(api.StartRequest{})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.StartIssue == nil || ae.StartIssue.Setting != "socks_listen" || ae.StartIssue.Listen != addr {
		t.Fatalf("start error: %#v", err)
	}
	if free := ae.StartIssue.FreeListen; free == "" || free == next || !strings.Contains(ae.Suggestion, "--socks-listen "+free) {
		t.Fatalf("free %q, suggestion %q", free, ae.Suggestion)
	}
	if st := s.Status(); st.StartIssue == nil || st.StartIssue.Setting != "socks_listen" {
		t.Fatalf("status: %+v", st.StartIssue)
	}
	s.prof.SOCKSListen = ae.StartIssue.FreeListen
	if st := s.Status(); st.StartIssue != nil {
		t.Fatal("the advice stayed after the port changed")
	}
}

func fmtPort(port string, add int) string {
	n := 0
	for _, c := range port {
		n = n*10 + int(c-'0')
	}
	return strconv.Itoa(n + add)
}

// IPv6 and the enhanced-mode options: GET gives the values in force;
// saving the defaults (as the Settings page does with every save) leaves
// the profile without them; bad values are refused as invalid with their
// reason; a PUT that leaves them out keeps them.
func TestIPv6AndTUNSettings(t *testing.T) {
	s, _ := portsService(t)
	st := s.Settings()
	if !*st.IPv6 || *st.TUNStack != "mixed" || *st.TUNMTU != 0 || !*st.TUNStrictRoute {
		t.Fatalf("defaults: %v %v %v %v", *st.IPv6, *st.TUNStack, *st.TUNMTU, *st.TUNStrictRoute)
	}
	before, _ := s.prof.Marshal()
	if _, err := s.SetSettings(st); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.prof.Marshal(); string(after) != string(before) {
		t.Fatalf("saving the defaults changed the profile:\n%s\nwas\n%s", after, before)
	}
	off := false
	if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &off, TUNStack: ptrTo("gvisor"), TUNMTU: ptrTo(1500), TUNStrictRoute: &off}); err != nil {
		t.Fatal(err)
	}
	if p := s.prof; !p.IPv6Off() || p.TUNStack != "gvisor" || p.TUNMTU != 1500 || p.TUNStrictRoute == nil || *p.TUNStrictRoute {
		t.Fatalf("profile: %v %q %d %v", p.IPv6, p.TUNStack, p.TUNMTU, p.TUNStrictRoute)
	}
	old := s.Settings()
	old.IPv6, old.TUNStack, old.TUNMTU, old.TUNStrictRoute = nil, nil, nil, nil
	if _, err := s.SetSettings(old); err != nil {
		t.Fatal(err)
	}
	if !s.prof.IPv6Off() || s.prof.TUNStack != "gvisor" {
		t.Fatal("a PUT without them cleared them")
	}
	for _, c := range []struct {
		p    api.SettingsPatch
		code string
	}{
		{api.SettingsPatch{TUNMTU: ptrTo(1000)}, api.ReasonTUNMTU},
		{api.SettingsPatch{TUNMTU: ptrTo(9001)}, api.ReasonTUNMTU},
		{api.SettingsPatch{TUNStack: ptrTo("lwip")}, api.ReasonTUNStack},
	} {
		_, err := s.PatchSettings(c.p)
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeInvalid || ae.ReasonCode != c.code {
			t.Errorf("%+v: %v", c.p, err)
		}
	}
	if _, err := s.PatchSettings(api.SettingsPatch{TUNMTU: ptrTo(1000)}); err != nil {
		var ae *api.Error
		if errors.As(err, &ae) && (ae.ReasonArgs["min"] != "1280" || ae.ReasonArgs["max"] != "9000" || ae.ReasonArgs["value"] != "1000") {
			t.Fatalf("args %v", ae.ReasonArgs)
		}
	}
	// Back to the defaults: absent again.
	on := true
	if _, err := s.PatchSettings(api.SettingsPatch{IPv6: &on, TUNStack: ptrTo("mixed"), TUNMTU: ptrTo(0), TUNStrictRoute: &on}); err != nil {
		t.Fatal(err)
	}
	if p := s.prof; p.IPv6 != nil || p.TUNStack != "" || p.TUNMTU != 0 || p.TUNStrictRoute != nil {
		t.Fatalf("defaults not absent: %v %q %d %v", p.IPv6, p.TUNStack, p.TUNMTU, p.TUNStrictRoute)
	}
}

// The Fake IP filter: set and replaced whole by PATCH, kept by a PUT that
// leaves it out, refused with a reason for a bad entry, an unknown rule
// list or too many entries.
func TestFakeIPFilterSettings(t *testing.T) {
	s, _ := portsService(t)
	list := []string{"+.corp.example", "time.apple.com"}
	if _, err := s.PatchSettings(api.SettingsPatch{FakeIPFilter: &list}); err != nil {
		t.Fatal(err)
	}
	if got := *s.Settings().FakeIPFilter; strings.Join(got, ",") != "+.corp.example,time.apple.com" {
		t.Fatalf("saved %v", got)
	}
	old := s.Settings()
	old.FakeIPFilter = nil
	if _, err := s.SetSettings(old); err != nil {
		t.Fatal(err)
	}
	if len(s.prof.FakeIPFilter) != 2 {
		t.Fatal("a PUT without it cleared it")
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = "n" + strconv.Itoa(i) + ".example.com"
	}
	for _, c := range []struct {
		list []string
		code string
		arg  string
	}{
		{[]string{"exa mple"}, api.ReasonFakeIPFilterEntry, "exa mple"},
		{[]string{"rule-set:nope"}, api.ReasonFakeIPFilterRuleSet, "nope"},
		{many, api.ReasonFakeIPFilterTooMany, "501"},
	} {
		_, err := s.PatchSettings(api.SettingsPatch{FakeIPFilter: &c.list})
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeInvalid || ae.ReasonCode != c.code {
			t.Fatalf("%s: %v", c.code, err)
		}
		if !strings.Contains(strings.Join([]string{ae.ReasonArgs["entry"], ae.ReasonArgs["name"], ae.ReasonArgs["count"]}, " "), c.arg) {
			t.Fatalf("%s args %v", c.code, ae.ReasonArgs)
		}
	}
	empty := []string{}
	if _, err := s.PatchSettings(api.SettingsPatch{FakeIPFilter: &empty}); err != nil || len(s.prof.FakeIPFilter) != 0 {
		t.Fatalf("clear: %v %v", err, s.prof.FakeIPFilter)
	}
}

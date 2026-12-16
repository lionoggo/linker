package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/secretstore"
)

// tailnetFake is a core with a tailnet: peers, an exit node, a Taildrop
// inbox, and a record of what it was asked.
type tailnetFake struct {
	fakeCore
	mu       sync.Mutex
	starts   int
	cfg      []byte
	st       core.TailnetStatus
	exitSets []string
	logouts  int
	inbox    core.TaildropInbox
	deleted  []string
	canceled []string
	sent     map[string]string // name -> peer ID
}

func newTailnetFake() *tailnetFake {
	on := false
	return &tailnetFake{fakeCore: fakeCore{on: &on}, st: core.TailnetStatus{
		Policy: "TAILNET", State: core.TailnetRunning, MagicDNSSuffix: "tn.test",
		Self: &core.TailnetPeer{ID: "self", DNSName: "linker.tn.test", IPs: []string{"100.64.0.1"}},
		Peers: []core.TailnetPeer{
			{ID: "nA", HostName: "exit", DNSName: "exit.tn.test", IPs: []string{"100.64.0.2"}, Online: true, ExitNodeOption: true},
			{ID: "nB", HostName: "laptop", DNSName: "laptop.tn.test", IPs: []string{"100.64.0.3"}, Online: true},
			{ID: "nC", HostName: "sleepy", DNSName: "sleepy.tn.test", IPs: []string{"100.64.0.4"}},
		}}, inbox: core.TaildropInbox{Files: []core.TaildropFile{}}, sent: map[string]string{}}
}

func (f *tailnetFake) Start(cfg []byte) error {
	f.mu.Lock()
	f.starts++
	f.cfg = cfg
	f.mu.Unlock()
	return f.fakeCore.Start(cfg)
}

func (f *tailnetFake) Check([]byte) error { return nil }

func (f *tailnetFake) SupportsTailnet() bool { return true }

func (f *tailnetFake) TailnetStatus(context.Context) (core.TailnetStatus, error) {
	if !f.Running() {
		return core.TailnetStatus{}, core.ErrNotRunning
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st, nil
}

func (f *tailnetFake) TailnetSetExitNode(_ context.Context, peer string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.exitSets = append(f.exitSets, peer)
	if peer == "" {
		f.st.ExitNode = nil
		return nil
	}
	p, err := core.FindPeer(f.st.Peers, peer)
	if err != nil {
		return err
	}
	f.st.ExitNode = &p
	return nil
}

func (f *tailnetFake) TailnetLogout(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logouts++
	f.st.State = core.TailnetNeedsLogin
	return nil
}

func (f *tailnetFake) TaildropInbox(context.Context) (core.TaildropInbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inbox, nil
}
func (f *tailnetFake) TaildropOpen(context.Context, string) (io.ReadCloser, int64, error) {
	return nil, 0, errors.New("no")
}
func (f *tailnetFake) TaildropDelete(name string) error {
	f.deleted = append(f.deleted, name)
	return nil
}
func (f *tailnetFake) TaildropCancel(sender, name string) error {
	f.canceled = append(f.canceled, sender+"/"+name)
	return nil
}
func (f *tailnetFake) TaildropSend(_ context.Context, peer, name string, _ int64, r io.Reader, _ func(int64)) error {
	b, _ := io.ReadAll(r)
	f.sent[name] = peer + ":" + string(b)
	return nil
}

const tailnetProfile = `
mode: rule
listen: 127.0.0.1:17990
tailscale:
  control_url: https://hs.example.test
  allow_local_ports: [18080]
rules: ["MATCH,DIRECT"]
`

func tailnetService(t *testing.T, yaml string) (*Service, *tailnetFake) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newTailnetFake()
	s, err := New(Config{Home: home, Core: f, SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	old := externalTailnet
	externalTailnet = func() string { return "" }
	t.Cleanup(func() { externalTailnet = old })
	return s, f
}

func endpointOf(t *testing.T, cfg []byte) map[string]any {
	t.Helper()
	var doc struct {
		Endpoints []map[string]any `json:"endpoints"`
	}
	if err := json.Unmarshal(cfg, &doc); err != nil {
		t.Fatal(err)
	}
	for _, e := range doc.Endpoints {
		if e["type"] == "tailscale" {
			return e
		}
	}
	t.Fatalf("no tailscale endpoint in %s", cfg)
	return nil
}

func TestTailnetNames(t *testing.T) {
	for in, want := range map[string]string{"TAILNET": "tailnet", "Home Net": "home-net", "--": "tailnet", "a_b.c": "a-b-c"} {
		if got := tailnetSlug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
	if n := tailnetSecretName(strings.Repeat("x", 90)); len(n) > 64 {
		t.Errorf("secret name too long: %q", n)
	}
}

func TestTailnetFoldersAndKey(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	// A check of another profile makes no folders.
	if _, err := s.CheckProfile(tailnetProfile); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.home, "tailscale")); !os.IsNotExist(err) {
		t.Fatalf("checking a profile made the tailnet folders: %v", err)
	}
	// Nor does a check-only build of the profile in force (a rule set's
	// check): it is not a start.
	s.mu.Lock()
	err := s.checkBuildLocked(nil)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.home, "tailscale")); !os.IsNotExist(err) {
		t.Fatalf("a check-only build made the tailnet folders: %v", err)
	}
	// Logging in with a key while Linker is off keeps it for the start.
	res, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{AuthKey: "tskey-auth-secret123"})
	if err != nil || res.State != "Stopped" {
		t.Fatalf("login while off: %+v, %v", res, err)
	}
	if v, ok, _ := s.secretsStore().Get(tailnetSecretName("TAILNET")); !ok || v != "tskey-auth-secret123" {
		t.Fatalf("key not saved: %q %v", v, ok)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	ep := endpointOf(t, f.cfg)
	state := filepath.Join(s.home, "tailscale", "tailnet", "state")
	if ep["state_directory"] != state || ep["taildrop_directory"] != filepath.Join(s.home, "tailscale", "tailnet", "taildrop") {
		t.Fatalf("folders: %v", ep)
	}
	if ep["auth_key"] != "tskey-auth-secret123" || ep["exit_node"] != nil {
		t.Fatalf("key %v, exit node %v (the exit node is set live, never compiled)", ep["auth_key"], ep["exit_node"])
	}
	for _, d := range []string{state, filepath.Join(s.home, "tailscale", "tailnet", "taildrop")} {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700) {
			t.Fatalf("%s: %v %v", d, fi, err)
		}
	}
	// The compiled config shown to people never has the key.
	shown, err := s.Compiled()
	if err != nil || strings.Contains(string(shown), "secret123") || !strings.Contains(string(shown), `"auth_key": "***"`) {
		t.Fatalf("compiled config shows the key: %v\n%s", err, shown)
	}
	// So does the log.
	s.logState.mu.Lock()
	rep := s.logState.secret
	s.logState.mu.Unlock()
	if got := redactLog("joined with tskey-auth-secret123", rep); strings.Contains(got, "secret123") {
		t.Fatalf("log shows the key: %q", got)
	}
	// A state with only the machine key (written before any login) is not
	// an identity: the key is still passed.
	if err := os.WriteFile(filepath.Join(state, "tailscaled.state"), []byte(`{"_machinekey":"bWs="}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.reconcileTailnet(t.Context())
	if _, err := s.Start(api.StartRequest{}); err != nil || endpointOf(t, f.cfg)["auth_key"] == nil || s.tn.key == "" {
		t.Fatalf("a node that never logged in lost its key: %v", err)
	}
	// Once the node has an identity, the key is deleted and not passed.
	if err := os.WriteFile(filepath.Join(state, "tailscaled.state"), []byte(`{"_machinekey":"bWs=","_current-profile":"cHJvZmlsZS0x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.reconcileTailnet(t.Context())
	if _, ok, _ := s.secretsStore().Get(tailnetSecretName("TAILNET")); ok || s.tn.key != "" {
		t.Fatal("the key is kept after the node joined")
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if ep := endpointOf(t, f.cfg); ep["auth_key"] != nil {
		t.Fatalf("a joined node got the key again: %v", ep["auth_key"])
	}
}

func TestTailnetLoginReloadsWithKey(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	f.st.State, f.st.AuthURL = core.TailnetNeedsLogin, "https://hs.example.test/register/abc"
	// Without a key: the login page.
	res, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{})
	if err != nil || res.AuthURL != f.st.AuthURL || res.SummaryCode != api.SumTailscaleLogin {
		t.Fatalf("login page: %+v, %v", res, err)
	}
	before := f.starts
	f.st.State, f.st.AuthURL = core.TailnetRunning, ""
	if _, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{AuthKey: "tskey-auth-again456"}); err != nil {
		t.Fatal(err)
	}
	if f.starts != before+1 || endpointOf(t, f.cfg)["auth_key"] != "tskey-auth-again456" {
		t.Fatalf("a key login restarts with the key: starts %d -> %d", before, f.starts)
	}
	// A dry run changes nothing.
	if res, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{AuthKey: "tskey-other", DryRun: true}); err != nil || !res.DryRun || s.tn.key != "tskey-auth-again456" {
		t.Fatalf("dry run: %+v %v", res, err)
	}
	// With a node here already, a key would never be used: refused, the
	// saved key kept, nothing restarted.
	state := s.tailnetStateDir("TAILNET")
	if err := os.WriteFile(filepath.Join(state, "tailscaled.state"), []byte(`{"_current-profile":"cHJvZmlsZS0x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	before = f.starts
	_, err = s.TailscaleLogin(t.Context(), api.TailscaleLogin{AuthKey: "tskey-ignored"})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeInvalid || !strings.Contains(ae.Suggestion, "logout") {
		t.Fatalf("key login with a node: %v", err)
	}
	if s.tn.key != "tskey-auth-again456" || f.starts != before {
		t.Fatalf("refused login changed the key %q or restarted (%d -> %d)", s.tn.key, before, f.starts)
	}
	// Without a key it is the login page, as before.
	if _, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{}); err != nil {
		t.Fatal(err)
	}
}

func TestTailnetLogout(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.TailscaleLogin(t.Context(), api.TailscaleLogin{AuthKey: "tskey-auth-bye789"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	state := s.tailnetStateDir("TAILNET")
	if err := os.WriteFile(filepath.Join(state, "tailscaled.state"), []byte(`{"_current-profile":"cHJvZmlsZS0x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.TailscaleLogout(t.Context(), api.TailscaleLogout{DryRun: true}); err != nil || !ch.Changed || !tailnetJoined(state) {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	before := f.starts
	ch, err := s.TailscaleLogout(t.Context(), api.TailscaleLogout{})
	if err != nil || ch.SummaryCode != api.SumTailscaleLogout || !ch.Reloaded {
		t.Fatalf("logout: %+v %v", ch, err)
	}
	if f.logouts != 1 || tailnetJoined(state) || f.starts != before+1 || !f.Running() {
		t.Fatalf("logout: told %d, joined %v, starts %d -> %d", f.logouts, tailnetJoined(state), before, f.starts)
	}
	if _, ok, _ := s.secretsStore().Get(tailnetSecretName("TAILNET")); ok {
		t.Fatal("the key survived logout")
	}
}

func TestTailnetExitNode(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	ch, err := s.SetTailscaleExitNode(t.Context(), api.TailscaleExitNode{Peer: "exit"})
	if err != nil || ch.SummaryCode != api.SumTailscaleExitNode || f.st.ExitNode == nil || f.st.ExitNode.ID != "nA" {
		t.Fatalf("exit node: %+v %v %+v", ch, err, f.st.ExitNode)
	}
	if s.st.Selected["TAILNET"] != "exit" {
		t.Fatalf("the choice is not kept: %v", s.st.Selected)
	}
	for peer, code := range map[string]string{"nowhere": api.ReasonTailscalePeerUnknown, "laptop": api.ReasonTailscaleNotExitNode} {
		_, err := s.SetTailscaleExitNode(t.Context(), api.TailscaleExitNode{Peer: peer})
		var ae *api.Error
		if !errors.As(err, &ae) || ae.ReasonCode != code {
			t.Errorf("%s: %v, want %s", peer, err, code)
		}
	}
	// After a restart the tailnet comes up on its own saved exit node (or
	// none): the loop puts it back on the choice.
	f.st.ExitNode = nil
	s.reconcileTailnet(t.Context())
	if f.st.ExitNode == nil || f.st.ExitNode.ID != "nA" {
		t.Fatalf("not put back on the choice: %+v", f.st.ExitNode)
	}
	// "None" is a choice too: a node that kept its exit node is cleared.
	if _, err := s.SetTailscaleExitNode(t.Context(), api.TailscaleExitNode{Peer: ""}); err != nil {
		t.Fatal(err)
	}
	p, _ := core.FindPeer(f.st.Peers, "exit")
	f.st.ExitNode = &p
	s.reconcileTailnet(t.Context())
	if f.st.ExitNode != nil {
		t.Fatalf("a cleared choice is not kept: %+v", f.st.ExitNode)
	}
	// A network policy picks it on its network, like a group's member.
	s.mu.Lock()
	s.netOv = netOverlay{policy: "office", sel: map[string]string{"TAILNET": "exit"}}
	want, from := s.tailnetWant(s.prof)
	s.mu.Unlock()
	if want != "exit" || from != "network_policy" {
		t.Fatalf("network policy: %q from %q", want, from)
	}
	// An unknown choice is reported, not applied, and tried again.
	s.mu.Lock()
	s.netOv = netOverlay{}
	s.st.Selected["TAILNET"] = "gone"
	s.mu.Unlock()
	s.reconcileTailnet(t.Context())
	st := s.Tailscale(t.Context())
	if st.ExitNodeWant != "gone" || st.ExitNodeErrorCode != api.ReasonTailscalePeerUnknown {
		t.Fatalf("status: %+v", st)
	}
}

func TestTailnetExitNodeDefaultFromProfile(t *testing.T) {
	s, f := tailnetService(t, strings.Replace(tailnetProfile, "tailscale:\n", "tailscale:\n  exit_node: exit.tn.test\n", 1))
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	s.reconcileTailnet(t.Context())
	if f.st.ExitNode == nil || f.st.ExitNode.ID != "nA" {
		t.Fatalf("profile default not applied: %+v", f.st.ExitNode)
	}
	if st := s.Tailscale(t.Context()); st.ExitNodeFrom != "profile" || !st.Running || len(st.Peers) != 3 {
		t.Fatalf("status: %+v", st)
	}
}

func TestTailnetAdvertisingRefusesExitNode(t *testing.T) {
	s, _ := tailnetService(t, strings.Replace(tailnetProfile, "tailscale:\n", "tailscale:\n  advertise_exit_node: true\n", 1))
	_, err := s.SetTailscaleExitNode(t.Context(), api.TailscaleExitNode{Peer: "exit"})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonTailscaleExitConflict {
		t.Fatalf("got %v", err)
	}
}

func TestTailnetNotConfigured(t *testing.T) {
	s, _ := tailnetService(t, "mode: rule\nlisten: 127.0.0.1:17991\n")
	if st := s.Tailscale(t.Context()); st.Configured {
		t.Fatal("configured without a block")
	}
	_, err := s.SetTailscaleExitNode(t.Context(), api.TailscaleExitNode{Peer: "x"})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonTailscaleNotConfigured {
		t.Fatalf("got %v", err)
	}
}

func TestTailnetProfileReasons(t *testing.T) {
	s, _ := tailnetService(t, tailnetProfile)
	_, err := s.CheckProfile(strings.Replace(tailnetProfile, "tailscale:\n", "tailscale:\n  advertise_routes: [0.0.0.0/0]\n", 1))
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonTailscaleDefaultRoute || ae.ReasonArgs["value"] != "0.0.0.0/0" {
		t.Fatalf("got %v %+v", err, ae)
	}
}

func TestTailnetExternalClient(t *testing.T) {
	s, _ := tailnetService(t, tailnetProfile)
	externalTailnet = func() string { return "utun7" }
	// Normal mode: a warning.
	ch, err := s.Start(api.StartRequest{})
	if err != nil || !strings.Contains(strings.Join(ch.Warnings, "\n"), "utun7") {
		t.Fatalf("normal mode: %v %v", ch.Warnings, err)
	}
	// Enhanced mode: refused.
	var warnings []string
	err = tailnetExternalCheck(s.prof, true, &warnings)
	var ae *api.Error
	if !errors.As(err, &ae) || ae.ReasonCode != api.ReasonTailscaleExternalClient || ae.ReasonArgs["iface"] != "utun7" {
		t.Fatalf("enhanced mode: %v", err)
	}
}

func TestTaildrop(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.Taildrop(t.Context()); err == nil {
		t.Fatal("Taildrop while Linker is off")
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	// The first round learns what is there; later files are announced.
	f.inbox.Files = []core.TaildropFile{{Name: "old.txt", Size: 1}}
	f.st.WaitingFiles = 1
	s.reconcileTailnet(t.Context())
	f.inbox.Files = append(f.inbox.Files, core.TaildropFile{Name: "photo.jpg", Size: 3, Sender: "laptop"})
	f.st.WaitingFiles = 2
	s.reconcileTailnet(t.Context())
	var got []api.Event
	for _, e := range s.Events(0).Events {
		if e.Code == api.EvTaildropReceived {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0].Args["name"] != "photo.jpg" || got[0].Args["sender"] != "laptop" {
		t.Fatalf("announced %+v", got)
	}
	list, err := s.Taildrop(t.Context())
	if err != nil || len(list.Files) != 2 || list.Dir != filepath.Join(s.home, "tailscale", "tailnet", "taildrop") {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := s.TaildropDelete(t.Context(), api.TaildropFileRequest{Name: "nope"}); err == nil {
		t.Fatal("deleted a file that is not there")
	}
	if ch, err := s.TaildropDelete(t.Context(), api.TaildropFileRequest{Name: "old.txt"}); err != nil || ch.SummaryCode != api.SumTaildropDeleted || len(f.deleted) != 1 {
		t.Fatalf("delete: %+v %v", ch, err)
	}
	f.inbox.Receiving = []core.TaildropReceiving{{Name: "big.iso", SenderID: "nB"}}
	if _, err := s.TaildropCancel(t.Context(), api.TaildropFileRequest{Name: "big.iso"}); err != nil || f.canceled[0] != "nB/big.iso" {
		t.Fatalf("cancel: %v %v", err, f.canceled)
	}
	if _, err := s.TaildropSend(t.Context(), "laptop", "/tmp/notes.txt", 5, strings.NewReader("hello"), false); err != nil || f.sent["notes.txt"] != "nB:hello" {
		t.Fatalf("send: %v %v", err, f.sent)
	}
	// A peer the control server reports offline is tried anyway, like
	// `tailscale file cp`: the change warns and the file is still sent.
	ch, err := s.TaildropSend(t.Context(), "sleepy", "a.txt", 1, strings.NewReader("x"), false)
	if err != nil || f.sent["a.txt"] != "nC:x" || len(ch.Warnings) != 1 || !strings.Contains(ch.Warnings[0], "offline") {
		t.Fatalf("offline peer: %+v %v %v", ch, err, f.sent)
	}
	// A dry run says the same without sending anything.
	if ch, err = s.TaildropSend(t.Context(), "sleepy", "b.txt", 1, strings.NewReader("x"), true); err != nil || !ch.DryRun || f.sent["b.txt"] != "" || len(ch.Warnings) != 1 {
		t.Fatalf("offline peer, dry run: %+v %v %v", ch, err, f.sent)
	}
	// An online peer gets no warning.
	if ch, err = s.TaildropSend(t.Context(), "laptop", "c.txt", 1, strings.NewReader("x"), false); err != nil || len(ch.Warnings) != 0 {
		t.Fatalf("online peer: %+v %v", ch, err)
	}
}

func TestTailnetDiagnosticsHideNames(t *testing.T) {
	s, _ := tailnetService(t, tailnetProfile)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	d := s.Diagnostics()
	if d.Tailnet == nil || d.Tailnet.Peers != 3 || d.Tailnet.PeersOnline != 2 || d.Tailnet.Control != "custom" || d.Tailnet.AllowLocalPorts != 1 {
		t.Fatalf("tailnet summary: %+v", d.Tailnet)
	}
	b, _ := json.Marshal(d.Tailnet)
	for _, secret := range []string{"100.64.", "laptop", "exit.tn.test", "hs.example.test"} {
		if strings.Contains(string(b), secret) {
			t.Errorf("diagnostics show %q: %s", secret, b)
		}
	}
	if !s.Status().Features.Tailscale {
		t.Error("features.tailscale is off")
	}
}

func TestMaskTailnetKeyKeepsNumbers(t *testing.T) {
	in := []byte(`{"endpoints":[{"type":"tailscale","auth_key":"tskey-x","udp_timeout":1000000}]}`)
	out := string(maskTailnetKey(in))
	if strings.Contains(out, "tskey-x") || !strings.Contains(out, "1000000") {
		t.Fatalf("got %s", out)
	}
	if plain := `{"endpoints":[]}`; string(maskTailnetKey([]byte(plain))) != plain {
		t.Fatal("a config without a key changed")
	}
}

package linkerkit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/sagernet/sing-box/adapter"
)

// fakeHost plays the iOS app: StartVPN starts the Packet Tunnel's side in
// process (with a local proxy port where iOS would hand over the utun).
type fakeHost struct {
	t      *testing.T
	dir    string
	mu     sync.Mutex
	tunnel *Tunnel
	starts int
	stops  int
	// secrets is the phone's own store (Keychain, Keystore).
	secrets map[string]string
}

func (h *fakeHost) SecretGet(name string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.secrets[name]
}

func (h *fakeHost) SecretSet(name, value string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.secrets == nil {
		h.secrets = map[string]string{}
	}
	h.secrets[name] = value
	return nil
}

func (h *fakeHost) SecretDelete(name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.secrets, name)
	return nil
}

func (h *fakeHost) StartVPN() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starts++
	t, err := startTunnel(h.dir, singbox.New())
	if err != nil {
		return err
	}
	h.tunnel = t
	return nil
}

func (h *fakeHost) StopVPN() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stops++
	if h.tunnel == nil {
		return nil
	}
	err := h.tunnel.Close()
	h.tunnel = nil
	return err
}

func (h *fakeHost) NetworkJSON() string {
	return `{"interface":"en0","type":"wifi","ssid":"Home","addrs":["192.168.1.5/24"],"gateway":"192.168.1.1"}`
}

// swapTUN loads the tunnel config with its TUN inbound replaced by a mixed
// inbound on port: tests cannot create a utun.
func swapTUN(t *testing.T, port int) {
	old := loadConfig
	t.Cleanup(func() { loadConfig = old })
	loadConfig = func(dir string) ([]byte, error) {
		b, err := old(dir)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, err
		}
		m["inbounds"] = []any{map[string]any{"type": "mixed", "tag": "tun-in", "listen": "127.0.0.1", "listen_port": port}}
		return json.Marshal(m)
	}
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func call(t *testing.T, m *Manager, method, path string, body any) map[string]any {
	t.Helper()
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			t.Fatal(err)
		}
	}
	res, err := m.Call(method, path, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, res.Status, res.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(res.Body, &out); err != nil {
		t.Fatalf("%s %s: %v: %s", method, path, err, res.Body)
	}
	return out
}

const testProfile = `
mode: rule
groups:
  - {name: Proxy, type: select, proxies: [DIRECT, REJECT]}
  - {name: Spread, type: load-balance, proxies: [DIRECT, Proxy]}
rules:
  - DOMAIN-SUFFIX,spread.test,Spread
  - MATCH,Proxy
`

// The app's daemon starts the VPN, the tunnel starts from the saved
// config, traffic flows, a line choice reaches the running tunnel and the
// saved config, and stopping stops the VPN.
func TestManagerDrivesTunnel(t *testing.T) {
	// A short path: unix sockets are limited to about 104 bytes.
	dir, err := os.MkdirTemp("", "lk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	port := freePort(t)
	swapTUN(t, port)
	host := &fakeHost{t: t, dir: dir}
	m, err := NewManager(dir, host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(); _ = host.StopVPN() })

	st := call(t, m, "GET", "/v1/status", nil)
	if f, _ := st["features"].(map[string]any); f["platform"] != "ios" || f["network_audit"] == true || f["unlock"] != false {
		t.Fatalf("features: %v", st["features"])
	}
	if st["running"] == true {
		t.Fatal("running before start")
	}
	prof := call(t, m, "GET", "/v1/profile", nil)
	call(t, m, "PUT", "/v1/profile", map[string]any{"yaml": testProfile, "revision": prof["revision"]})

	call(t, m, "POST", "/v1/core/start", map[string]any{})
	if host.starts != 1 {
		t.Fatalf("StartVPN called %d times", host.starts)
	}
	if st := call(t, m, "GET", "/v1/status", nil); st["running"] != true {
		t.Fatalf("not running after start: %v", st)
	}

	cfgPath := filepath.Join(dir, ConfigFile)
	info, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no POSIX permission bits; iOS (and every Unix) does.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("tunnel config mode %v", info.Mode().Perm())
	}
	saved, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(saved), `"type": "tun"`) || strings.Contains(string(saved), "mixed-in") || strings.Contains(string(saved), "clash_api") {
		t.Fatalf("saved config is not an iOS config:\n%s", saved)
	}
	// Linker's own outbound types reach the tunnel (no url-test stand-in).
	if !strings.Contains(string(saved), `"type": "linker-load-balance"`) {
		t.Fatalf("load-balance group was replaced:\n%s", saved)
	}

	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hello") }))
	t.Cleanup(web.Close)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 5 * time.Second}
	get := func() error {
		resp, err := client.Get(web.URL)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if string(b) != "hello" {
			return fmt.Errorf("body %q", b)
		}
		return nil
	}
	if err := get(); err != nil {
		t.Fatalf("through the tunnel: %v", err)
	}

	call(t, m, "POST", "/v1/groups/select", map[string]any{"group": "Proxy", "member": "REJECT"})
	if err := get(); err == nil {
		t.Fatal("REJECT chosen, but the request went through")
	}
	saved, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(saved), `"default": "REJECT"`) {
		t.Fatalf("choice not saved for the next tunnel start:\n%s", saved)
	}

	call(t, m, "POST", "/v1/core/stop", map[string]any{})
	if host.stops != 1 {
		t.Fatalf("StopVPN called %d times", host.stops)
	}
	if st := call(t, m, "GET", "/v1/status", nil); st["running"] == true {
		t.Fatal("still running after stop")
	}
	// Closing the app keeps the VPN: Shutdown must not stop it.
	call(t, m, "POST", "/v1/core/start", map[string]any{})
	_ = m.Close()
	if host.stops != 1 {
		t.Fatal("closing the app stopped the VPN")
	}
}

func TestWithSelected(t *testing.T) {
	in := []byte(`{"outbounds":[{"type":"selector","tag":"Proxy","outbounds":["A","B"],"default":"A"},{"type":"direct","tag":"B"}]}`)
	out, err := withSelected(in, "Proxy", "B")
	if err != nil || !strings.Contains(string(out), `"default": "B"`) {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := withSelected(in, "B", "A"); err == nil {
		t.Fatal("a non-selector was changed")
	}
}

func TestTunOptionsJSON(t *testing.T) {
	// The JSON the Swift side decodes; keep the field names stable.
	b, _ := json.Marshal(TunOptions{MTU: 9000, Inet4Address: []string{"172.19.0.1/30"}, AutoRoute: true, DNSServers: []string{"172.19.0.2"}})
	want := `{"mtu":9000,"inet4_address":["172.19.0.1/30"],"auto_route":true,"dns_servers":["172.19.0.2"]}`
	if string(b) != want {
		t.Fatalf("got %s", b)
	}
}

// fakePlatform answers like Android (protects sockets, names owners).
type fakePlatform struct {
	protected []int32
}

func (f *fakePlatform) OpenTun(string) (int32, error)                        { return -1, nil }
func (f *fakePlatform) ProtectsSockets() bool                                { return true }
func (f *fakePlatform) Protect(fd int32) error                               { f.protected = append(f.protected, fd); return nil }
func (f *fakePlatform) StartDefaultInterfaceMonitor(InterfaceListener) error { return nil }
func (f *fakePlatform) CloseDefaultInterfaceMonitor(InterfaceListener) error { return nil }
func (f *fakePlatform) IncludeAllNetworks() bool                             { return false }
func (f *fakePlatform) WiFiJSON() string                                     { return `{"ssid":"Home","bssid":"aa:bb"}` }
func (f *fakePlatform) FindsConnectionOwners() bool                          { return true }
func (f *fakePlatform) ConnectionOwnerJSON(proto int32, src string, sport int32, dst string, dport int32) (string, error) {
	return `{"uid":10123,"package_names":["org.example.app"]}`, nil
}

func TestPlatformAdapter(t *testing.T) {
	fp := &fakePlatform{}
	w := newPlatform(fp)
	if !w.UsePlatformAutoDetectInterfaceControl() {
		t.Fatal("protect not used")
	}
	if err := w.AutoDetectInterfaceControl(7); err != nil || len(fp.protected) != 1 || fp.protected[0] != 7 {
		t.Fatalf("protect: %v %v", err, fp.protected)
	}
	if !w.UsePlatformConnectionOwnerFinder() {
		t.Fatal("owner finder not used")
	}
	o, err := w.FindConnectionOwner(&adapter.FindConnectionOwnerRequest{IpProtocol: 6, SourceAddress: "10.0.0.2", SourcePort: 40000, DestinationAddress: "1.1.1.1", DestinationPort: 443})
	if err != nil || o.UserId != 10123 || len(o.AndroidPackageNames) != 1 || o.AndroidPackageNames[0] != "org.example.app" || o.ProcessPath != "org.example.app" {
		t.Fatalf("owner: %v %+v", err, o)
	}
	if ws := w.ReadWIFIState(context.Background()); ws.SSID != "Home" || ws.BSSID != "aa:bb" {
		t.Fatalf("wifi: %+v", ws)
	}
}

// The simulator's in-process core: the same daemon, with a local proxy
// where the VPN would be.
func TestInProcessManager(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	m, err := NewInProcessManager(dir, int32(port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close(); _, _ = m.Call("POST", "/v1/core/stop", []byte("{}")) })
	prof := call(t, m, "GET", "/v1/profile", nil)
	call(t, m, "PUT", "/v1/profile", map[string]any{"yaml": testProfile, "revision": prof["revision"]})
	call(t, m, "POST", "/v1/core/start", map[string]any{})
	if st := call(t, m, "GET", "/v1/status", nil); st["running"] != true {
		t.Fatalf("not running: %v", st)
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "hi") }))
	t.Cleanup(web.Close)
	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}, Timeout: 5 * time.Second}
	resp, err := client.Get(web.URL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "hi" {
		t.Fatalf("body %q", b)
	}
	if _, err := NewInProcessManager(dir, 0); err == nil {
		t.Fatal("port 0 accepted")
	}
}

func TestProxyInsteadOfTUN(t *testing.T) {
	out, err := proxyInsteadOfTUN([]byte(`{"inbounds":[{"type":"tun","tag":"tun-in","auto_route":true}]}`), 7890)
	if err != nil || !strings.Contains(string(out), `"type":"mixed"`) || !strings.Contains(string(out), `"tag":"tun-in"`) || strings.Contains(string(out), "auto_route") {
		t.Fatalf("%v %s", err, out)
	}
	if _, err := proxyInsteadOfTUN([]byte(`{"inbounds":[]}`), 7890); err == nil {
		t.Fatal("no TUN accepted")
	}
}

func TestParseDNSServers(t *testing.T) {
	got, err := parseDNSServers(`["192.168.1.1", "fe80::1%wlan0", "not an address", "2001:db8::53"]`)
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, a := range got {
		s = append(s, a.String())
	}
	want := "192.168.1.1:53 [fe80::1%wlan0]:53 [2001:db8::53]:53"
	if strings.Join(s, " ") != want {
		t.Fatalf("got %v, want %s", s, want)
	}
	if none, err := parseDNSServers(""); err != nil || len(none) != 0 {
		t.Fatalf("empty: %v %v", none, err)
	}
	if _, err := parseDNSServers("{"); err == nil {
		t.Fatal("bad JSON accepted")
	}
}

// Fixture secrets for the overrides test: never real.
const (
	ovPassword = "LkOvPw-3f7"
	ovHeader   = "Bearer LkOvHdr-9q2"
)

const overridesProfile = `
mode: rule
groups:
  - {name: Proxy, type: select, proxies: [DIRECT, REJECT]}
rules:
  - DOMAIN-SUFFIX,old.example,REJECT
  - MATCH,Proxy
overrides:
  - name: Mine
    scope: all
    nodes:
      add:
        - {name: TLS node, type: trojan, server: t.example.com, port: 443, password: ` + ovPassword + `, tls: {enabled: true, sni: t.example.com}, transport: {type: ws, path: /ws}}
      patch:
        - {match: "^TLS node$", set: {transport.headers: {Authorization: "` + ovHeader + `"}}}
    rules:
      prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"]
      delete: ["DOMAIN-SUFFIX,old.example,REJECT"]
  - name: Waiting
    scope: subscription:gone
    enabled: false
    rules:
      append: ["DOMAIN-SUFFIX,later.example,DIRECT"]
`

// The phone apps show overrides read-only through Call: the list with its
// state, the rules an override adds or takes out, and never a secret.
func TestOverridesReadOnlyThroughCall(t *testing.T) {
	dir, err := os.MkdirTemp("", "lk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	m, err := NewManager(dir, &fakeHost{t: t, dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	prof := call(t, m, "GET", "/v1/profile", nil)
	call(t, m, "PUT", "/v1/profile", map[string]any{"yaml": overridesProfile, "revision": prof["revision"]})

	noSecrets := func(where string, res *Response) {
		t.Helper()
		for _, s := range []string{ovPassword, ovHeader, "LkOvHdr-9q2"} {
			if strings.Contains(string(res.Body), s) {
				t.Fatalf("%s shows a secret: %s", where, res.Body)
			}
		}
	}
	res, err := m.Call("GET", "/v1/overrides", nil)
	if err != nil || res.Status != http.StatusOK {
		t.Fatalf("GET /v1/overrides: %v %d %s", err, res.Status, res.Body)
	}
	noSecrets("GET /v1/overrides", res)
	var list struct {
		Overrides []struct {
			Name    string `json:"name"`
			Scope   string `json:"scope"`
			Enabled *bool  `json:"enabled"`
			Active  bool   `json:"active"`
			Nodes   struct {
				Add   []map[string]any `json:"add"`
				Patch []struct {
					Set map[string]any `json:"set"`
				} `json:"patch"`
			} `json:"nodes"`
			Warnings []struct {
				Code string `json:"code"`
			} `json:"warnings"`
		} `json:"overrides"`
	}
	if err := json.Unmarshal(res.Body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Overrides) != 2 {
		t.Fatalf("overrides: %s", res.Body)
	}
	mine, waiting := list.Overrides[0], list.Overrides[1]
	if mine.Name != "Mine" || mine.Scope != "all" || !mine.Active || mine.Enabled != nil {
		t.Fatalf("Mine: %+v", mine)
	}
	if len(mine.Nodes.Add) != 1 || mine.Nodes.Add[0]["password"] != "***" {
		t.Fatalf("added node: %v", mine.Nodes.Add)
	}
	if h, _ := mine.Nodes.Patch[0].Set["transport.headers"].(map[string]any); h["Authorization"] != "***" {
		t.Fatalf("patch headers: %v", mine.Nodes.Patch[0].Set)
	}
	if waiting.Name != "Waiting" || waiting.Active || waiting.Enabled == nil || *waiting.Enabled {
		t.Fatalf("Waiting: %+v", waiting)
	}

	// The rules screen: a rule the override takes out is marked, and its
	// own rule sits before the next rule in force (MATCH, index 1, since
	// rule 0 is taken out).
	res, err = m.Call("GET", "/v1/rules", nil)
	if err != nil || res.Status != http.StatusOK {
		t.Fatalf("GET /v1/rules: %v %d %s", err, res.Status, res.Body)
	}
	noSecrets("GET /v1/rules", res)
	var rules struct {
		Rules []struct {
			Line      string `json:"line"`
			RemovedBy string `json:"removed_by"`
		} `json:"rules"`
		Overrides []struct {
			Line     string `json:"line"`
			Override string `json:"override"`
			Before   int    `json:"before"`
		} `json:"overrides"`
	}
	if err := json.Unmarshal(res.Body, &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules.Rules) != 2 || rules.Rules[0].RemovedBy != "Mine" || rules.Rules[1].RemovedBy != "" {
		t.Fatalf("rules: %s", res.Body)
	}
	if len(rules.Overrides) != 1 || rules.Overrides[0].Override != "Mine" || rules.Overrides[0].Before != 1 || !strings.Contains(rules.Overrides[0].Line, "mine.example") {
		t.Fatalf("override rules: %s", res.Body)
	}
}

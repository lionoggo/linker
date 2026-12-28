package linkerkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/netinfo"
)

// Manager is Linker inside the phone app: the daemon (profile,
// subscriptions, rule sets, compiler, request history, ...) with its core
// in the system VPN (iOS Packet Tunnel, Android VpnService). The app calls
// the daemon's HTTP API in process (Call); docs/api.md is the contract.
type Manager struct {
	svc     *daemon.Service
	handler http.Handler
	cancel  context.CancelFunc
}

// Response is an API answer: the HTTP status and the JSON body.
type Response struct {
	Status int
	Body   []byte
}

// NewManager opens Linker in dir and starts the daemon's background work
// (subscription updates, request history, ...). dir is the directory the
// app and its VPN share: the App Group container on iOS, the app's files
// directory on Android. host may be nil in tests: the VPN can then not be
// started.
func NewManager(dir string, host Host) (*Manager, error) {
	return newManager(dir, host, platformName())
}

// platformName is the daemon platform of this build.
func platformName() string {
	if runtime.GOOS == "android" {
		return daemon.PlatformAndroid
	}
	return daemon.PlatformIOS // iOS, and tests on other systems
}

func newManager(dir string, host Host, platform string) (*Manager, error) {
	return newManagerWithCore(dir, host, platform, newVPNCore(dir, host))
}

func newManagerWithCore(dir string, host Host, platform string, c core.Core) (*Manager, error) {
	if dir == "" {
		return nil, errors.New("linkerkit: no directory")
	}
	cfg := daemon.Config{
		Home:     filepath.Join(dir, HomeDir),
		Core:     c,
		Platform: platform,
		Region:   startRegion,
	}
	if host != nil {
		cfg.Secrets = newHostSecrets(host, cfg.Home)
		cfg.ReadNetwork = func(context.Context) (netinfo.Snapshot, error) {
			var n netinfo.Snapshot
			j := host.NetworkJSON()
			if j == "" {
				return n, errors.New("the network is not known")
			}
			return n, json.Unmarshal([]byte(j), &n)
		}
	}
	svc, err := daemon.New(cfg)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	svc.Background(ctx)
	return &Manager{svc: svc, handler: daemon.InProcessHandler(svc), cancel: cancel}, nil
}

// Call serves one API request, e.g. Call("GET", "/v1/status", nil) or
// Call("POST", "/v1/start", []byte(`{}`)). path may carry a query.
func (m *Manager) Call(method, path string, body []byte) (*Response, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("linkerkit: path must start with /")
	}
	// Streaming endpoints (event follow) never finish on their own: Call
	// is for request and answer; the app polls instead.
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://linker"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := &recorder{header: http.Header{}, code: http.StatusOK}
	m.handler.ServeHTTP(rec, req)
	return &Response{Status: rec.code, Body: rec.body.Bytes()}, nil
}

// callTimeout bounds one Call (latency tests of many nodes take a while).
const callTimeout = 2 * time.Minute

// recorder is the http.ResponseWriter Call collects an answer in.
type recorder struct {
	header http.Header
	code   int
	wrote  bool
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(code int) {
	if !r.wrote {
		r.code, r.wrote = code, true
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.body.Write(b)
}

// NetworkChanged tells Linker the network may have changed: the app calls
// it from the system's callbacks (iOS NWPathMonitor, Android
// ConnectivityManager), and Linker reads Host.NetworkJSON again for
// network policies and SUBNET rules. It does not block.
func (m *Manager) NetworkChanged() { m.svc.NetworkChanged() }

// Close stops the background work and saves state. The VPN keeps running.
func (m *Manager) Close() error {
	m.cancel()
	m.svc.Shutdown()
	return nil
}

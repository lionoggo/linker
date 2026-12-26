package daemon

import (
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/portowner"
	"github.com/chenhg5/linker/internal/profile"
)

// Magpie is a gateway for AI accounts on this computer: it connects to
// every AI provider itself, so a proxy port of its own is the simplest way
// to choose its line. Linker only notices that it runs. It never sends its
// gateway a request, reads its settings or changes them.
const (
	// magpieGateway is where Magpie listens unless it is told otherwise.
	magpieGateway = "127.0.0.1:3425"
	// magpieListener is the listener the Apps page adds for it.
	magpieListener = "magpie"
	// magpieFrom: the first port offered for it is the one after this.
	magpieFrom = "127.0.0.1:7929"
	// magpieFresh is how long one look at the gateway's port is reused:
	// the Apps page asks every few seconds.
	magpieFresh = 15 * time.Second
)

type magpieWatch struct {
	mu   sync.Mutex
	at   time.Time
	on   bool
	look func() bool // nil: magpieOnPort(magpieGateway); replaced in tests
}

func (w *magpieWatch) running(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.at.IsZero() || now.Sub(w.at) >= magpieFresh || now.Before(w.at) {
		if w.look != nil {
			w.on = w.look()
		} else {
			w.on = magpieOnPort(magpieGateway)
		}
		w.at = now
	}
	return w.on
}

// magpieOnPort: something listens on addr, and it is Magpie as far as the
// OS tells. A program with another name is not; where the OS does not say
// who listens, the port alone counts. Asking for the owner can start a
// program (lsof), so it is only asked when something listens. The
// connection is closed again without sending anything.
func magpieOnPort(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	_, port, err := profile.ListenerPort(addr)
	if err != nil {
		return false
	}
	owner, ok := portowner.Listening(port)
	return !ok || owner.Name() == "" || isMagpie(owner.Name())
}

func isMagpie(name string) bool { return strings.HasPrefix(strings.ToLower(name), "magpie") }

// magpie is what the Apps page needs to offer Magpie a port of its own;
// nil when Magpie is not seen and has none. seen: a program of that name
// used the network lately. That is not enough on Windows, where a
// well-known window scaler has the same name; the port is.
func (s *Service) magpie(seen bool) *api.Magpie {
	if s.mobile() {
		return nil
	}
	platform := s.platform
	if platform == "" {
		platform = runtime.GOOS
	}
	m := api.Magpie{Running: s.magpies.running(time.Now()) || (seen && platform != "windows")}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.prof.Listeners, func(l profile.Listener) bool { return l.Name == magpieListener }); i >= 0 {
		l := []profile.Listener{s.prof.Listeners[i]}
		maskListeners(l)
		m.Listener, m.Proxy = &l[0], proxyURL(l[0])
		return &m
	}
	if !m.Running {
		return nil
	}
	m.FreeListen = freeNear(magpieFrom, s.prof)
	return &m
}

// proxyURL is the address a program on this computer uses for l.
func proxyURL(l profile.Listener) string {
	host, port, err := net.SplitHostPort(l.Listen)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	scheme := "http://"
	if l.Type == profile.ListenerSOCKS {
		scheme = "socks5://"
	}
	return scheme + net.JoinHostPort(host, port)
}

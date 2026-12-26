package linkerkit

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/chenhg5/linker/internal/core/singbox"
	_ "github.com/chenhg5/linker/internal/core/singbox/srsread" // reads .srs copies for route explain
)

// NewInProcessManager is NewManager with the core in the app's own process
// and a local proxy (HTTP and SOCKS) on 127.0.0.1:proxyPort where the VPN
// would take the device's traffic. It is for the iOS Simulator, which does
// not run Network Extensions, and for development: the UI works the same
// and traffic can be sent through the proxy.
func NewInProcessManager(dir string, proxyPort int32) (*Manager, error) {
	if proxyPort <= 0 || proxyPort > 65535 {
		return nil, fmt.Errorf("linkerkit: bad proxy port %d", proxyPort)
	}
	return newManagerWithCore(dir, nil, platformName(), &inProcessCore{Core: singbox.New(), port: int(proxyPort)})
}

// inProcessCore runs the phone config in process, with a local proxy in
// place of the TUN inbound.
type inProcessCore struct {
	*singbox.Core
	port int
}

func (c *inProcessCore) Start(config []byte) error {
	b, err := proxyInsteadOfTUN(config, c.port)
	if err != nil {
		return err
	}
	return c.Core.Start(b)
}

// proxyInsteadOfTUN replaces a phone config's TUN inbound with a mixed
// (HTTP and SOCKS) inbound on 127.0.0.1:port. The tag stays, so rules that
// name the inbound still apply.
func proxyInsteadOfTUN(config []byte, port int) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(config, &m); err != nil {
		return nil, err
	}
	ins, _ := m["inbounds"].([]any)
	found := false
	for i, in := range ins {
		obj, _ := in.(map[string]any)
		if obj["type"] == "tun" {
			ins[i] = map[string]any{"type": "mixed", "tag": obj["tag"], "listen": "127.0.0.1", "listen_port": port}
			found = true
		}
	}
	if !found {
		return nil, errors.New("linkerkit: the config has no TUN inbound")
	}
	return json.Marshal(m)
}

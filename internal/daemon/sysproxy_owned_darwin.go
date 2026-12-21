package daemon

import "github.com/chenhg5/linker/internal/sysproxy"

func (osProxy) DisableOwned(host string, port int) error {
	return sysproxy.DisableOwned(host, port)
}
